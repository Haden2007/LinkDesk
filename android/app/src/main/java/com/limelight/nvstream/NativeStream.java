package com.limelight.nvstream;

import com.limelight.nvstream.jni.MoonBridge;

/**
 * The native decoder/input bridge is process-wide. A discarded Activity may
 * still be negotiating or waiting for the previous stream to shut down. Its
 * stop must never interrupt another Activity's stream, nor free its slot.
 */
final class NativeStream {
    interface Start { int run(); }

    private static final Object slot = new Object();
    private static NativeStream owner;
    private volatile boolean cancelled;
    private boolean attempted;

    boolean isCancelled() { return cancelled; }

    synchronized void start(Start operation) throws InterruptedException {
        if (attempted) return;
        attempted = true;
        synchronized (slot) {
            while (!cancelled && owner != null) slot.wait();
            if (cancelled) return;
            owner = this;
        }
        boolean running = false;
        try {
            running = !cancelled && operation.run() == 0;
        } finally {
            // A failed native start already tears down its own C resources.
            if (!running) release();
        }
    }

    void stop() {
        synchronized (slot) {
            if (cancelled) return;
            cancelled = true;
            if (owner != this) {
                slot.notifyAll();
                return;
            }
            // Only this interrupt may run concurrently with a native start.
            MoonBridge.interruptConnection();
        }
        synchronized (this) {
            synchronized (slot) {
                if (owner != this) return; // startup failed during interruption
            }
            try {
                MoonBridge.stopConnection();
            } finally {
                release();
            }
        }
    }

    private void release() {
        synchronized (slot) {
            MoonBridge.cleanupBridge();
            owner = null;
            slot.notifyAll();
        }
    }
}
