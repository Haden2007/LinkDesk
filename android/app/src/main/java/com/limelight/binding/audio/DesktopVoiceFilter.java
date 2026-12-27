package com.limelight.binding.audio;

import java.util.concurrent.atomic.AtomicReference;

/**
 * Remove copies of a call from the decoded desktop mix, never from the call.
 * The voice worker publishes ordered, mono 16 kHz frames. The independent
 * renderer estimates the two delays in sample coordinates, not arrival time.
 * No look-ahead, waiting for network packets, locks or per-frame allocation.
 */
final class DesktopVoiceFilter implements VoiceSession.Transport {
    private static final int WINDOW = 320; // 20 ms
    private static final int BLOCK = 80;   // 5 ms
    private static final int MAX_DELAY = 6400; // 400 ms
    private static final int SIZE = 16384, MASK = SIZE - 1;
    private final Reference sent = new Reference(), received = new Reference();
    private final AtomicReference<DesktopVoiceFilter> active;
    private final VoiceSession.Transport transport;
    private final float[] history = new float[WINDOW], coarse = new float[WINDOW / 4];
    private int filled;
    private double energy, coarseEnergy;

    DesktopVoiceFilter(AtomicReference<DesktopVoiceFilter> active, VoiceSession.Transport transport) {
        this.active = active;
        this.transport = transport;
    }

    @Override public int start(int mode) {
        int id = transport.start(mode);
        if (id > 0 && mode == VoiceSession.TALK) active.set(this);
        return id;
    }

    @Override public int state(int id) { return transport.state(id); }

    @Override public boolean write(int id, byte[] pcm) {
        boolean ok = transport.write(id, pcm);
        if (ok) sent.push(pcm);
        return ok;
    }

    @Override public boolean read(int id, byte[] pcm) {
        boolean ok = transport.read(id, pcm);
        received.push(ok ? pcm : null); // Underflow is silence, not the previous packet.
        return ok;
    }

    @Override public void stop(int id) {
        active.compareAndSet(this, null);
        transport.stop(id);
    }

    void process(short[] data, int rate, int channels) {
        // Moonlight delivers 48 kHz. Leave unsupported layouts or partial
        // sample groups intact rather than guessing their timing.
        if (channels < 2 || (rate != 48000 && rate != 16000)) return;
        int ratio = rate / VoiceSession.RATE;
        int stride = channels * ratio;
        if (data.length % stride != 0) return;
        for (int start = 0; start < data.length; start += BLOCK * stride) {
            int count = Math.min(BLOCK, (data.length - start) / stride);
            System.arraycopy(history, count, history, 0, WINDOW - count);
            for (int i = 0, at = start; i < count; i++, at += stride) {
                history[WINDOW - count + i] = (data[at] + data[at + 1]) * .5f;
            }
            filled = Math.min(WINDOW, filled + count);
            if (filled < WINDOW) continue;
            double sum = 0, squares = 0, grouped = 0;
            for (int i = 0; i < WINDOW; i += 4) {
                float a = history[i], b = history[i + 1], c = history[i + 2], d = history[i + 3];
                float x = coarse[i / 4] = (a + b + c + d) * .25f;
                sum += x;
                grouped += x * x;
                squares += a * a + b * b + c * c + d * d;
            }
            float mean = (float) (sum / coarse.length);
            energy = squares - WINDOW * mean * mean;
            coarseEnergy = grouped - coarse.length * mean * mean;
            for (int i = 0; i < coarse.length; i++) coarse[i] -= mean;
            sent.filter(data, start, count, channels, ratio, mean);
            received.filter(data, start, count, channels, ratio, mean);
        }
    }

    private final class Reference {
        // Writer publishes only complete frames. The search never reaches
        // beyond half the ring, leaving ample room for a concurrent write.
        private final float[] pcm = new float[SIZE], groups = new float[SIZE / 2];
        private volatile long written;
        private long previous = -1, best;
        private int sweep;
        private double score, gain;
        private float fraction;

        void push(byte[] frame) {
            long at = written;
            for (int i = 0; i < WINDOW; i++, at++) {
                int p = (int) at;
                pcm[p & MASK] = frame == null ? 0 : (frame[2 * i] & 255) | (frame[2 * i + 1] << 8);
                if ((p & 1) != 0) {
                    groups[((p - 3) & MASK) / 2] = (pcm[(p - 3) & MASK] + pcm[(p - 2) & MASK]
                            + pcm[(p - 1) & MASK] + pcm[p & MASK]) * .25f;
                }
            }
            written = at;
        }

