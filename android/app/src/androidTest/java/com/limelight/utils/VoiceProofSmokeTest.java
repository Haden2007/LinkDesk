package com.limelight.utils;

import android.content.Context;
import android.content.ContextWrapper;

import com.limelight.binding.PlatformBinding;

import java.io.File;
import java.lang.reflect.Method;
import java.nio.charset.StandardCharsets;
import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.SecureRandom;
import java.security.Signature;
import java.util.Arrays;
import java.util.UUID;

/** Offline instrumentation only. No saved credentials, device pairing, audio, or network. */
public final class VoiceProofSmokeTest {
    public static void run(Context app) throws Exception {
        File absent = new File(app.getCacheDir(), "no-voice-identity-" + UUID.randomUUID());
        Context isolated = new ContextWrapper(app) {
            @Override public File getFilesDir() { return absent; }
        };
        check(PlatformBinding.getCryptoProvider(isolated).getExistingClientPrivateKey() == null &&
                !absent.exists(), "An unpaired call must not create a client identity");

        // Reach the actual JNI exports without making them public in production.
        Method take = LinkDeskDirect.class.getDeclaredMethod("nativeVoiceChallenge", int.class, byte[].class);
        Method submit = LinkDeskDirect.class.getDeclaredMethod("nativeVoiceProof", int.class, byte[].class);
        take.setAccessible(true);
        submit.setAccessible(true);
        byte[] challenge = new byte[32];
        new SecureRandom().nextBytes(challenge);
        byte[] original = challenge.clone();
        for (byte[] invalid : new byte[][]{new byte[31], challenge, new byte[33]}) {
            check(Boolean.FALSE.equals(take.invoke(null, 81, invalid)), "Stale call offered a challenge");
        }
        check(Arrays.equals(challenge, original), "Stale challenge buffer changed");
        check(VoiceProof.answer(challenge, () -> null).length == 0, "Missing identity produced a signature");

        // Verify the wire format with a disposable Android in-memory key pair.
        KeyPairGenerator generator = KeyPairGenerator.getInstance("RSA");
        generator.initialize(2048);
        KeyPair temporary = generator.generateKeyPair();
        byte[] proof = VoiceProof.answer(challenge, temporary::getPrivate);
        try {
            Signature verifier = Signature.getInstance("SHA256withRSA");
            verifier.initVerify(temporary.getPublic());
            byte[] prefix = "LinkDesk voice v1:".getBytes(StandardCharsets.US_ASCII);
            verifier.update(prefix);
            verifier.update(challenge);
            check(proof.length == 256 && verifier.verify(proof), "Android voice proof did not verify");
            challenge[0] ^= 1;
            verifier.update(prefix);
            verifier.update(challenge);
            check(!verifier.verify(proof), "A different challenge unexpectedly verified");
            submit.invoke(null, 81, proof);
            submit.invoke(null, 81, new byte[0]);
            check(LinkDeskDirect.pollStreamVoiceState(81) == 0 && !LinkDeskDirect.isConnected(),
                    "A stale proof must not start a session");
        } finally {
            Arrays.fill(proof, (byte) 0);
        }
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}
