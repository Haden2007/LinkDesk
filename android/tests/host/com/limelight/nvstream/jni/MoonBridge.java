package com.limelight.nvstream.jni;

import java.util.ArrayList;
import java.util.List;

/** Host test class path only. Records calls where the production bridge would enter JNI. */
public final class MoonBridge {
    public static final List<String> events = new ArrayList<>();
    public static final class AudioConfiguration {}
    public static final AudioConfiguration AUDIO_CONFIGURATION_STEREO = new AudioConfiguration();
    public static volatile Runnable onInterrupt = () -> {};
    public static void interruptConnection() { events.add("interrupt"); onInterrupt.run(); }
    public static void stopConnection() { events.add("stop"); }
    public static void cleanupBridge() { events.add("cleanup"); }

    public static void sendMouseMove(short x, short y) { events.add("move"); }
    public static void sendMousePosition(short x, short y, short w, short h) { events.add("position"); }
    public static void sendMouseMoveAsMousePosition(short x, short y, short w, short h) { events.add("relative"); }
    public static void sendMouseButton(byte action, byte button) { events.add("button " + action + " " + button); }
    public static void sendMouseHighResScroll(short amount) { events.add("scroll " + amount); }
    public static void sendMouseHighResHScroll(short amount) { events.add("horizontal " + amount); }
    public static void sendKeyboardInput(short key, byte dir, byte modifier, byte flags) {
        events.add("key " + key + " " + dir);
    }
    public static int sendUtf8Text(byte[] data) { events.add("text"); return 0; }
    public static void sendMultiControllerInput(short n, short mask, int buttons, byte left, byte right,
                                                 short lx, short ly, short rx, short ry) {
        events.add("pad " + n + " " + buttons);
    }
    public static int sendControllerArrivalEvent(byte n, short mask, byte type, int buttons, short capabilities) {
        events.add("arrival"); return 0;
    }
    public static int sendControllerTouchEvent(byte n, byte type, int pointer, float x, float y, float pressure) {
        events.add("padTouch " + type); return 0;
    }
    public static int sendControllerMotionEvent(byte n, byte type, float x, float y, float z) {
        events.add("motion " + x); return 0;
    }
    public static int sendControllerBatteryEvent(byte n, byte state, byte percentage) {
        events.add("battery"); return 0;
    }
    public static int sendTouchEvent(byte type, int pointer, float x, float y, float pressure,
                                     float major, float minor, short rotation) {
        events.add("touch " + type); return 0;
    }
    public static int sendPenEvent(byte type, byte tool, byte buttons, float x, float y, float pressure,
                                   float major, float minor, short rotation, byte tilt) {
        events.add("pen " + type); return 0;
    }
}
