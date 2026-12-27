package com.limelight.nvstream.http;

import java.io.IOException;
import java.security.PublicKey;
import java.security.cert.Certificate;

/** Synthetic identities only. Does not initialize any trust store or socket. */
public final class DirectHttpSessionTest {
    private static Certificate identity(int id) {
        return new Certificate("test") {
            @Override public byte[] getEncoded() { return new byte[] { (byte) id }; }
            @Override public void verify(PublicKey key) { throw new AssertionError(); }
            @Override public void verify(PublicKey key, String provider) { throw new AssertionError(); }
            @Override public String toString() { return "synthetic"; }
            @Override public PublicKey getPublicKey() { throw new AssertionError(); }
        };
    }

    private interface Operation { void run() throws IOException; }

    private static void mustFail(Operation operation) throws IOException {
        try {
            operation.run();
            throw new AssertionError("Unexpected authorization");
        } catch (IOException expected) { }
    }

    public static void main(String[] args) throws IOException {
        mustFail(() -> new DirectHttpSession(47989, 0));
        mustFail(() -> new DirectHttpSession(1234, 1));
        DirectHttpSession session = new DirectHttpSession(47989, 7);
        session.requireCurrent(7);
        mustFail(() -> session.requireCurrent(0));
        mustFail(() -> session.requireCurrent(8));
        Certificate pinned = identity(1);
        Certificate changed = identity(2);
        assert !session.matches(null, new Certificate[]{pinned});
        assert !session.matches(pinned, null);
        assert !session.matches(pinned, new Certificate[0]);
        assert !session.matches(pinned, new Certificate[]{changed, pinned});
        assert session.matches(pinned, new Certificate[]{identity(1), changed});
        System.out.println("PASS direct HTTP tunnel generation, fixed port and exact desktop leaf certificate");
    }
}
