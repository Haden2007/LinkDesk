package com.limelight.binding.audio;

import java.util.Arrays;
import java.util.concurrent.atomic.AtomicBoolean;

/** One user-initiated voice request on the current authenticated direct connection. */
public final class VoiceSession {
    public static final int TALK = 1, MICROPHONE = 2;
    // States 0 through 6 are shared with tools/p2p/voice.go.
    public static final int STOPPED = 0, PENDING = 1, READY = 2, DENIED = 3, FAILED = 4,
            BUSY = 5, NO_DEVICE = 6, LOCAL_DEVICE_ERROR = 7, NO_PERMISSION = 8;
    static final int RATE = 16_000;
    static final int FRAME_BYTES = RATE / 50 * 2; // 20 ms PCM16 LE, mono

    public interface Transport {
        int start(int mode);
        int state(int id);
        boolean write(int id, byte[] pcm);
        boolean read(int id, byte[] pcm);
        void stop(int id);
    }

    public interface AudioDevice {
        void prepare(boolean duplex);
        void start();
        int capture(byte[] pcm, int offset, int count);
        void play(byte[] pcm);
        void stop();
        void release();
    }

    public interface Listener {
        void onVoiceState(VoiceSession sender, int state);
    }

    private final int mode;
    private final Transport transport;
    private final AudioDevice device;
    private final Listener listener;
    private final AtomicBoolean closed = new AtomicBoolean();
    private final Thread worker = new Thread(this::run, "LinkDesk voice");
    private int id;

    public VoiceSession(int mode, Transport transport, AudioDevice device, Listener listener) {
        if (mode != TALK && mode != MICROPHONE) throw new IllegalArgumentException("Unsupported voice mode");
        this.mode = mode;
        this.transport = transport;
        this.device = device;
        this.listener = listener;
    }

    public int mode() {
        return mode;
    }

    public boolean start() {
        if (id != 0 || closed.get()) return false;
        id = transport.start(mode);
        if (id <= 0) return false;
        worker.start();
        return true;
    }

    public void stop() {
        if (!closed.compareAndSet(false, true)) return;
        // Invalidate the handle *before* waiting for a pending OS read. A late
        // callback cannot submit the last frame into a new call or connection.
        if (id > 0) transport.stop(id);
        if (Thread.currentThread() != worker) worker.interrupt();
        device.stop();
    }

    private int state() {
        return closed.get() ? STOPPED : transport.state(id);
    }

    private void run() {
        int outcome = FAILED;
        try {
            outcome = transfer();
        } catch (InterruptedException interrupted) {
            outcome = STOPPED;
            Thread.currentThread().interrupt();
        } catch (SecurityException denied) {
            outcome = NO_PERMISSION;
        } catch (RuntimeException deviceFailure) {
            outcome = LOCAL_DEVICE_ERROR;
        } finally {
            stop();
            device.release();
            listener.onVoiceState(this, outcome);
        }
    }

    private int transfer() throws InterruptedException {
        long startedAt = System.nanoTime();
        int state;
        while ((state = state()) == PENDING) {
            if (System.nanoTime() - startedAt > 8_000_000_000L) return FAILED;
            Thread.sleep(30);
        }
        if (state != READY) return state;

        // Do not create an AudioRecord or AudioTrack before the PC accepts.
        device.prepare(mode == TALK);
        if ((state = state()) != READY) return state;
        device.start();
        if ((state = state()) != READY) return state;
        listener.onVoiceState(this, READY);

        byte[] outgoing = new byte[FRAME_BYTES];
        byte[] incoming = mode == TALK ? new byte[FRAME_BYTES] : null;
        int offset = 0;
        long lastFrame = System.nanoTime();
        while ((state = state()) == READY) {
            int read = device.capture(outgoing, offset, FRAME_BYTES - offset);
            if (read < 0 || read > FRAME_BYTES - offset) return LOCAL_DEVICE_ERROR;
            if (read == 0) {
                if (System.nanoTime() - lastFrame > 1_500_000_000L) return LOCAL_DEVICE_ERROR;
                Thread.sleep(3);
                continue;
            }
            offset += read;
            if (offset < FRAME_BYTES) continue;
            offset = 0;
            lastFrame = System.nanoTime();
            if ((state = state()) != READY) return state;
            if (!transport.write(id, outgoing)) return FAILED;
            if (incoming != null && !closed.get()) {
                // Underflow must produce silence, never repeat the preceding speech.
                if (!transport.read(id, incoming)) Arrays.fill(incoming, (byte) 0);
                if ((state = state()) != READY) return state;
                device.play(incoming);
            }
        }
        return state;
    }
}
