package android.util;

/** JVM substitute for the Android Base64 decoder used by the QR parser. */
public final class Base64 {
    public static final int URL_SAFE = 8, NO_WRAP = 2, NO_PADDING = 1;

    public static byte[] decode(String value, int flags) {
        assert (flags & URL_SAFE) != 0;
        return java.util.Base64.getUrlDecoder().decode(value);
    }

    public static String encodeToString(byte[] value, int flags) {
        assert flags == (URL_SAFE | NO_PADDING | NO_WRAP);
        return java.util.Base64.getUrlEncoder().withoutPadding().encodeToString(value);
    }
}
