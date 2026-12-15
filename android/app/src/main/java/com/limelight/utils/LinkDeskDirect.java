package com.limelight.utils;

import android.content.Context;
import android.os.SystemClock;
import android.util.AtomicFile;
import android.util.Log;

import com.limelight.R;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import org.json.JSONException;
import org.json.JSONObject;

public final class LinkDeskDirect {
    public static final String ADDRESS = "127.0.0.2";
    private static final boolean AVAILABLE;
    private static volatile String activeCode;

    static {
        boolean loaded;
        try {
            System.loadLibrary("linkdesk_direct");
            loaded = true;
        } catch (LinkageError error) {
            loaded = false;
        }
        AVAILABLE = loaded;
    }

    private LinkDeskDirect() {}

    public static final class ConnectionException extends IOException {
        public final int messageId;

        private ConnectionException(String failure) {
            super("Direct path is unavailable");
            int delimiter = failure.indexOf(':');
            String reason = delimiter < 0 ? failure : failure.substring(0, delimiter);
            messageId = switch (reason) {
                case "iceFailed" -> R.string.linkdesk_direct_udp_failed;
                case "authenticationFailed" -> R.string.linkdesk_direct_secure_failed;
                case "expired" -> R.string.linkdesk_direct_no_offer;
                default -> R.string.linkdesk_direct_failed;
            };
            Log.i("LinkDeskDirect", "Connection failed: " + switch (reason) {
                case "iceFailed", "authenticationFailed", "expired", "timeout", "closed" -> reason;
                default -> "unavailable";
            });
        }
    }

    public static boolean isAvailable() {
        return AVAILABLE;
    }

    public static boolean isInvitation(String code) {
        return code != null && code.length() <= 512 &&
                (isFixedInvitation(code) || code.startsWith("LD-D-"));
    }

    private static boolean isFixedInvitation(String code) {
        return isPersistentInvitation(code) || (code != null && code.startsWith("LD-R-"));
    }

    public static boolean isPersistentInvitation(String code) {
        return code != null && code.startsWith("LD-F-");
    }

    public static int probeFixedInvitation(String code) {
        return AVAILABLE && isPersistentInvitation(code) ? nativeProbeFixedInvitation(code) : -1;
    }

    public static boolean isConnected() {
        if (!AVAILABLE) return false;
        try {
            return "connected".equals(new JSONObject(nativePoll()).optString("State"));
        } catch (JSONException error) {
            return false;
        }
    }

    public static String currentCode() {
        return isConnected() ? activeCode : null;
    }

    @FunctionalInterface
    public interface NetworkCheck {
        boolean isCurrent();
    }

    public static final class NetworkChangedException extends IOException {}

    private static void checkNetwork(NetworkCheck network) throws NetworkChangedException {
        if (!network.isCurrent()) {
            Log.i("LinkDeskDirect", "Restarting connection after the default network changed");
            throw new NetworkChangedException();
        }
    }

    public static void connect(String code, NetworkCheck network, Runnable onChecking) throws IOException, InterruptedException {
        checkNetwork(network);
        if (!AVAILABLE || !isInvitation(code) || nativeStart(code) != 0) {
            throw new IOException("Direct invitation was not accepted");
        }
        boolean connected = false;
        boolean checking = false;
        try {
            long deadline = SystemClock.elapsedRealtime() + 55000;
            while (SystemClock.elapsedRealtime() < deadline) {
                checkNetwork(network);
                JSONObject status = new JSONObject(nativePoll());
                String state = status.optString("State");
                if ("connected".equals(state)) {
                    activeCode = code;
                    connected = true;
                    return;
                }
                if ("error".equals(state)) throw new ConnectionException(status.optString("Value"));
                if ("closed".equals(state)) throw new ConnectionException("closed");
                if (!checking && "checking".equals(state)) {
                    checking = true;
                    onChecking.run();
                }
                Thread.sleep(100);
            }
            throw new ConnectionException("timeout");
        } catch (JSONException error) {
            throw new IOException("Direct state could not be read", error);
        } finally {
            if (!connected) stop();
        }
    }

    public static void stop() {
        activeCode = null;
        if (AVAILABLE) nativeStop();
    }

    public static void disconnectAndWait() throws IOException, InterruptedException {
        stop();
        try {
            long deadline = SystemClock.elapsedRealtime() + 5000;
            while (SystemClock.elapsedRealtime() < deadline) {
                String state = new JSONObject(nativePoll()).optString("State");
                if ("error".equals(state) || "closed".equals(state)) return;
                Thread.sleep(100);
            }
        } catch (JSONException error) {
            throw new IOException("Direct state could not be read", error);
        }
        throw new IOException("Previous direct connection is still closing");
    }

    private static AtomicFile routeFile(Context context) {
        return new AtomicFile(new File(context.getNoBackupFilesDir(), "linkdesk-direct-route.json"));
    }

    public static JSONObject savedRoute(Context context) {
        try {
            return new JSONObject(new String(routeFile(context).readFully(), StandardCharsets.UTF_8));
        } catch (IOException | JSONException error) {
            return new JSONObject();
        }
    }

    public static void remember(Context context, String uuid, String code) {
        if (uuid == null || !isFixedInvitation(code)) return;
        AtomicFile file = routeFile(context);
        FileOutputStream stream = null;
        try {
            JSONObject route = new JSONObject().put("uuid", uuid).put("code", code);
            stream = file.startWrite();
            stream.write(route.toString().getBytes(StandardCharsets.UTF_8));
            file.finishWrite(stream);
        } catch (IOException | JSONException error) {
            if (stream != null) file.failWrite(stream);
        }
    }

    public static void forget(Context context, String uuid) {
        if (uuid != null && uuid.equals(savedRoute(context).optString("uuid"))) {
            routeFile(context).delete();
            stop();
        }
    }

    private static native int nativeStart(String code);
    private static native int nativeProbeFixedInvitation(String code);
    private static native String nativePoll();
    private static native void nativeStop();
    static native int nativeFileStart(boolean upload, String path, String partialPath, boolean folder);
    static native String nativeFilePoll();
    static native void nativeFileCancel(boolean discardPartial);

    public static native String nativeClipboardText();

    public static native int nativeSubmitClipboard(byte[] utf8);
}
