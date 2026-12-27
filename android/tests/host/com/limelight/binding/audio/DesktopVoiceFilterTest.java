package com.limelight.binding.audio;

import java.util.Arrays;
import java.util.Locale;
import java.util.Random;
import java.util.concurrent.atomic.AtomicReference;

/** Only synthetic, non-musical noise in RAM. No playback, microphone, files or network. */
public final class DesktopVoiceFilterTest implements VoiceSession.Transport {
    private static final int LENGTH = 16000 * 4;
    private final Random random = new Random(990);
    private final short[] mic, peer, background, side;
    private final AtomicReference<DesktopVoiceFilter> active = new AtomicReference<>();
    private int position;
    private boolean drop;

    private DesktopVoiceFilterTest(double memory) {
        mic = noise(memory);
        peer = noise(memory);
        background = noise(memory);
        side = noise(memory);
    }

    private short[] noise(double memory) {
        short[] result = new short[LENGTH + 1];
        int level = memory > .9 ? 1500 : 4000;
        for (int i = 1; i < result.length; i++)
            result[i] = (short) (result[i - 1] * memory + random.nextInt(level * 2 + 1) - level);
        return result;
    }

    private static void encode(short[] source, int position, byte[] packet) {
        for (int i = 0; i < 320; i++) {
            short s = source[i + position];
            packet[i * 2] = (byte) s;
            packet[i * 2 + 1] = (byte) (s >> 8);
        }
    }

    private static double sample(short[] reference, int at) {
        if (at < 0) return 0;
        int i = at / 3;
        return reference[i] + (reference[i + 1] - reference[i]) * (at % 3 / 3.0);
    }

    @Override public int start(int mode) { return 15; }
    @Override public int state(int id) { return VoiceSession.READY; }
    @Override public boolean write(int id, byte[] pcm) { return true; }
    @Override public boolean read(int id, byte[] pcm) {
        if (!drop) encode(peer, position, pcm);
        return !drop;
    }
    @Override public void stop(int id) {}

    private void run(String name, double a, double b, int channels, boolean gaps) {
        DesktopVoiceFilter filter = new DesktopVoiceFilter(active, this);
        assert filter.start(VoiceSession.TALK) == 15 && active.get() == filter;
        byte[] up = new byte[640], down = new byte[640];
        short[] data = new short[240 * channels], clean = new short[240];
        double before = 0, after = 0, original = 0;
        long cpu = 0;
        for (position = 0; position < LENGTH; position += 80) {
            if (position % 320 == 0) {
                encode(mic, position, up);
                byte[] copy = up.clone();
                drop = gaps && (position / 320) % 7 == 0;
                assert filter.write(15, up) && Arrays.equals(copy, up);
                assert filter.read(15, down) != drop;
                if (!drop) {
                    encode(peer, position, copy);
                    assert Arrays.equals(copy, down);
                }
            }
            for (int i = 0; i < 240; i++) {
                int at = position * 3 + i;
                int lag = position < LENGTH / 2 ? 6100 : 7237; // abrupt change in round trip
                double duplicate = a * sample(mic, at - lag) + b * sample(peer, at - 1862);
                int difference = (int) (.15 * sample(side, at));
                clean[i] = (short) (.22 * sample(background, at));
                data[i * channels] = (short) (clean[i] + difference + duplicate);
                data[i * channels + 1] = (short) (clean[i] - difference + duplicate);
                for (int c = 2; c < channels; c++) data[i * channels + c] = (short) (c * 100);
            }
            short[] raw = data.clone();
            filter.process(data, 44100, channels);
            assert Arrays.equals(raw, data);
            long start = System.nanoTime();
            filter.process(data, 48000, channels);
            cpu += System.nanoTime() - start;
            if (a == 0 && b == 0) assert Arrays.equals(raw, data);
            for (int i = 0; i < 240; i++) {
                int index = i * channels;
                assert raw[index] - raw[index + 1] == data[index] - data[index + 1];
                for (int c = 2; c < channels; c++) assert raw[index + c] == data[index + c];
                if (position < 4000) continue;
                double x = .5 * (raw[index] + raw[index + 1]) - clean[i];
                double y = .5 * (data[index] + data[index + 1]) - clean[i];
                before += x * x;
                after += y * y;
                original += clean[i] * clean[i];
            }
        }
        double ratio = Math.sqrt(after / (before == 0 ? original : before));
        System.out.printf(Locale.ROOT, "%s residual RMS %.4f, avg %.1f us/block%n", name, ratio, cpu / 800000.0);
        assert ratio < (before == 0 ? .01 : gaps ? .65 : .35);
        filter.stop(15);
        assert active.get() == null;
    }

    public static void main(String[] args) {
        DesktopVoiceFilterTest test = new DesktopVoiceFilterTest(.62);
        test.run("background only", 0, 0, 2, false);
        new DesktopVoiceFilterTest(.97).run("slow background only", 0, 0, 2, false);
        test.run("mic return", .65, 0, 2, false);
        test.run("peer return", 0, .65, 6, false);
        test.run("double talk", .65, .63, 2, false);
        test.run("receiver gaps", .65, .63, 2, true);
    }
}
