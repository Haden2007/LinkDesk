import com.limelight.binding.input.ScrollAxis;
import com.limelight.nvstream.NvConnection;
import com.limelight.nvstream.StreamConfiguration;
import static com.limelight.nvstream.jni.MoonBridge.events;

import java.util.List;
import java.util.Random;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;

public final class SessionInputTest {
    private static final byte B = 1;
    private static final short K = 65;
    private static final short[] CTRL = {17};
    private static final byte[] DATA = {1, 2};

    private static NvConnection connection(boolean view, boolean locked) {
        StreamConfiguration config = new StreamConfiguration.Builder().setViewOnly(view, locked)
                .setResolution(2560, 1600).setBitrate(30_000).setAdaptiveRate(true)
                .setAttachedGamepadMask(3).setPersistGamepadsAfterDisconnect(true).build();
        assert config.getAttachedGamepadMask() == (view || locked ? 0 : 3);
        assert config.getPersistGamepadsAfterDisconnect() == !(view || locked);
        assert config.getBitrate() == 30_000 && config.isAdaptiveRate();
        assert config.getWidth() == 2560 && config.getHeight() == 1600;
        return new NvConnection(null, null, 0, "", config, null, null);
    }

    private static void exercise(NvConnection c) {
        c.sendMouseMove(K, K);
        c.sendMousePosition(K, K, K, K);
        c.sendMouseMoveAsMousePosition(K, K, K, K);
        c.sendMouseButtonDown(B);
        c.sendMouseScroll(B);
        c.sendMouseHScroll(B);
        c.sendMouseHighResScroll(K);
        c.sendMouseHighResHScroll(K);
        c.sendUtf8Text("a");
        c.sendClipboardText(DATA);
        c.sendTouchEvent(B, 2, .1f, .2f, .5f, 1, 1, K);
        c.sendPenEvent(B, B, B, .1f, .2f, .5f, 1, 1, K, B);
        c.sendControllerArrivalEvent(B, K, B, 0, K);
        c.sendControllerInput(B, K, 10, B, B, K, K, K, K);
        c.sendControllerBatteryEvent(B, B, B);
        c.sendControllerMotionEvent(B, (byte) 2, 1, 2, 3);
        c.sendControllerTouchEvent(B, B, 0, 1, 2, 3);
        c.sendKeyboardInput(K, (byte) 3, B, B);
    }

    private static void blocked(NvConnection c) {
        events.clear();
        exercise(c);
        assert !c.sendKeyboardShortcut((short)17, K, B);
        assert !c.pressOnScreenKey(K, CTRL, B);
        assert !c.sendClipboardText(DATA);
        assert c.sendControllerArrivalEvent(B, K, B, 0, K) == -5501;
        c.sendMouseButtonUp(B);
        c.releaseOnScreenKey();
        c.releaseInput();
        assert events.isEmpty() : events;
    }

    private static void latePeripheralEvents() throws InterruptedException {
        NvConnection connection = connection(false, false);
        events.clear();
        CountDownLatch held = new CountDownLatch(1), resume = new CountDownLatch(1), complete = new CountDownLatch(1);
        Thread peripheral = new Thread(() -> {
            connection.sendMouseButtonDown(B);
            connection.sendKeyboardInput(K, (byte)3, B, B);
            held.countDown();
            try {
                if (!resume.await(3, TimeUnit.SECONDS)) return;
            } catch (InterruptedException interrupted) {
                Thread.currentThread().interrupt();
                return;
            }
            for (int i = 0; i < 500; i++) {
                exercise(connection);
                connection.sendKeyboardInput(K, (byte)4, B, B);
                connection.sendMouseButtonUp(B);
            }
            complete.countDown();
        }, "Synthetic peripheral");
        peripheral.start();
        assert held.await(3, TimeUnit.SECONDS);
        connection.setViewOnly(true);
        resume.countDown();
        peripheral.join(3000);
        assert !peripheral.isAlive() && complete.getCount() == 0;
        assert events.equals(List.of("button 7 1", "key 65 3", "key 65 4", "button 8 1")) : events;
        connection.releaseInput();
        assert events.size() == 4;
    }

