package com.limelight.nvstream.http;

import java.io.IOException;
import java.security.cert.Certificate;

/**
 * The local bridge reuses fixed ports for successive computers. Never retry
 * a request against a different bridge generation, even for the same code.
 */
final class DirectHttpSession {
    private final long tunnel;

    DirectHttpSession(int port, long tunnel) throws IOException {
        if (port != NvHTTP.DEFAULT_HTTP_PORT || tunnel <= 0) {
            throw new IOException("Missing direct tunnel");
        }
        this.tunnel = tunnel;
    }

    void requireCurrent(long current) throws IOException {
        if (current != tunnel) throw new IOException("Direct tunnel changed");
    }

    // The desktop's leaf certificate is the identity retained at pairing.
    // A different CA-trusted certificate cannot replace that identity.
    boolean matches(Certificate pinned, Certificate[] chain) {
        return pinned != null && chain != null && chain.length != 0 && pinned.equals(chain[0]);
    }
}
