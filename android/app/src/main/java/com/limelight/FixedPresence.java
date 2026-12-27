package com.limelight;

import java.util.HashMap;
import java.util.List;
import java.util.Map;

/** Per-PC reachability hints from the fixed invitation service. Never used for authentication. */
final class FixedPresence {
    private static final long STALE_MS = 20_000;

    private static final class Entry {
        int misses;
        long nextCheck;
        long lastSeen = -1;
    }

    private final Map<String, Entry> entries = new HashMap<>();

    String next(List<String> devices, String selected, long now) {
        String candidate = null;
        long earliest = Long.MAX_VALUE;
        for (String uuid : devices) {
            Entry entry = entries.get(uuid);
            long due = entry == null ? 0 : entry.nextCheck;
            if (due <= now && (due < earliest || (due == earliest && uuid.equals(selected)))) {
                candidate = uuid;
                earliest = due;
            }
        }
        return candidate;
    }

    boolean report(String uuid, int result, long now) {
        Entry entry = entries.get(uuid);
        if (entry == null) {
            entry = new Entry();
            entries.put(uuid, entry);
        }
        boolean wasVisible = entry.lastSeen >= 0;
        if (result > 0) {
            entry.lastSeen = now;
            entry.misses = 0;
            entry.nextCheck = now + 9000;
        } else {
            entry.misses = Math.min(5, entry.misses + 1);
            entry.nextCheck = now + 800L * entry.misses;
            // A network error is inconclusive. A missing offer immediately
            // removes just this host's previous reachability hint.
            if (result == 0 || now - entry.lastSeen >= STALE_MS) entry.lastSeen = -1;
        }
        return wasVisible != (entry.lastSeen >= 0);
    }

    boolean online(String uuid, long now) {
        Entry entry = entries.get(uuid);
        return entry != null && entry.lastSeen >= 0 && now - entry.lastSeen < STALE_MS;
    }

    boolean retrySoon() {
        for (Entry entry : entries.values()) {
            if (entry.misses > 0 && entry.misses < 5) return true;
        }
        return false;
    }

    void refresh() {
        for (Entry entry : entries.values()) {
            entry.nextCheck = 0;
            entry.misses = 0;
        }
    }

    void forget(String uuid) {
        entries.remove(uuid);
    }

    void reset() {
        entries.clear();
    }
}