    public static void main(String[] args) throws Exception {
        latePeripheralEvents();
        NvConnection locked = connection(false, true);
        for (int i = 0; i < 10; i++) {
            locked.setViewOnly(i % 2 == 0);
            assert locked.isViewOnly();
            blocked(locked);
        }
        NvConnection normal = connection(true, false);
        blocked(normal);
        normal.setViewOnly(false);
        exercise(normal);
        assert events.size() == 18 && events.contains("arrival") && events.contains("battery") : events;
        events.clear();
        normal.setViewOnly(true);
        normal.setViewOnly(true);
        assert events.equals(List.of("key 65 4", "button 8 1", "touch 7", "pen 7", "pad 1 0",
                "padTouch 7", "motion 0.0")) : events;
        blocked(normal);
        normal.setViewOnly(false);
        normal.sendMouseButtonUp(B);
        normal.sendKeyboardInput(K, (byte)4, B, B);
        assert events.isEmpty() : events;
        normal.sendKeyboardInput(K, (byte)3, B, B);
        normal.sendKeyboardInput(K, (byte)4, B, B);
        normal.sendMouseButtonDown(B);
        normal.sendMouseButtonUp(B);
        assert events.equals(List.of("key 65 3", "key 65 4", "button 7 1", "button 8 1")) : events;
        events.clear();
        assert normal.pressOnScreenKey(K, CTRL, B);
        normal.setViewOnly(true);
        assert events.equals(List.of("key 17 3", "key 65 3", "key 65 4", "key 17 4")) : events;
        blocked(normal);
        normal.setViewOnly(false);
        normal.sendMouseHighResScroll((short) 0);
        normal.sendMouseHighResHScroll((short) 0);
        normal.setScrollReversed(true);
        normal.sendMouseHighResScroll(Short.MIN_VALUE);
        normal.sendMouseHighResHScroll((short) 31);
        assert events.equals(List.of("scroll 32767", "horizontal -31")) : events;
        events.clear();
        normal.sendKeyboardInput((short)17, (byte)3, B, B);
        assert !normal.sendKeyboardShortcut((short)17, K, B);
        assert !normal.sendClipboardText(DATA);
        normal.sendKeyboardInput((short)17, (byte)4, B, B);
        assert normal.pressOnScreenKey(K, CTRL, B);
        CTRL[0] = 18;
        normal.sendKeyboardInput((short)66, (byte)3, B, B);
        normal.releaseInput();
        CTRL[0] = 17;
        assert events.equals(List.of("key 17 3", "key 17 4", "key 17 3", "key 65 3",
                "key 65 4", "key 17 4", "key 66 3", "key 66 4")) : events;
        events.clear();
        for (byte button = 1; button <= 5; button++) normal.sendMouseButtonDown(button);
        normal.releaseInput();
        normal.releaseInput();
        assert events.size() == 10 : events;
        for (int i = 0; i < 5; i++) {
            assert events.get(i).equals("button 7 " + (i + 1));
            assert events.get(i + 5).equals("button 8 " + (i + 1));
        }
        android.app.ActivityManager.monkey = true;
        blocked(connection(false, false));

        ScrollAxis wheel = new ScrollAxis();
        for (float direction : new float[]{1, -1}) {
            int amount = 0;
            for (int i = 0; i < 1000; i++) amount += wheel.consume(direction * .001f);
            assert amount == direction * 120 : amount;
        }
        assert wheel.consume(Float.NaN) == 0 && wheel.consume(Float.POSITIVE_INFINITY) == 0;
        assert wheel.consume(300) == Short.MAX_VALUE && wheel.consume(-300) == -Short.MAX_VALUE;
        assert wheel.consume(.003f) == 0;
        wheel.reset();
        assert wheel.consume(.003f) == 0 && wheel.consume(.003f) == 1;
        wheel.reset();
        Random random = new Random(645);
        double trueUnits = 0;
        int reported = 0;
        for (int sample = 0; sample < 10000; sample++) {
            float step = (random.nextFloat() - .5f) / 10f;
            trueUnits += step * 120d;
            reported += wheel.consume(step);
            assert Math.abs(reported - trueUnits) <= .50000001 : "lost sub-tick wheel motion";
        }
        System.out.println("PASS locked and temporary view-only, native input boundary, releases, scroll and quality");
    }
}
