package com.limelight.binding.input.touch;

import android.os.Handler;

import com.limelight.nvstream.NvConnection;

/**
 * Keep short taps visible to applications polling button state, but never let
 * the delayed up linger into another tap, a drag or a change of input mode.
 * All operations are performed on the UI thread.
 */
final class TapRelease implements Runnable {
    private final Handler handler;
    private final NvConnection connection;
    private final byte button;
    private boolean pending;

    TapRelease(Handler handler, NvConnection connection, byte button) {
        this.handler = handler;
        this.connection = connection;
        this.button = button;
    }

    void schedule() {
        pending = true;
        handler.postDelayed(this, 100);
    }

    void finish() {
        if (!pending) return;
        handler.removeCallbacks(this);
        run();
    }

    @Override public void run() {
        if (!pending) return;
        pending = false;
        connection.sendMouseButtonUp(button);
    }
}
