package com.limelight;

import java.nio.charset.StandardCharsets;
import java.util.Base64;

import static com.limelight.InvitationRequest.Origin.PASTE;
import static com.limelight.InvitationRequest.Origin.SCAN;
import static com.limelight.InvitationRequest.Step.PAIR_NEW;
import static com.limelight.InvitationRequest.Step.REJECT;
import static com.limelight.InvitationRequest.Step.VERIFY_SAVED;

/** Synthetic gesture and identity tests. The host and transport are entirely in memory. */
public final class InvitationRequestTest implements InvitationRequest.Session {
    private static final String CODE = "LD-F-" + "A".repeat(24) + "." +
            Base64.getUrlEncoder().withoutPadding().encodeToString(
                    "https://example.invalid".getBytes(StandardCharsets.UTF_8)) + "." + "A".repeat(43);
    private long now = 10;
    private long generation = 23;
    private int network = 1;
    private boolean foreground = true;
    private String live = CODE;

    public boolean foreground() { return foreground; }
    public int network() { return network; }
    public long now() { return now; }
    public long tunnel(String code) { return code.equals(live) ? generation : 0; }

    private InvitationRequest<String> begin() {
        InvitationRequest<String> request = InvitationRequest.fromGesture(SCAN, CODE, this);
        assert request != null && request.current() && !request.live();
        request.attach(generation);
        return request;
    }

    private void test() {
        assert InvitationRequest.fromGesture(null, CODE, this) == null;
        for (String bad : new String[]{"", null, "192.0.2.1", "desktop.local", "LD-F-", "LD-I1-unavailable",
                "LD-F-" + "x".repeat(513), "https://example.invalid/", CODE + "!"}) {
            assert InvitationRequest.fromGesture(SCAN, bad, this) == null;
            assert InvitationRequest.fromGesture(PASTE, bad, this) == null;
        }
        foreground = false;
        assert InvitationRequest.fromGesture(PASTE, CODE, this) == null;
        foreground = true;
        for (InvitationRequest.Origin source : new InvitationRequest.Origin[]{SCAN, PASTE}) {
            InvitationRequest<String> fresh = InvitationRequest.fromGesture(source, "  " + CODE + "  ", this);
            assert fresh != null && fresh.invitation().equals(CODE);
            fresh.attach(generation);
            assert fresh.inspect("a", null, false, null, false) == PAIR_NEW;
            assert fresh.inspect("a", null, false, null, false) == REJECT;
            assert !fresh.ready("a", "pin");
            assert fresh.acceptProof("a", "pin", true);
            assert !fresh.acceptProof("a", "pin", true);
            assert fresh.ready("a", "pin");
            assert !fresh.ready("b", "pin") && !fresh.ready("a", "other");
            fresh.cancel();
            assert !fresh.ready("a", "pin");
        }
        assert begin().inspect("a", null, true, "a", false) == REJECT;
        assert begin().inspect("a", null, false, null, true) == REJECT;
        assert begin().inspect("a", null, false, "b", false) == REJECT;
        assert begin().inspect("a", "pin", true, "b", false) == REJECT;
        assert begin().inspect("", null, false, null, false) == REJECT;
        InvitationRequest<String> existing = begin();
        assert existing.inspect("a", "pin", true, "a", false) == VERIFY_SAVED;
        assert existing.acceptProof("a", "pin", true) && existing.ready("a", "pin");
        for (int i = 0; i < 7; i++) {
            InvitationRequest<String> invalid = begin();
            assert invalid.inspect("a", "original", true, "a", false) == VERIFY_SAVED;
            switch (i) {
                case 0 -> { assert !invalid.acceptProof("b", "original", true); }
                case 1 -> { assert !invalid.acceptProof("a", "changed", true); }
                case 2 -> { assert !invalid.acceptProof("a", "original", false); }
                case 3 -> invalid.cancel();
                case 4 -> network++;
                case 5 -> now += 90_000;
                case 6 -> generation++;
            }
            assert !invalid.acceptProof("a", "original", true) && !invalid.ready("a", "original");
        }
        InvitationRequest<String> paused = begin();
        assert paused.inspect("a", null, false, null, false) == PAIR_NEW;
        foreground = false;
        assert !paused.acceptProof("a", "pin", true);
        foreground = true;
        assert !paused.ready("a", "pin");
        InvitationRequest<String> disconnected = begin();
        live = null;
        assert disconnected.inspect("a", null, false, null, false) == REJECT;
        live = CODE;
        InvitationRequest<String> late = begin();
        assert late.inspect("a", null, false, null, false) == PAIR_NEW;
        assert late.acceptProof("a", "pin", true);
        generation++;
        late.attach(generation);
        assert !late.ready("a", "pin");
    }

    public static void main(String[] args) {
        new InvitationRequestTest().test();
        System.out.println("PASS explicit QR/paste only, first pair, pinned identity, stale network/tunnel, timeout and cancellation");
    }
}
