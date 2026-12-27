package com.limelight.nvstream.http;

import java.security.PrivateKey;
import java.security.cert.X509Certificate;

public interface LimelightCryptoProvider {
    X509Certificate getClientCertificate();
    PrivateKey getClientPrivateKey();
    /** Read the existing pairing identity without creating or replacing it. */
    default PrivateKey getExistingClientPrivateKey() { return null; }
    byte[] getPemEncodedClientCertificate();
    String encodeBase64String(byte[] data);
}
