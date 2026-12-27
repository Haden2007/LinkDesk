package com.limelight.utils;

import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.PrivateKey;
import java.security.Signature;

/** Only the fixed-format challenge from an authenticated voice handshake can be signed here. */
final class VoiceProof {
    static final int CHALLENGE_BYTES = 32;
    private static final byte[] PREFIX = "LinkDesk voice v1:".getBytes(StandardCharsets.US_ASCII);
    private static final byte[] NONE = new byte[0];

    interface Identity {
        PrivateKey existingKey();
    }

    static byte[] answer(byte[] challenge, Identity identity) {
        if (challenge == null || challenge.length != CHALLENGE_BYTES || identity == null) return NONE;
        try {
            PrivateKey key = identity.existingKey();
            if (key == null || !"RSA".equalsIgnoreCase(key.getAlgorithm())) return NONE;
            Signature signer = Signature.getInstance("SHA256withRSA");
            signer.initSign(key);
            signer.update(PREFIX);
            signer.update(challenge);
            return signer.sign();
        } catch (GeneralSecurityException | RuntimeException unavailable) {
            // A missing or unusable pairing identity requires one-time host consent.
            return NONE;
        }
    }
}
