package com.limelight;

import java.util.Arrays;
import java.util.List;

public final class FixedPresenceTest {
    public static void main(String[] args) {
        List<String> peers = Arrays.asList("pc-a", "pc-b", "pc-c");
        FixedPresence presence = new FixedPresence();
        assert "pc-a".equals(presence.next(peers, null, 0));
        assert "pc-c".equals(presence.next(peers, "pc-c", 0));
        assert presence.report("pc-c", 1, 0);
        assert "pc-a".equals(presence.next(peers, "pc-c", 1));
        assert !presence.report("pc-a", 0, 1);
        assert "pc-b".equals(presence.next(peers, "pc-a", 2));
        assert presence.report("pc-b", 1, 2);
        assert presence.online("pc-c", 3) && presence.online("pc-b", 3) && !presence.online("pc-a", 3);
        assert presence.next(peers, null, 800) == null && presence.retrySoon();
        assert "pc-a".equals(presence.next(peers, null, 801));
        assert presence.report("pc-a", 1, 801) && !presence.retrySoon();
        assert presence.report("pc-b", 0, 1000);
        assert !presence.online("pc-b", 1000) && presence.online("pc-c", 1000);
        assert !presence.report("pc-c", -1, 19_999) && presence.online("pc-c", 19_999);
        assert presence.report("pc-c", -1, 20_000) && !presence.online("pc-c", 20_000);
        assert presence.online("pc-a", 20_000);
        presence.refresh();
        assert !presence.retrySoon() && "pc-a".equals(presence.next(peers, null, 20_000));
        presence.forget("pc-a");
        assert !presence.online("pc-a", 20_000);
        presence.report("pc-b", 1, 20_001);
        presence.reset();
        assert !presence.online("pc-b", 20_002);
        System.out.println("PASS per-PC discovery, fresh-offer priority, retry timing and independent expiry");
    }
}
