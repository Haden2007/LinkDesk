package com.limelight.utils;

/**
 * The native tunnel always listens on the same loopback address. That address
 * cannot identify a PC. Bind its live generation to exactly one discovered
 * UUID, independently of the saved invitation used for future reconnects.
 * The direct bridge synchronizes changes with native start and stop.
 */
final class DirectPeer {
    private long generation;
    private String invitation;
    private String uuid;

    long begin() {
        invitation = null;
        uuid = null;
        return ++generation;
    }

    boolean current(long id) {
        return id > 0 && id == generation;
    }

    long generationFor(String code) {
        return invitation != null && invitation.equals(code) ? generation : 0;
    }

    boolean connected(long id, String code) {
        if (!current(id) || invitation != null || code == null) return false;
        invitation = code;
        return true;
    }

    boolean bind(String code, String peer) {
        if (invitation == null || !invitation.equals(code) || peer == null || peer.isEmpty() ||
                (uuid != null && !uuid.equals(peer))) return false;
        uuid = peer;
        return true;
    }

    String code() {
        return invitation;
    }

    String codeFor(String peer) {
        return uuid != null && uuid.equals(peer) ? invitation : null;
    }

    boolean canDiscover(String peer) {
        return uuid != null && uuid.equals(peer);
    }

    boolean ownsStream(long id, String peer) {
        return current(id) && canDiscover(peer);
    }
}
