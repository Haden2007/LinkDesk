package com.limelight;

import com.limelight.utils.DirectInvitation;

/**
 * Authority for one deliberate invitation in the foreground. Discovery,
 * saved-device retries and ordinary addresses never create this object.
 * The tunnel and the desktop certificate are verified independently.
 */
final class InvitationRequest<Certificate> {
    static final long TIMEOUT_MS = 90_000;
    enum Origin { SCAN, PASTE }
    enum Step { VERIFY_SAVED, PAIR_NEW, REJECT }

    interface Session {
        boolean foreground();
        int network();
        long now();
        long tunnel(String invitation);
    }

    private final String code;
    private final Session session;
    private final int revision;
    private final long expires;
    private volatile boolean cancelled;
    private String uuid;
    private Certificate previous;
    private Certificate verified;
    private boolean inspected;
    private boolean proofChecked;
    private volatile long tunnel;

    static <C> InvitationRequest<C> fromGesture(Origin origin, String supplied, Session session) {
        if (origin == null || !session.foreground()) return null;
        String checkedCode = DirectInvitation.parse(supplied);
        if (checkedCode == null) return null;
        return new InvitationRequest<>(checkedCode, session);
    }

    private InvitationRequest(String code, Session session) {
        this.code = code;
        this.session = session;
        this.revision = session.network();
        // Includes the 55 s native connection budget and the pairing handshake.
        this.expires = session.now() + TIMEOUT_MS;
    }

    boolean current() {
        return !cancelled && session.foreground() && revision == session.network() && session.now() < expires;
    }

    boolean live() {
        return current() && tunnel > 0 && tunnel == session.tunnel(code);
    }

    void attach(long generation) {
        if (tunnel == 0) tunnel = generation;
    }

    long tunnel() {
        return tunnel;
    }

    String invitation() {
        return code;
    }

    void cancel() {
        cancelled = true;
    }

    Step inspect(String peer, Certificate pinned, boolean knownRoute, String savedOwner, boolean reportsPaired) {
        if (inspected || !live()) return Step.REJECT;
        inspected = true;
        if (peer == null || peer.isEmpty() || (savedOwner != null && !savedOwner.equals(peer))) return Step.REJECT;
        // Missing local credentials on a known pairing are not permission to
        // silently replace it. A saved certificate must pass pinned HTTPS.
        if (pinned == null && (knownRoute || reportsPaired)) return Step.REJECT;
        uuid = peer;
        previous = pinned;
        return pinned == null ? Step.PAIR_NEW : Step.VERIFY_SAVED;
    }

    // Only call with the peer returned by the authenticated HTTPS request.
    boolean acceptProof(String peer, Certificate certificate, boolean paired) {
        if (proofChecked) return false;
        proofChecked = true;
        if (!live() || uuid == null || !uuid.equals(peer) || !paired ||
                certificate == null || (previous != null && !previous.equals(certificate))) return false;
        verified = certificate;
        return true;
    }

    boolean ready(String peer, Certificate certificate) {
        return verified != null && verified.equals(certificate) && uuid.equals(peer) && live();
    }
}
