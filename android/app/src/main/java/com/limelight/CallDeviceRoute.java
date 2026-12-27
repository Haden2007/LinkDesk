package com.limelight;

/**
 * Per-call state of a single input or output. The UI publishes choices and
 * the audio worker applies them at a frame boundary, including rollbacks.
 * A successful setPreferredDevice is only a request, not a routing guarantee.
 */
final class CallDeviceRoute<T> {
    interface Driver<T> {
        boolean prefer(T device);
        boolean matches(T device);
    }

    interface Listener<T> {
        void fallback(int revision, T restored);
    }

    private static final long SETTLE_MS = 1200;
    private static final long CHECK_MS = 200;

    private static final class Choice<T> {
        final int revision;
        final T device;
        Choice(int revision, T device) { this.revision = revision; this.device = device; }
    }

    private final Listener<T> listener;
    private volatile Choice<T> requested;
    private Choice<T> processed;
    private T confirmed, preferred;
    private long nextCheck, mismatchedSince = -1;

    CallDeviceRoute(T initial, Listener<T> listener) {
        this.listener = listener;
        requested = new Choice<>(0, initial);
    }

    // Main thread. Only the newest choice may update the labels.
    void select(T device) { requested = new Choice<>(requested.revision + 1, device); }
    boolean isCurrent(int revision) { return requested.revision == revision; }

    // Audio worker. Avoid binder calls on every PCM frame.
    void update(Driver<T> driver, long now) {
        Choice<T> request = requested;
        if (request != processed) {
            boolean first = processed == null;
            processed = request;
            preferred = request.device;
            mismatchedSince = -1;
            if (first && preferred == null) return;
            if (!apply(driver, preferred)) {
                restore(driver, now);
                return;
            }
            if (preferred == null) confirmed = null;
            nextCheck = now;
        }
        if (preferred == null || now < nextCheck) return;
        nextCheck = now + CHECK_MS;
        boolean matches;
        try {
            matches = driver.matches(preferred);
        } catch (RuntimeException unavailable) {
            matches = false;
        }
        if (matches) {
            confirmed = preferred;
            mismatchedSince = -1;
        } else if (mismatchedSince < 0) {
            mismatchedSince = now;
        } else if (now - mismatchedSince >= SETTLE_MS) {
            restore(driver, now);
        }
    }

    private boolean apply(Driver<T> driver, T device) {
        try {
            return driver.prefer(device);
        } catch (RuntimeException unavailable) {
            return false;
        }
    }

    private void restore(Driver<T> driver, long now) {
        // An unplugged, previously working route must not be retried forever.
        if (confirmed == preferred || confirmed == null || !apply(driver, confirmed)) {
            confirmed = null;
            apply(driver, null);
        }
        preferred = confirmed;
        mismatchedSince = -1;
        nextCheck = now + CHECK_MS;
        listener.fallback(processed.revision, preferred);
    }
}
