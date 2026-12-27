package com.limelight;

import android.content.Context;
import android.os.SystemClock;
import android.view.MotionEvent;
import android.view.View;

import com.limelight.binding.input.touch.AbsoluteTouchContext;
import com.limelight.binding.input.touch.RelativeTouchContext;
import com.limelight.binding.input.touch.TouchContext;
import com.limelight.nvstream.NvConnection;
import com.limelight.nvstream.StreamConfiguration;
import com.limelight.preferences.PreferenceConfiguration;
import com.limelight.ui.StreamView;
import com.limelight.ui.VirtualMouseView;

/** Real Android Views and touch dispatch with a local sink replacing the stream. */
final class TouchInputTest {
    private static final class Pointer extends NvConnection {
        String buttons = "";
        int x, y, moves, wheel, horizontal;

        Pointer(Context context) {
            super(context, null, 0, "", new StreamConfiguration.Builder().build(), null, null);
        }

        @Override public void sendMousePosition(short x, short y, short width, short height) {
            check(x >= 0 && y >= 0 && x < width && y < height, "Pointer inside stream");
            this.x = x;
            this.y = y;
            moves++;
        }
        @Override public void sendMouseButtonDown(byte code) { buttons += "+" + code; }
        @Override public void sendMouseButtonUp(byte code) { buttons += "-" + code; }
        @Override public void sendMouseHighResScroll(short amount) { wheel += amount; }
        @Override public void sendMouseHighResHScroll(short amount) { horizontal += amount; }
    }

    private static void event(View target, int action, float x, float y) {
        long time = SystemClock.uptimeMillis();
        MotionEvent event = MotionEvent.obtain(time, time, action, x, y, 0);
        try {
            check(target.dispatchTouchEvent(event), "Unhandled mouse gesture");
        } finally {
            event.recycle();
        }
    }

    static void run(Context context, View game) {
        StreamView stream = game.findViewById(R.id.surfaceView);
        check(stream.getWidth() > 500 && stream.getHeight() > 300, "Stream test layout");
        Pointer pointer = new Pointer(context);
        for (TouchContext tap : new TouchContext[]{new AbsoluteTouchContext(pointer, 0, stream),
                new RelativeTouchContext(pointer, 0, 1280, 720, stream, new PreferenceConfiguration())}) {
            tap.setPointerCount(1);
            pointer.buttons = "";
            tap.touchDownEvent(200, 200, 1000, true);
            tap.touchUpEvent(200, 200, 1010);
            tap.touchDownEvent(200, 200, 1020, true);
            tap.touchUpEvent(200, 200, 1030);
            check(pointer.buttons.equals("+1-1+1"), "Rapid double tap " + pointer.buttons);
            tap.cancelTouch();
            tap.cancelTouch();
            check(pointer.buttons.equals("+1-1+1-1"), "Tap cancellation " + pointer.buttons);
        }

        VirtualMouseView mouse = game.findViewById(R.id.linkdeskVirtualMouse);
        mouse.bind(stream, pointer, () -> {});
        mouse.setAvailable(true);
        mouse.setSoundEffectsEnabled(false);
        LinkDeskSmokeRunner.layout(game, 1152, 810);
        if (!mouse.usesVirtualButtons()) mouse.findViewById(R.id.linkdeskMouseCompact).performClick();
        LinkDeskSmokeRunner.layout(game, 1152, 810);
        View panel = mouse.findViewById(R.id.linkdeskMousePanel);
        View cursor = mouse.findViewById(R.id.linkdeskMousePointer);
        View grip = mouse.findViewById(R.id.linkdeskMouseGrip);
        View left = mouse.findViewById(R.id.linkdeskMouseLeft);
        check(mouse.usesVirtualButtons() && left.getVisibility() == View.VISIBLE, "Expand mouse");
        pointer.buttons = "";
        int moves = pointer.moves;
        float panelX = panel.getX(), cursorX = cursor.getX(), panelY = panel.getY(), cursorY = cursor.getY();
        event(grip, MotionEvent.ACTION_DOWN, 100, 64);
        event(grip, MotionEvent.ACTION_MOVE, 20, 4);
        event(grip, MotionEvent.ACTION_UP, 20, 4);
        check(pointer.moves > moves && pointer.buttons.isEmpty(), "Dragging the mouse must not click");
        check(panel.getX() == panelX - 80 && cursor.getX() == cursorX - 80 &&
                panel.getY() == panelY - 60 && cursor.getY() == cursorY - 60, "Pointer and panel must move together");
        int x = pointer.x, y = pointer.y;
        event(left, MotionEvent.ACTION_DOWN, 9, 9);
        event(left, MotionEvent.ACTION_UP, 9, 9);
        check(pointer.x == x && pointer.y == y && pointer.buttons.equals("+1-1"), "Left click at the cursor");
        mouse.findViewById(R.id.linkdeskMouseRight).performClick();
        mouse.findViewById(R.id.linkdeskMouseMiddle).performClick();
        check(pointer.buttons.equals("+1-1+3-3+2-2"), "Right and middle clicks");
        pointer.buttons = "";
        View wheel = mouse.findViewById(R.id.linkdeskMouseWheel);
        event(wheel, MotionEvent.ACTION_DOWN, 10, 4);
        event(wheel, MotionEvent.ACTION_UP, 10, 4);
        check(pointer.wheel == 120 && pointer.buttons.isEmpty(), "Up wheel must not click");
        event(wheel, MotionEvent.ACTION_DOWN, 10, wheel.getHeight() - 4);
        event(wheel, MotionEvent.ACTION_UP, 10, wheel.getHeight() - 4);
        check(pointer.wheel == 0 && pointer.buttons.isEmpty(), "Down wheel must not click");
        event(wheel, MotionEvent.ACTION_DOWN, 10, 40);
        event(wheel, MotionEvent.ACTION_MOVE, 10, 8);
        event(wheel, MotionEvent.ACTION_UP, 10, 8);
        check(pointer.wheel == 240 && pointer.buttons.isEmpty(), "Wheel swipe");
        mouse.setAvailable(false);
        left.performClick();
        check(!mouse.usesVirtualButtons() && pointer.buttons.isEmpty(), "Hidden mouse must not click");
    }

    private static void check(boolean value, String message) {
        if (!value) throw new AssertionError(message);
    }
}
