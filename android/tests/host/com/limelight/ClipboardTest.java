package com.limelight;

import java.nio.charset.StandardCharsets;
import java.util.ArrayDeque;
import java.util.Arrays;

/** No system clipboard or real connection. Permission replies arrive on demand. */
public final class ClipboardTest implements StreamClipboard.Ui, StreamClipboard.Transport {
    private final ArrayDeque<Runnable> tasks = new ArrayDeque<>();
    private final StreamClipboard transfer = new StreamClipboard(this, this);
    private boolean allowed = true, postAllowed = true, failStart, oldNative;
    private long nextId, active;
    private int starts, cancellations, polls, sent, finishes, result;
    private int reply = StreamClipboard.PENDING;
    private byte[] pending, received;
    private String copied;

    @Override public boolean canUse() { return allowed; }
    @Override public boolean post(Runnable task, int ms) {
        assert ms > 0;
        if (postAllowed) tasks.addLast(task);
        return postAllowed;
    }
    @Override public void finish(boolean upload, int status, String text) {
        assert allowed;
        assert status == 0 || status == StreamClipboard.FAILED || status == StreamClipboard.UNAVAILABLE;
        assert (!upload && status == 0) == (text != null);
        finishes++;
        result = status;
        copied = text;
    }
    @Override public long start(boolean upload, byte[] payload) {
        starts++;
        assert allowed && active == 0 && upload == (payload != null);
        if (oldNative) throw new UnsatisfiedLinkError();
        if (failStart) return 0;
        pending = upload ? payload.clone() : null;
        return active = ++nextId;
    }
    @Override public int poll(long id, byte[] buffer) {
        assert active == id && allowed;
        polls++;
        if (reply == StreamClipboard.PENDING) return reply;
        if (buffer != null && received != null && reply == received.length) {
            System.arraycopy(received, 0, buffer, 0, received.length);
        } else if (reply == 0 && pending != null) {
            assert pending[0] == 'A';
            sent++;
        }
        active = 0;
        pending = null;
        return reply;
    }
    @Override public void cancel(long id) {
        assert id > 0 && (active == id || active == 0);
        cancellations++;
        pending = null;
        active = 0;
    }
    private void advance() { tasks.removeFirst().run(); }

    private void test() {
        allowed = false;
        transfer.start(null);
        transfer.start(new byte[] {'A'});
        assert starts == 0 && finishes == 0 && tasks.isEmpty();
        allowed = true;
        transfer.start(new byte[0]);
        transfer.start(new byte[StreamClipboard.MAX_BYTES + 1]);
        assert starts == 0 && finishes == 2 && result == StreamClipboard.FAILED;
        failStart = true;
        transfer.start(null);
        assert starts == 1 && finishes == 3 && result == StreamClipboard.FAILED;
        failStart = false;
        oldNative = true;
        transfer.start(null);
        assert starts == 2 && finishes == 4 && transfer.canStart();
        oldNative = false;

        // Pause or read-only while waiting for the PC's authorization.
        byte[] upload = "A-test".getBytes(StandardCharsets.UTF_8);
        transfer.start(upload);
        assert Arrays.equals(upload, new byte[upload.length]);
        transfer.start(null);
        assert starts == 3 && tasks.size() == 1 && !transfer.canStart();
        advance();
        assert polls == 1 && pending != null;
        allowed = false;
        reply = 0;
        advance();
        assert cancellations == 1 && pending == null && sent == 0 && finishes == 4;
        allowed = true;

        // An old callback arriving after another panel opens must not poll
        // its replacement or place stale text onto the local clipboard.
        for (int i = 0; i < 500; i++) {
            transfer.start(null);
            transfer.cancel();
            transfer.cancel();
            transfer.start(new byte[] {'A'});
            int before = polls;
            advance();
            assert polls == before && !transfer.canStart();
            advance();
            assert sent == i + 1 && transfer.canStart() && copied == null;
        }
        String sample = "多行文字\nA • 🚀";
        received = sample.getBytes(StandardCharsets.UTF_8);
        reply = received.length;
        transfer.start(null);
        advance();
        assert sample.equals(copied) && result == 0;
        received = new byte[StreamClipboard.MAX_BYTES];
        Arrays.fill(received, (byte) 'A');
        reply = received.length;
        transfer.start(null);
        advance();
        assert copied.length() == received.length && result == 0;

        for (int failure : new int[] {StreamClipboard.UNAVAILABLE, StreamClipboard.FAILED, 0, reply + 1}) {
            reply = failure;
            transfer.start(null);
            advance();
            assert copied == null && transfer.canStart();
            assert result == (failure == StreamClipboard.UNAVAILABLE ? failure : StreamClipboard.FAILED);
        }
        reply = StreamClipboard.UNAVAILABLE;
        transfer.start(new byte[] {'A'});
        advance();
        assert result == StreamClipboard.UNAVAILABLE && sent == 500;
        reply = StreamClipboard.PENDING;
        transfer.start(null);
        for (int i = 0; i < 200 && !tasks.isEmpty(); i++) advance();
        assert transfer.canStart() && result == StreamClipboard.FAILED && active == 0 && tasks.isEmpty();
        postAllowed = false;
        transfer.start(null);
        assert transfer.canStart() && active == 0 && tasks.isEmpty();
    }

    public static void main(String[] args) {
        new ClipboardTest().test();
        System.out.println("PASS clipboard gating, permission race, 500 cancelled callbacks, UTF-8, limits and timeout");
    }
}
