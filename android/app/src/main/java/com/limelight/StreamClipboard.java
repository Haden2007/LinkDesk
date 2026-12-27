package com.limelight;

import com.limelight.utils.LinkDeskDirect;

import java.nio.charset.StandardCharsets;
import java.util.Arrays;

/**
 * A one-shot clipboard exchange owned by the visible keyboard panel. All
 * methods run on the UI thread. Network I/O stays on the native worker.
 */
final class StreamClipboard {
    static final int MAX_BYTES = 16 * 1024;
    static final int PENDING = -1;
    static final int UNAVAILABLE = -2;
    static final int FAILED = -3;
    private static final int POLL_MS = 40;
    private static final int MAX_POLLS = 6000 / POLL_MS; // Native deadline is five seconds.

    interface Ui {
        boolean canUse();
        boolean post(Runnable task, int delayMs);
        void finish(boolean upload, int status, String text);
    }

    interface Transport {
        long start(boolean upload, byte[] payload);
        int poll(long id, byte[] buffer);
        void cancel(long id);
    }

    private static final Transport DIRECT = new Transport() {
        public long start(boolean upload, byte[] payload) {
            return LinkDeskDirect.nativeClipboardStart(upload, payload);
        }
        public int poll(long id, byte[] buffer) {
            return LinkDeskDirect.nativeClipboardPoll(id, buffer);
        }
        public void cancel(long id) {
            LinkDeskDirect.nativeClipboardCancel(id);
        }
    };

    private final Ui ui;
    private final Transport transport;
    private Request current;

    StreamClipboard(Ui ui) {
        this(ui, DIRECT);
    }

    StreamClipboard(Ui ui, Transport transport) {
        this.ui = ui;
        this.transport = transport;
    }

    boolean canStart() {
        return current == null && ui.canUse();
    }

    // Null downloads. An upload buffer is owned by this method and wiped as
    // soon as the native worker has taken its copy.
    void start(byte[] payload) {
        boolean upload = payload != null;
        long id = 0;
        try {
            if (!canStart()) return;
            if (!upload || (payload.length > 0 && payload.length <= MAX_BYTES)) {
                id = transport.start(upload, payload);
            }
        } catch (UnsatisfiedLinkError ignored) {
            // A local build may still be using an older direct library.
        } finally {
            if (upload) Arrays.fill(payload, (byte) 0);
        }
        if (id <= 0) {
            ui.finish(upload, FAILED, null);
            return;
        }
        current = new Request(id, upload);
        if (!ui.post(current, POLL_MS)) cancel();
    }

    void cancel() {
        Request request = current;
        current = null;
        if (request != null) {
            try {
                transport.cancel(request.id);
            } catch (UnsatisfiedLinkError ignored) {
                // Never revive a stale Java callback after cancellation.
            }
        }
    }

    private final class Request implements Runnable {
        final long id;
        final boolean upload;
        final byte[] buffer;
        int polls;

        Request(long id, boolean upload) {
            this.id = id;
            this.upload = upload;
            this.buffer = upload ? null : new byte[MAX_BYTES];
        }

        @Override
        public void run() {
            if (current != this) return;
            if (!ui.canUse()) {
                cancel();
                return;
            }
            int status;
            try {
                status = transport.poll(id, buffer);
            } catch (UnsatisfiedLinkError ignored) {
                status = FAILED;
            }
            if (status == PENDING && ++polls < MAX_POLLS && ui.post(this, POLL_MS)) return;
            String text = null;
            if (!upload && status > 0 && status <= MAX_BYTES) {
                text = new String(buffer, 0, status, StandardCharsets.UTF_8);
                status = 0;
            } else if (status != UNAVAILABLE && !(upload && status == 0)) {
                status = FAILED;
            }
            if (buffer != null) Arrays.fill(buffer, (byte) 0);
            if (status == FAILED) cancel();
            else current = null;
            if (ui.canUse()) ui.finish(upload, status, text);
        }
    }
}
