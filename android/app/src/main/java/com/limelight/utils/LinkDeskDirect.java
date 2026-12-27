package com.limelight.utils;

import android.content.Context;
import android.os.SystemClock;
import android.preference.PreferenceManager;
import android.util.Log;

import com.limelight.R;
import com.limelight.binding.PlatformBinding;
import java.io.File;
import java.io.IOException;
import java.util.Arrays;
import java.util.List;
import org.json.JSONException;
import org.json.JSONObject;

public final class LinkDeskDirect {
    public static final String ADDRESS = "127.0.0.2";
    private static final boolean AVAILABLE;
    private static final DirectPeer ACTIVE = new DirectPeer();
    private static RouteStore saved;
    private static volatile Context application;
    private static int talkId;
    private static long talkGeneration;

    public static void initialize(Context context) {
        application = context.getApplicationContext();
    }

    public static boolean hasFallback(Context context) {
        File helper = new File(context.getApplicationInfo().nativeLibraryDir, "liblinkdesk_iroh.so");
        return helper.isFile() && helper.canExecute();
    }

    public static boolean fallbackEnabled(Context context) {
        return PreferenceManager.getDefaultSharedPreferences(context).getBoolean("linkdesk_enable_fallback", true)
                && hasFallback(context);
    }

    private static String fallbackPath(String code) {
        Context context = application;
        if (context == null || !isPersistentInvitation(code) || !fallbackEnabled(context)) return "";
        return new File(context.getApplicationInfo().nativeLibraryDir, "liblinkdesk_iroh.so").getAbsolutePath();
    }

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
        return code != null && code.equals(DirectInvitation.parse(code));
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
        synchronized (ACTIVE) {
            return ACTIVE.code() != null && isConnected() ? ACTIVE.code() : null;
        }
    }

    public static String codeFor(String uuid) {
        synchronized (ACTIVE) {
            String code = ACTIVE.codeFor(uuid);
            return code != null && isConnected() ? code : null;
        }
    }

    public static long tunnel(String invitation) {
        synchronized (ACTIVE) {
            return isConnected() ? ACTIVE.generationFor(invitation) : 0;
        }
    }

    /** HTTP traffic on the shared loopback address belongs to one live tunnel. */
    public static long activeTunnel() {
        synchronized (ACTIVE) {
            return ACTIVE.code() != null && isConnected() ? ACTIVE.generationFor(ACTIVE.code()) : 0;
        }
    }

    public static boolean bindPeer(String invitation, String uuid, long generation) {
        synchronized (ACTIVE) {
            return ACTIVE.current(generation) && isConnected() && ACTIVE.bind(invitation, uuid);
        }
    }

    public static boolean canDiscover(String uuid) {
        synchronized (ACTIVE) {
            return ACTIVE.canDiscover(uuid) && isConnected();
        }
    }

    public static boolean ownsStream(long generation, String uuid) {
        synchronized (ACTIVE) {
            return ACTIVE.ownsStream(generation, uuid) && isConnected();
        }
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
        connect(code, network, onChecking, () -> {});
    }

    public static void connect(String code, NetworkCheck network, Runnable onChecking, Runnable onFallback)
            throws IOException, InterruptedException {
        checkNetwork(network);
        long generation;
        synchronized (ACTIVE) {
            if (!AVAILABLE || talkId != 0 || !isInvitation(code) || nativeStartWithRelay(code, fallbackPath(code)) != 0) {
                throw new IOException("Direct invitation was not accepted");
            }
            generation = ACTIVE.begin();
        }
        boolean connected = false;
        boolean checking = false;
        boolean fallback = false;
        try {
            long deadline = SystemClock.elapsedRealtime() + 55000;
            while (SystemClock.elapsedRealtime() < deadline) {
                checkNetwork(network);
                JSONObject status;
                synchronized (ACTIVE) {
                    if (!ACTIVE.current(generation)) throw new IOException("Direct connection cancelled");
                    status = new JSONObject(nativePoll());
                }
                String state = status.optString("State");
                if ("connected".equals(state)) {
                    synchronized (ACTIVE) {
                        if (!ACTIVE.connected(generation, code)) throw new IOException("Direct connection cancelled");
                        connected = true;
                    }
                    return;
                }
                if ("error".equals(state)) throw new ConnectionException(status.optString("Value"));
                if ("closed".equals(state)) throw new ConnectionException("closed");
                if (!checking && "checking".equals(state)) {
                    checking = true;
                    onChecking.run();
                }
                if (!fallback && "fallback".equals(state)) {
                    fallback = true;
                    onFallback.run();
                }
                Thread.sleep(100);
            }
            throw new ConnectionException("timeout");
        } catch (JSONException error) {
            throw new IOException("Direct state could not be read", error);
        } finally {
            synchronized (ACTIVE) {
                if (!connected && ACTIVE.current(generation)) stop();
            }
        }
    }

    public static void stop() {
        synchronized (ACTIVE) {
            ACTIVE.begin();
            if (AVAILABLE) nativeStop();
        }
    }

    public static void stopInvitation(String invitation, long generation) {
        synchronized (ACTIVE) {
            if (ACTIVE.current(generation) && invitation != null && invitation.equals(ACTIVE.code())) stop();
        }
    }

    public static void disconnectAndWait() throws IOException, InterruptedException {
        stop();
        try {
            long deadline = SystemClock.elapsedRealtime() + 5000;
            while (SystemClock.elapsedRealtime() < deadline) {
                String state = new JSONObject(nativePoll()).optString("State");
                if (state.isEmpty() || "error".equals(state) || "closed".equals(state)) return;
                Thread.sleep(100);
            }
        } catch (JSONException error) {
            throw new IOException("Direct state could not be read", error);
        }
        throw new IOException("Previous direct connection is still closing");
    }

    private static synchronized RouteStore routes(Context context) {
        if (saved == null) {
            saved = new RouteStore(new File(context.getNoBackupFilesDir(), "linkdesk-direct-route.json"));
        }
        return saved;
    }

    public static String savedCode(Context context, String uuid) {
        return routes(context).snapshot().get(uuid);
    }

    public static List<String> savedPeers(Context context) {
        return routes(context).snapshot().newestFirst();
    }

    public static String savedOwner(Context context, String invitation) {
        return routes(context).snapshot().ownerOf(invitation);
    }

    public static void remember(Context context, String uuid, String code) {
        synchronized (ACTIVE) {
            if (!isFixedInvitation(code) || !code.equals(codeFor(uuid))) return;
            routes(context).remember(uuid, code);
        }
    }

    public static void forget(Context context, String uuid) {
        if (uuid == null) return;
        synchronized (ACTIVE) {
            if (ACTIVE.codeFor(uuid) != null) stop();
            routes(context).forget(uuid);
        }
    }

    public static final class TalkException extends IOException {
        public final int state;
        private TalkException(int state) {
            super("Voice connection unavailable");
            this.state = state;
        }
    }

    // A voice-only call never gets a DirectPeer binding or a desktop address.
    // Reserve its generation before waiting, so cancellation cannot close a later call.
    public static long startTalkOnly(String code, NetworkCheck network) throws IOException, InterruptedException {
        return startTalkOnly(code, network, () -> {});
    }

    public static long startTalkOnly(String code, NetworkCheck network, Runnable onFallback)
            throws IOException, InterruptedException {
        if (!AVAILABLE || !isPersistentInvitation(code) || !isInvitation(code)) throw new TalkException(4);
        checkNetwork(network);
        // PcView releases its idle desktop tunnel asynchronously on pause.
        long closing = SystemClock.elapsedRealtime() + 5000;
        final int id;
        final long generation;
        while (true) {
            checkNetwork(network);
            synchronized (ACTIVE) {
                if (talkId != 0 || ACTIVE.code() != null) throw new TalkException(5);
                int handle = nativeTalkStart(code, fallbackPath(code));
                if (handle > 0) {
                    talkId = id = handle;
                    generation = ++talkGeneration;
                    break;
                }
            }
            if (SystemClock.elapsedRealtime() >= closing) throw new TalkException(5);
            Thread.sleep(60);
        }
        boolean ready = false;
        boolean fallback = false;
        try {
            long deadline = SystemClock.elapsedRealtime() + 65000;
            while (SystemClock.elapsedRealtime() < deadline) {
                checkNetwork(network);
                int state = pollVoiceState(id, code);
                if (state == 2) {
                    ready = true;
                    return generation;
                }
                if (state != 1 && state != 8) throw new TalkException(state);
                if (state == 8 && !fallback) {
                    fallback = true;
                    onFallback.run();
                }
                Thread.sleep(50);
            }
            throw new TalkException(4);
        } finally {
            if (!ready) stopTalkOnly(generation);
        }
    }

    public static int startTalkVoice(long generation) {
        synchronized (ACTIVE) {
            return generation == talkGeneration && talkId > 0 && nativeVoiceState(talkId) == 2 ? talkId : 0;
        }
    }

    /** Called on the VoiceSession worker only, after the desktop has authenticated. */
    public static int pollStreamVoiceState(int id) {
        return pollVoiceState(id, null);
    }

    // Only workers entering a call do key I/O. The UI checks the raw ready
    // state, and audio frames don't touch the pairing store or the signer.
    private static int pollVoiceState(int id, String voiceOnlyCode) {
        int state = nativeVoiceState(id);
        if (state != 1 && state != 8) return state;
        byte[] challenge = new byte[VoiceProof.CHALLENGE_BYTES];
        try {
            if (!nativeVoiceChallenge(id, challenge)) return state;
            Context context = application;
            byte[] proof = VoiceProof.answer(challenge, () -> {
                if (context == null || Thread.currentThread().isInterrupted()) return null;
                // A pasted voice-only code has not gone through desktop pairing.
                // Do not disclose the device identity to an unknown invitation.
                if (voiceOnlyCode != null && savedOwner(context, voiceOnlyCode) == null) return null;
                return PlatformBinding.getCryptoProvider(context).getExistingClientPrivateKey();
            });
            try {
                nativeVoiceProof(id, proof);
            } finally {
                Arrays.fill(proof, (byte) 0);
            }
        } catch (UnsatisfiedLinkError oldLibrary) {
            // Legacy direct builds still use the host's one-time approval.
        } finally {
            Arrays.fill(challenge, (byte) 0);
        }
        return state;
    }

    public static void stopTalkOnly(long generation) {
        synchronized (ACTIVE) {
            if (generation != talkGeneration || talkId == 0) return;
            nativeVoiceStop(talkId);
            talkId = 0;
        }
    }

    private static native int nativeStart(String code);
    private static native int nativeStartWithRelay(String code, String irohPath);
    private static native int nativeTalkStart(String code, String irohPath);
    private static native int nativeProbeFixedInvitation(String code);
    private static native String nativePoll();
    private static native void nativeStop();
    static int startFileFor(String uuid, String invitation, boolean upload, String path, String partialPath, boolean folder) {
        synchronized (ACTIVE) {
            return invitation.equals(codeFor(uuid)) ? nativeFileStart(upload, path, partialPath, folder) : 1;
        }
    }
    private static native int nativeFileStart(boolean upload, String path, String partialPath, boolean folder);
    static native String nativeFilePoll();
    static native void nativeFileCancel(boolean discardPartial);

    public static native long nativeClipboardStart(boolean upload, byte[] utf8);
    public static native int nativeClipboardPoll(long id, byte[] utf8);
    public static native void nativeClipboardCancel(long id);
    public static native int nativeVoiceStart(int mode);
    public static native int nativeVoiceState(int id);
    private static native boolean nativeVoiceChallenge(int id, byte[] challenge);
    private static native void nativeVoiceProof(int id, byte[] signature);
    public static native void nativeVoiceStop(int id);
    public static native boolean nativeVoiceWrite(int id, byte[] pcm);
    public static native boolean nativeVoiceRead(int id, byte[] pcm);
}
