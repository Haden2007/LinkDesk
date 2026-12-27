package com.limelight.utils;

import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;

/** Most recently used first, with independent invitations for each verified PC. */
final class DirectRoutes {
    private final LinkedHashMap<String, String> byPeer;

    DirectRoutes() {
        this.byPeer = new LinkedHashMap<>();
    }

    private DirectRoutes(DirectRoutes previous) {
        this.byPeer = new LinkedHashMap<>(previous.byPeer);
    }

    String get(String uuid) {
        return byPeer.get(uuid);
    }

    String ownerOf(String invitation) {
        for (String uuid : byPeer.keySet()) {
            if (byPeer.get(uuid).equals(invitation)) return uuid;
        }
        return null;
    }

    List<String> newestFirst() {
        List<String> ordered = new ArrayList<>(byPeer.keySet());
        Collections.reverse(ordered);
        return ordered;
    }

    DirectRoutes remember(String uuid, String invitation) {
        if (uuid == null || uuid.isEmpty() || invitation == null || invitation.length() <= 5 ||
                invitation.length() > 512) return this;
        // Never store a one-time invitation. An older reconnect invitation
        // must not replace a fixed one, including when migrating the file.
        String previous = byPeer.get(uuid);
        if (!invitation.startsWith("LD-F-") && (!invitation.startsWith("LD-R-") ||
                (previous != null && previous.startsWith("LD-F-")))) return this;
        String owner = ownerOf(invitation);
        if (owner != null && !uuid.equals(owner)) return this;
        if (invitation.equals(previous) && uuid.equals(newestFirst().get(0))) return this;
        DirectRoutes result = new DirectRoutes(this);
        result.byPeer.remove(uuid);
        result.byPeer.put(uuid, invitation);
        return result;
    }

    DirectRoutes forget(String uuid) {
        if (!byPeer.containsKey(uuid)) return this;
        DirectRoutes result = new DirectRoutes(this);
        result.byPeer.remove(uuid);
        return result;
    }
}