        // Split a full search over several callbacks. Once acquired, only
        // check near the predicted position to follow device clock drift.
        private long locate(long last) {
            int limit = (int) Math.min(MAX_DELAY, last);
            if (sweep > limit) sweep = 0;
            int end = Math.min(limit, sweep + 510);
            double bestScore = .36 * .36;
            long candidate = -1;
            for (int lag = sweep; lag <= end; lag += 2) {
                int pos = (int) ((last - lag) / 2);
                double sum = 0, square = 0, dot = 0;
                for (int i = 0; i < coarse.length; i++, pos += 2) {
                    float v = groups[pos & (groups.length - 1)];
                    sum += v;
                    square += v * v;
                    dot += v * coarse[i];
                }
                double power = square - sum * sum / coarse.length;
                if (dot <= 0 || power < coarse.length * 1600) continue;
                double value = dot * dot / (coarseEnergy * power);
                if (value > bestScore) {
                    bestScore = value;
                    candidate = last - lag;
                }
            }
            sweep = end == limit ? 0 : end + 2;
            return candidate;
        }

        private float sample(int pos, float part) {
            float x = pcm[pos & MASK];
            return x + part * (pcm[(pos + 1) & MASK] - x);
        }

        private void compare(long at, float part, float mean) {
            double dot = 0, sum = 0, square = 0;
            for (int i = 0; i < WINDOW; i++) {
                float v = sample((int) at + i, part);
                dot += (history[i] - mean) * v;
                sum += v;
                square += v * v;
            }
            double power = square - sum * sum / WINDOW;
            if (dot <= 0 || power < WINDOW * 1600) return;
            double value = dot * dot / (power * energy);
            if (value > score) {
                score = value;
                best = at;
                fraction = part;
                gain = dot / power;
            }
        }

        // Slowly varying, unrelated sounds can correlate by chance in a short
        // window. Require the changes in the two waveforms to agree as well.
        private boolean aligned() {
            double xx = 0, yy = 0, xy = 0;
            float prev = sample((int) best, fraction);
            for (int i = 1; i < WINDOW; i++) {
                float x = history[i] - history[i - 1];
                float current = sample((int) best + i, fraction);
                float y = current - prev;
                prev = current;
                xx += x * x;
                yy += y * y;
                xy += x * y;
            }
            return xy > 0 && xy * xy > .08 * xx * yy;
        }

        void filter(short[] data, int start, int count, int channels, int ratio, float mean) {
            long last = written - WINDOW;
            if (last < 0 || energy < WINDOW * 625 || coarseEnergy < coarse.length * 100) {
                previous = -1;
                return;
            }
            long expected = previous + count;
            boolean tracking = previous >= 0 && expected <= last && expected >= last - MAX_DELAY;
            long center = tracking ? expected : locate(last);
            previous = -1;
            if (center < 0) return;
            score = 0;
            int radius = tracking ? 1 : 2;
            for (long at = Math.max(0, center - radius); at <= Math.min(last, center + radius); at++) {
                compare(at, 0, mean);
            }
            if (score < .10) return;
            long base = best;
            if (base > 0) compare(base - 1, 2f / 3f, mean);
            if (base < last) compare(base, 1f / 3f, mean);
            if (score < (tracking ? .36 * .36 : .55 * .55) || !aligned()) return;
            previous = best;
            // Modest matches require confirmation on a second block.
            if (!tracking && score < .80 * .80) return;
            long pos = best + WINDOW - count;
            double dot = 0, power = 0, residual = 0;
            for (int i = 0, at = start; i < count; i++, at += channels * ratio) {
                float x = (data[at] + data[at + 1]) * .5f;
                float y = sample((int) (pos + i), fraction);
                dot += x * y;
                power += y * y;
                residual += x * x;
            }
            // Reject a stale match (or an already removed second copy) before
            // touching this block. Preserve L-R stereo, surround and call data.
            if (power < count * 1600 || dot <= 0 || dot * dot < .16 * power * residual) return;
            float scale = (float) Math.min(1.5, Math.min(gain, 1.1 * dot / power));
            for (int i = 0, at = start; i < count; i++) {
                for (int j = 0; j < ratio; j++, at += channels) {
                    float t = fraction + j / (float) ratio;
                    long p = pos + i + (int) t;
                    float voice = p >= last + WINDOW - 1 ? pcm[((int) last + WINDOW - 1) & MASK]
                            : sample((int) p, t - (int) t);
                    int delta = Math.round(scale * voice);
                    data[at] = clamp(data[at] - delta);
                    data[at + 1] = clamp(data[at + 1] - delta);
                }
            }
        }
    }

    private static short clamp(int value) {
        return (short) Math.max(Short.MIN_VALUE, Math.min(Short.MAX_VALUE, value));
    }
}
