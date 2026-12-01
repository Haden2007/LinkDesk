package com.limelight.utils;

import android.content.Context;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.Locale;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;

public final class LinkDeskRelay {
    private static final int[] PORTS = {47984, 47989, 48010, 47998, 47999, 48000, 48002};
    public static final String ADDRESS = "::1";
    private static Process active;

    private LinkDeskRelay() {}

    public static boolean isAvailable(Context context) {
        return executable(context).isFile();
    }

    public static synchronized void start(Context context, String code, JSONObject settings)
            throws IOException, JSONException, InterruptedException {
        String ticket = code.trim().toLowerCase(Locale.ROOT);
        if (!ticket.matches("ld-[a-f0-9]{48}")) {
            throw new IllegalArgumentException();
        }
        String server = settings.getString("server");
        int port = settings.getInt("port");
        String token = settings.getString("token");
        String certificate = settings.getString("trustedCaPem");
        if (port < 1 || port > 65535 || !server.matches("[a-zA-Z0-9][a-zA-Z0-9.-]{0,252}")
                || token.isEmpty() || !certificate.contains("-----BEGIN CERTIFICATE-----")) {
            throw new IllegalArgumentException();
        }

        stop();

        String secret = ticket.substring(3);
        String id = proxyId(secret);
        JSONArray visitors = new JSONArray();
        for (int i = 0; i < PORTS.length; i++) {
            int forward = PORTS[i];
            String name = "linkdesk-" + id + "-" + forward;
            visitors.put(new JSONObject().put("name", name).put("type", i < 3 ? "stcp" : "sudp")
                    .put("secretKey", secret).put("serverName", name).put("bindAddr", ADDRESS)
                    .put("bindPort", forward));
        }
        File credentials = new File(context.getNoBackupFilesDir(), "linkdesk-relay-ca.pem");
        File config = new File(context.getNoBackupFilesDir(), "linkdesk-relay-private.json");
        write(credentials, certificate);

        JSONObject tls = new JSONObject().put("enable", true)
                .put("trustedCaFile", credentials.getAbsolutePath()).put("serverName", server);
        JSONObject relay = new JSONObject().put("serverAddr", server).put("serverPort", port)
                .put("auth", new JSONObject().put("method", "token").put("token", token))
                .put("transport", new JSONObject().put("tls", tls))
                .put("log", new JSONObject().put("to", "console").put("disablePrintColor", true))
                .put("visitors", visitors);
        write(config, relay.toString());
        Process process = null;
        try {
            process = new ProcessBuilder(executable(context).getAbsolutePath(), "-c", config.getAbsolutePath())
                    .redirectErrorStream(true).start();
            Process launched = process;
            CountDownLatch listeners = new CountDownLatch(PORTS.length);
            new Thread(() -> {
                try (BufferedReader output = new BufferedReader(new InputStreamReader(
                        launched.getInputStream(), StandardCharsets.UTF_8))) {
                    for (String line; (line = output.readLine()) != null; ) {
                        if (line.contains("start visitor success")) listeners.countDown();
                    }
                } catch (IOException ignored) {
                    // The process owner receives a timeout when startup cannot be confirmed.
                }
            }, "LinkDesk relay output").start();
            if (!listeners.await(12, TimeUnit.SECONDS)) throw new IOException("Relay startup timed out");
            active = launched;
        } finally {
            if (active == null) {
                if (process != null) process.destroy();
                config.delete();
                credentials.delete();
            }
        }
    }

    public static synchronized void stop() {
        if (active != null) {
            active.destroy();
            active = null;
        }
    }

    private static File executable(Context context) {
        return new File(context.getApplicationInfo().nativeLibraryDir, "liblinkdesk_relay.so");
    }

    private static void write(File file, String value) throws IOException {
        try (FileOutputStream stream = new FileOutputStream(file)) {
            stream.write(value.getBytes(StandardCharsets.UTF_8));
        }
    }

    private static String proxyId(String secret) {
        byte[] key = new byte[24];
        for (int i = 0; i < key.length; i++) {
            key[i] = (byte) Integer.parseInt(secret.substring(i * 2, i * 2 + 2), 16);
        }
        try {
            byte[] digest = MessageDigest.getInstance("SHA-256").digest(key);
            StringBuilder id = new StringBuilder(24);
            for (int i = 0; i < 12; i++) {
                id.append(Character.forDigit((digest[i] >>> 4) & 15, 16));
                id.append(Character.forDigit(digest[i] & 15, 16));
            }
            return id.toString();
        } catch (NoSuchAlgorithmException impossible) {
            throw new IllegalStateException(impossible);
        }
    }
}
