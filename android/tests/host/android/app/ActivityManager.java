package android.app;

// Replaces the SDK's unimplemented method for these standalone JVM tests.
public final class ActivityManager {
    public static boolean monkey;
    public static boolean isUserAMonkey() { return monkey; }
}
