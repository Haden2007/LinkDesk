import com.limelight.binding.audio.VoiceSession;
import static com.limelight.binding.audio.VoiceSession.*;

import java.util.Arrays;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;

/** A generated PCM stream and a local fake direct connection. No media hardware or sockets. */
public final class VoiceSessionTest implements VoiceSession.Transport, VoiceSession.AudioDevice, VoiceSession.Listener {
    private static final int HANDLE = 111, FRAME = 640;
    private enum Fault { NONE, PREPARE_BLOCKED, PREPARE_ENDED, CAPTURE_ERROR, CAPTURE_TOO_LONG,
        CAPTURE_STALLED, DISCONNECT_PARTIAL, REJECT_WRITE, END_DURING_READ, NO_HANDLE }
    private final CountDownLatch polled = new CountDownLatch(1), finished = new CountDownLatch(1);
    private final CountDownLatch inRead = new CountDownLatch(1), stopped = new CountDownLatch(1);
    private final CountDownLatch inPrepare = new CountDownLatch(1);
    private volatile int state = PENDING, outcome = -1;
    private int mode, preparations, starts, readySignals, writes, reads, plays, stops, releases;
    private boolean failPermission, blockCapture, failDevice;
    private boolean duplex;
    private Fault fault = Fault.NONE;

    @Override public int start(int mode) {
        this.mode = mode;
        return fault == Fault.NO_HANDLE ? 0 : HANDLE;
    }
    @Override public int state(int id) {
        assert id == HANDLE;
        polled.countDown();
        return state;
    }
    @Override public boolean write(int id, byte[] pcm) {
        assert id == HANDLE && state == READY && pcm.length == FRAME;
        assert readySignals == 1 && starts == 1;
        for (int i = 0; i < FRAME; i++) assert pcm[i] == (byte) (i + writes);
        if (++writes == 4 && mode == MICROPHONE) state = STOPPED;
        return fault != Fault.REJECT_WRITE;
    }
    @Override public boolean read(int id, byte[] pcm) {
        assert id == HANDLE && mode == TALK && pcm.length == FRAME && state == READY;
        if (fault == Fault.END_DURING_READ) state = STOPPED;
        if (++reads % 2 == 0) return false; // Remaining bytes must be cleared before playback.
        Arrays.fill(pcm, (byte) 7);
        return true;
    }
    @Override public void stop(int id) {
        assert id == HANDLE;
        stops++;
        state = STOPPED;
    }
    @Override public void prepare(boolean duplex) {
        assert state == READY;
        this.duplex = duplex;
        preparations++;
        if (failPermission) throw new SecurityException();
        if (failDevice) throw new IllegalStateException();
        if (fault == Fault.PREPARE_ENDED) state = STOPPED;
        if (fault == Fault.PREPARE_BLOCKED) {
            inPrepare.countDown();
            try {
                assert stopped.await(2, TimeUnit.SECONDS);
            } catch (InterruptedException expected) {
                Thread.currentThread().interrupt();
            }
        }
    }
    @Override public void start() {
        assert state == READY && preparations == 1 && duplex == (mode == TALK);
        starts++;
    }
    @Override public int capture(byte[] pcm, int offset, int count) {
        assert count == FRAME - offset && pcm.length == FRAME;
        if (fault == Fault.CAPTURE_ERROR) return -1;
        if (fault == Fault.CAPTURE_TOO_LONG) return count + 2;
        if (fault == Fault.CAPTURE_STALLED) return 0;
        if (fault == Fault.DISCONNECT_PARTIAL) state = STOPPED;
        if (blockCapture) {
            inRead.countDown();
            try {
                assert stopped.await(2, TimeUnit.SECONDS);
            } catch (InterruptedException cancelled) {
                Thread.currentThread().interrupt();
            }
            return count; // Simulates a stale OS callback completing after hang-up.
        }
        int available = Math.min(118, count); // Deliberately split each frame.
        for (int i = offset; i < offset + available; i++) pcm[i] = (byte) (i + writes);
        return available;
    }
    @Override public void play(byte[] pcm) {
        assert duplex && state == READY && reads == plays + 1;
        ++plays;
        for (byte b : pcm) assert b == (plays % 2 == 1 ? 7 : 0);
        if (plays == 4) state = STOPPED;
    }
    @Override public void stop() { stopped.countDown(); }
    @Override public void release() { releases++; }
    @Override public void onVoiceState(VoiceSession sender, int state) {
        if (state == READY) {
            readySignals++;
        } else {
            outcome = state;
            finished.countDown();
        }
    }

    private VoiceSession begin(int mode) throws InterruptedException {
        VoiceSession call = new VoiceSession(mode, this, this, this);
        assert call.start() && !call.start();
        assert polled.await(2, TimeUnit.SECONDS);
        assert preparations == 0 && starts == 0 && writes == 0;
        return call;
    }

