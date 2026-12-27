package com.limelight.nvstream;

import com.limelight.nvstream.jni.MoonBridge;

import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;

import static com.limelight.nvstream.jni.MoonBridge.events;

/** Stress the native stream ownership boundary without invoking C or network code. */
public final class NativeStreamTest {
    private static final int TIMEOUT = 3;

    private static void waitFor(CountDownLatch latch) {
        try {
            assert latch.await(TIMEOUT, TimeUnit.SECONDS) : "callback timeout";
        } catch (InterruptedException interrupted) {
            throw new AssertionError(interrupted);
        }
    }

    private static void cancelledBeforeStart() throws InterruptedException {
        NativeStream stale = new NativeStream();
        stale.stop();
        stale.start(() -> { throw new AssertionError("late native start"); });
        assert stale.isCancelled() && events.isEmpty();
    }

    private static void cancelledInQueue(ExecutorService pool) throws Exception {
        NativeStream active = new NativeStream(), pending = new NativeStream(), next = new NativeStream();
        active.start(() -> 0);
        CountDownLatch waiting = new CountDownLatch(1);
        Future<?> waiter = pool.submit(() -> {
            waiting.countDown();
            pending.start(() -> { throw new AssertionError("stale request ran"); });
            return null;
        });
        waitFor(waiting);
        pending.stop();
        waiter.get(TIMEOUT, TimeUnit.SECONDS);
        assert events.isEmpty() : events;
        active.stop();
        assert events.equals(List.of("interrupt", "stop", "cleanup")) : events;
        events.clear();
        next.start(() -> 0);
        pending.stop();
        active.stop();
        assert events.isEmpty() : "an old Activity stopped a new stream";
        next.stop();
        assert events.equals(List.of("interrupt", "stop", "cleanup")) : events;
    }

    private static void cancelledInStart(ExecutorService pool, boolean success) throws Exception {
        NativeStream active = new NativeStream(), next = new NativeStream();
        CountDownLatch started = new CountDownLatch(1), interrupted = new CountDownLatch(1);
        MoonBridge.onInterrupt = interrupted::countDown;
        Future<?> start = pool.submit(() -> {
            active.start(() -> {
                started.countDown();
                waitFor(interrupted);
                return success ? 0 : -1;
            });
            return null;
        });
        waitFor(started);
        Future<?> nextStart = pool.submit(() -> {
            next.start(() -> { events.add("next"); return 0; });
            return null;
        });
        active.stop();
        active.stop();
        start.get(TIMEOUT, TimeUnit.SECONDS);
        nextStart.get(TIMEOUT, TimeUnit.SECONDS);
        List<String> expected = success ? List.of("interrupt", "stop", "cleanup", "next") :
                List.of("interrupt", "cleanup", "next");
        assert events.equals(expected) : events;
        next.stop();
        MoonBridge.onInterrupt = () -> {};
    }

    public static void main(String[] args) throws Exception {
        ExecutorService pool = Executors.newFixedThreadPool(3);
        try {
            cancelledBeforeStart();
            for (int iteration = 0; iteration < 100; iteration++) {
                events.clear();
                cancelledInQueue(pool);
                events.clear();
                cancelledInStart(pool, iteration % 2 == 0);
            }
            events.clear();
            NativeStream failed = new NativeStream();
            failed.start(() -> -1);
            NativeStream next = new NativeStream();
            next.start(() -> 0);
            failed.stop();
            assert events.equals(List.of("cleanup")) : events;
            next.stop();
            events.clear();
            NativeStream throwing = new NativeStream();
            try {
                throwing.start(() -> { throw new IllegalStateException("synthetic decoder failure"); });
                throw new AssertionError("Startup failure suppressed");
            } catch (IllegalStateException expected) {}
            assert events.equals(List.of("cleanup"));
            NativeStream recovered = new NativeStream();
            recovered.start(() -> 0);
            throwing.stop();
            recovered.stop();
            assert events.equals(List.of("cleanup", "interrupt", "stop", "cleanup"));
        } finally {
            pool.shutdownNow();
        }
        System.out.println("PASS 100 startup cancellations, queued retries, late stops and failed native starts");
    }
}
