package com.limelight.utils;

import android.util.Base64;

import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.util.regex.Pattern;

/** Shared syntax check for QR, paste and saved invitations. Authentication stays in the native tunnel. */
public final class DirectInvitation {
    private static final Pattern FORMAT = Pattern.compile(
            "LD-[DFR]-[A-Za-z0-9_-]{24}[.][A-Za-z0-9_-]+([.][A-Za-z0-9_-]{43})?");
    private static final int BASE64 = Base64.URL_SAFE | Base64.NO_WRAP | Base64.NO_PADDING;

    private DirectInvitation() { }

    public static String parse(String raw) {
        if (raw == null) return null;
        String code = raw.trim();
        if (code.length() > 512 || !FORMAT.matcher(code).matches()) return null;
        int end = code.indexOf('.', 30);
        if (end < 0 && !code.startsWith("LD-D-")) return null;
        try {
            String endpoint = code.substring(30, end < 0 ? code.length() : end);
            byte[] bytes = Base64.decode(endpoint, BASE64);
            // Android's decoder accepts non-canonical trailing bits. The native
            // coordinator intentionally rejects them, including in the pin.
            if (!endpoint.equals(Base64.encodeToString(bytes, BASE64))) return null;
            if (end >= 0) {
                String pin = code.substring(end + 1);
                if (!pin.equals(Base64.encodeToString(Base64.decode(pin, BASE64), BASE64))) return null;
            }
            String url = new String(bytes, StandardCharsets.UTF_8);
            URI uri = URI.create(url);
            String host = uri.getHost();
            if (host == null || uri.getRawUserInfo() != null || uri.getPort() > 65535 ||
                    uri.getPort() == 0 || uri.getRawAuthority().endsWith(":") ||
                    !url.equals("https://" + uri.getRawAuthority())) return null;
            // Pinned R/D invitations address a host directly. Require a literal
            // endpoint and port without resolving any text supplied by a QR.
            if (end >= 0 && !code.startsWith("LD-F-") &&
                    (uri.getPort() < 1 || (!host.contains(":") && !isIPv4(host)))) return null;
            return code;
        } catch (IllegalArgumentException invalid) {
            return null;
        }
    }

    private static boolean isIPv4(String host) {
        String[] parts = host.split("[.]", -1);
        if (parts.length != 4) return false;
        for (String part : parts) {
            if (part.isEmpty() || part.length() > 3 || (part.length() > 1 && part.charAt(0) == '0')) return false;
            int value = 0;
            for (int i = 0; i < part.length(); i++) {
                char digit = part.charAt(i);
                if (digit < '0' || digit > '9') return false;
                value = value * 10 + digit - '0';
            }
            if (value > 255) return false;
        }
        return true;
    }
}