    private void verify(int expected) throws InterruptedException {
        assert finished.await(4, TimeUnit.SECONDS);
        assert outcome == expected : outcome;
        assert stops == 1 && releases == 1 && stopped.getCount() == 0;
    }

    public static void main(String[] args) throws Exception {
        VoiceSessionTest unanswered = new VoiceSessionTest();
        long begin = System.nanoTime();
        unanswered.begin(TALK);
        VoiceSessionTest noHandle = new VoiceSessionTest();
        noHandle.fault = Fault.NO_HANDLE;
        VoiceSession rejected = new VoiceSession(TALK, noHandle, noHandle, noHandle);
        assert !rejected.start() && noHandle.preparations == 0 && noHandle.starts == 0;
        rejected.stop();
        assert !rejected.start() && noHandle.stops == 0;
        for (int mode : new int[]{-1, 0, 3, 42}) {
            try {
                new VoiceSession(mode, noHandle, noHandle, noHandle);
                throw new AssertionError("Invalid voice mode accepted");
            } catch (IllegalArgumentException expected) {}
        }
        for (int code : new int[]{STOPPED, DENIED, FAILED, BUSY, NO_DEVICE}) {
            VoiceSessionTest test = new VoiceSessionTest();
            test.begin(TALK);
            test.state = code;
            test.verify(code);
            assert test.preparations == 0 && test.starts == 0 && test.writes == 0 && test.plays == 0;
        }
        VoiceSessionTest pending = new VoiceSessionTest();
        VoiceSession cancelled = pending.begin(MICROPHONE);
        cancelled.stop();
        pending.verify(STOPPED);
        assert pending.preparations == 0 && pending.starts == 0;

        for (int code : new int[]{NO_PERMISSION, LOCAL_DEVICE_ERROR}) {
            VoiceSessionTest test = new VoiceSessionTest();
            test.failPermission = code == NO_PERMISSION;
            test.failDevice = code == LOCAL_DEVICE_ERROR;
            test.begin(TALK);
            test.state = READY;
            test.verify(code);
            assert test.preparations == 1 && test.starts == 0 && test.writes == 0;
        }
        for (int mode : new int[]{TALK, MICROPHONE}) {
            VoiceSessionTest test = new VoiceSessionTest();
            VoiceSession call = test.begin(mode);
            test.state = READY;
            test.verify(STOPPED);
            call.stop();
            assert test.stops == 1 && test.preparations == 1 && test.starts == 1;
            assert test.writes == 4 && test.reads == (mode == TALK ? 4 : 0) && test.plays == test.reads;

            VoiceSessionTest blocked = new VoiceSessionTest();
            blocked.blockCapture = true;
            call = blocked.begin(mode);
            blocked.state = READY;
            assert blocked.inRead.await(2, TimeUnit.SECONDS);
            call.stop();
            blocked.verify(STOPPED);
            assert blocked.writes == 0 && blocked.plays == 0;
        }
        for (Fault fault : Fault.values()) {
            if (fault == Fault.NONE || fault == Fault.NO_HANDLE) continue;
            VoiceSessionTest edge = new VoiceSessionTest();
            edge.fault = fault;
            VoiceSession call = edge.begin(TALK);
            edge.state = READY;
            if (fault == Fault.PREPARE_BLOCKED) {
                assert edge.inPrepare.await(2, TimeUnit.SECONDS);
                call.stop();
            }
            int expected = switch (fault) {
                case CAPTURE_ERROR, CAPTURE_TOO_LONG, CAPTURE_STALLED -> LOCAL_DEVICE_ERROR;
                case REJECT_WRITE -> FAILED;
                default -> STOPPED;
            };
            edge.verify(expected);
            assert edge.starts == ((fault == Fault.PREPARE_BLOCKED || fault == Fault.PREPARE_ENDED) ? 0 : 1);
            assert edge.readySignals == edge.starts;
            assert edge.writes == ((fault == Fault.REJECT_WRITE || fault == Fault.END_DURING_READ) ? 1 : 0);
            assert edge.reads == (fault == Fault.END_DURING_READ ? 1 : 0);
            assert edge.plays == 0 && !call.start();
        }
        assert unanswered.finished.await(12, TimeUnit.SECONDS) : "permission handshake never timed out";
        unanswered.verify(FAILED);
        assert System.nanoTime() - begin >= 8_000_000_000L;
        assert unanswered.preparations == 0 && unanswered.starts == 0 && unanswered.writes == 0;
        System.out.println("PASS synthetic voice frames, denial, request and device timeout, cancellation, partial input and hang-up");
    }
}
