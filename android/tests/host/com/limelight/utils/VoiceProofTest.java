package com.limelight.utils;

import java.nio.charset.StandardCharsets;
import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.SecureRandom;
import java.security.Signature;

/** A disposable in-memory client identity. No app data, network, audio or stored keys. */
public final class VoiceProofTest {
    public static void main(String[] args) throws Exception {
        byte[] challenge = new byte[32];
        new SecureRandom().nextBytes(challenge);
        VoiceProof.Identity unexpected = () -> { throw new AssertionError("Unexpected key access"); };
        assert VoiceProof.answer(null, unexpected).length == 0;
        assert VoiceProof.answer(new byte[31], unexpected).length == 0;
        assert VoiceProof.answer(new byte[33], unexpected).length == 0;
        assert VoiceProof.answer(challenge, () -> null).length == 0;
        assert VoiceProof.answer(challenge, () -> { throw new SecurityException(); }).length == 0;

        KeyPairGenerator generator = KeyPairGenerator.getInstance("RSA");
        generator.initialize(2048);
        KeyPair client = generator.generateKeyPair();
        byte[] proof = VoiceProof.answer(challenge, client::getPrivate);
        assert proof.length == 256;
        Signature verifier = Signature.getInstance("SHA256withRSA");
        verifier.initVerify(client.getPublic());
        byte[] domain = "LinkDesk voice v1:".getBytes(StandardCharsets.US_ASCII);
        verifier.update(domain);
        verifier.update(challenge);
        assert verifier.verify(proof);
        verifier.update(challenge);
        assert !verifier.verify(proof);
        challenge[0] ^= 1;
        verifier.update(domain);
        verifier.update(challenge);
        assert !verifier.verify(proof);
        System.out.println("PASS voice challenge framing, pairing proof, missing identity, and changed challenge");
    }
}
