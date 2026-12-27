package com.limelight.utils;

import java.util.Arrays;

/** Uses opaque synthetic route names, no real endpoints, credentials or networking. */
public final class DirectRoutesTest {
    public static void main(String[] args) {
        DirectRoutes empty = new DirectRoutes();
        DirectRoutes one = empty.remember("pc-a", "LD-F-first");
        DirectRoutes both = one.remember("pc-b", "LD-F-second");
        assert both.remember("pc-b", "LD-F-first") == both;
        assert both.remember("pc-c", "LD-F-second") == both;
        assert empty.newestFirst().isEmpty();
        assert one.newestFirst().size() == 1;
        assert both.newestFirst().equals(Arrays.asList("pc-b", "pc-a"));
        assert both.get("pc-a").equals("LD-F-first");
        assert both.get("pc-b").equals("LD-F-second");
        assert both.ownerOf("LD-F-first").equals("pc-a") && both.ownerOf("LD-F-unknown") == null;
        for (String ignored : new String[]{"LD-R-reconnect", "LD-D-once", "LD-I1-once", "LD-F-",
                "LD-F-" + "x".repeat(512), "192.0.2.1", "", null}) {
            assert both.remember("pc-a", ignored) == both;
        }
        assert both.remember("", "LD-F-invalid") == both;
        assert both.remember(null, "LD-F-invalid") == both;
        assert both.remember("pc-c", "LD-D-never") == both;
        assert both.remember("pc-c", "LD-I1-never") == both;
        DirectRoutes swapped = both.remember("pc-a", "LD-F-rotated");
        assert swapped.newestFirst().equals(Arrays.asList("pc-a", "pc-b"));
        assert swapped.get("pc-a").equals("LD-F-rotated");
        assert swapped.get("pc-b").equals("LD-F-second");
        assert swapped.remember("pc-a", "LD-F-rotated") == swapped;
        assert swapped.forget("pc-c") == swapped;
        DirectRoutes retained = swapped.forget("pc-a");
        assert retained.get("pc-a") == null && retained.get("pc-b").equals("LD-F-second");
        assert retained.forget("pc-b").newestFirst().isEmpty();
        DirectRoutes legacy = empty.remember("pc-a", "LD-R-legacy");
        assert legacy.get("pc-a").equals("LD-R-legacy");
        assert legacy.remember("pc-a", "LD-F-upgrade").get("pc-a").equals("LD-F-upgrade");

        DirectPeer peer = new DirectPeer();
        assert peer.code() == null && !peer.canDiscover("pc-a");
        for (int i = 0; i < 500; i++) {
            long first = peer.begin();
            assert peer.codeFor("pc-b") == null && peer.connected(first, "LD-F-first");
            assert !peer.canDiscover("pc-a") && peer.generationFor("LD-F-first") == first;
            assert peer.generationFor("LD-F-second") == 0;
            assert !peer.bind("LD-F-second", "pc-b");
            assert !peer.bind("LD-F-first", null);
            assert peer.bind("LD-F-first", "pc-a") && peer.bind("LD-F-first", "pc-a");
            assert !peer.bind("LD-F-first", "pc-b");
            assert !peer.canDiscover("pc-b") && peer.codeFor("pc-b") == null;
            assert peer.canDiscover("pc-a") && peer.codeFor("pc-a").equals("LD-F-first");
            assert peer.ownsStream(first, "pc-a") && !peer.ownsStream(first, "pc-b");
            long second = peer.begin();
            assert !peer.current(first) && !peer.connected(first, "LD-F-first");
            assert peer.codeFor("pc-a") == null && peer.code() == null;
            assert peer.connected(second, "LD-D-once") && peer.bind("LD-D-once", "pc-b");
            assert !peer.connected(first, "LD-F-first") && !peer.bind("LD-F-first", "pc-a");
            assert !peer.canDiscover("pc-a") && peer.codeFor("pc-a") == null;
            assert peer.codeFor("pc-b").equals("LD-D-once");
            long reopened = peer.begin();
            assert peer.connected(reopened, "LD-F-first") && peer.bind("LD-F-first", "pc-a");
            assert peer.ownsStream(reopened, "pc-a") && !peer.ownsStream(first, "pc-a");
        }
        System.out.println("PASS independent direct routes, temporary invitations, selective removal and 500 peer switches");
    }
}
