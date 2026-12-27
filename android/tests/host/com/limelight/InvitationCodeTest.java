package com.limelight;

import java.nio.charset.StandardCharsets;
import java.util.Base64;

/** Synthetic scanner payloads, without a camera, real credential or DNS lookup. */
public final class InvitationCodeTest {
    private static final String ID = "A".repeat(24);
    private static final String KEY = "A".repeat(43);

    private static String code(char mode, String endpoint) {
        String encoded = Base64.getUrlEncoder().withoutPadding()
                .encodeToString(endpoint.getBytes(StandardCharsets.UTF_8));
        return "LD-" + mode + "-" + ID + "." + encoded;
    }

    public static void main(String[] args) {
        String valid = "https://example.invalid";
        for (char mode : new char[]{'F', 'R', 'D'}) {
            String shortForm = code(mode, valid);
            String fullForm = code(mode, mode == 'F' ? valid : "https://192.0.2.1:48108") + "." + KEY;
            assert fullForm.equals(InvitationScanner.invitation("  " + fullForm + "\n"));
            assert (InvitationScanner.invitation(shortForm) != null) == (mode == 'D');
            assert InvitationScanner.invitation(fullForm.substring(0, fullForm.length() - 1) + "B") == null;
            String ipv6 = code(mode, "https://[2001:db8::17]:48108") + "." + KEY;
            assert ipv6.equals(InvitationScanner.invitation(ipv6));
            if (mode != 'F') {
                assert InvitationScanner.invitation(shortForm + "." + KEY) == null;
                assert InvitationScanner.invitation(code(mode, "https://192.0.2.1") + "." + KEY) == null;
                assert InvitationScanner.invitation(code(mode, "https://pc.invalid:48108") + "." + KEY) == null;
            }
            assert InvitationScanner.invitation(fullForm + "A") == null;
            assert InvitationScanner.invitation(fullForm.substring(0, fullForm.length() - 1)) == null;
            assert InvitationScanner.invitation(fullForm + "\n" + fullForm) == null;
            for (String bad : new String[]{"http://example.invalid", "file:///tmp/app", "plain text",
                    "https://user@example.invalid", "https://example.invalid/path",
                    "https://example.invalid?x=1", "https://example.invalid#tab",
                    "https://192.0.2.1:0", "https://192.0.2.1:65536", "https://192.0.2.1:"}) {
                assert InvitationScanner.invitation(code(mode, bad) + "." + KEY) == null;
            }
        }
        assert InvitationScanner.invitation(code('X', valid) + "." + KEY) == null;
        for (String reserved : new String[]{"LD-", "ld-f-truncated", " LD-I1-example", "LD-extra",
                "LD-D-" + ID + "." + "A".repeat(512), "LD-" + "0".repeat(48)}) {
            assert InvitationScanner.looksLikeInvitation(reserved);
            assert InvitationScanner.invitation(reserved) == null;
        }
        for (String host : new String[]{"192.0.2.1", "[2001:db8::1]:47989", "desktop.local", "pc-name"}) {
            assert !InvitationScanner.looksLikeInvitation(host);
        }
        for (String raw : new String[]{null, "", valid, "192.0.2.1", "LD-D-" + ID,
                "LD-F-" + ID + ".A." + KEY, "LD-F-" + ID + "." + "A".repeat(512) + "." + KEY}) {
            assert InvitationScanner.invitation(raw) == null;
        }
        System.out.println("PASS synthetic F/R/D invitations, malformed QR rejection and reserved-code routing");
    }
}
