"""Windows only, opt-in. Local HTTPS mailbox, temporary credentials and two test
processes. The installed host is queried for serverinfo via public iroh relays.
No live stream, screen capture, audio hardware or system firewall changes.
"""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--go", default="go")
    parser.add_argument("--iroh", required=True, type=Path)
    parser.add_argument("--voice-only", action="store_true", help="Check a permitted and a denied call with synthetic audio")
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1] / "p2p"
    source = root / "main.go"
    code = source.read_text(encoding="utf8")
    # Inject only at build time. Both peers advertise local sockets which
    # ignore ICE and suppress scoped paths. iroh must use relay transport.
    for before, after in [
        ("if signaling != nil && signaling.fixed && (host || len(remote.LinkLocal) != 0) {", "if false {"),
        ("local.Pin = pin", """
        sink, e := net.ListenUDP("udp4", &net.UDPAddr{})
        if e != nil { return e }
        defer sink.Close()
        var blocked string
        for _, item := range append(local.Candidates,local.AlternateCandidates...) {
            c, _ := ice.UnmarshalCandidate(item)
            if c.NetworkType() == ice.NetworkTypeUDP4 && c.Type() == ice.CandidateTypeHost {
                blocked = fmt.Sprintf("1 1 udp 2130706431 %s %d typ host",c.Address(),sink.LocalAddr().(*net.UDPAddr).Port)
                break
            }
        }
        if blocked == "" { return errors.New("missing local IPv4") }
        local.Candidates = []string{blocked}
        local.AlternateCandidates = nil
        local.Pin = pin"""),
        ("settings.Clone(), false)", "settings.Clone(), true)"),
    ]:
        if code.count(before) != 1:
            raise RuntimeError("Review test overlay for the new version of main.go")
        code = code.replace(before, after)
    with tempfile.TemporaryDirectory(prefix="LinkDesk-Fallback-") as tmp:
        d = Path(tmp)
        (d / "direct").mkdir()
        (d / "host").mkdir()
        marker = Path(os.environ["ProgramFiles"]) / "LinkDesk/host/linkdesk-stream.port"
        if marker.exists():
            shutil.copyfile(marker, d / "host" / marker.name)
        shutil.copyfile(args.iroh, d / "direct/LinkDeskIroh.exe")
        helper = d / "direct/LinkDeskDirect.exe"
        patched = d / "blocked.go"
        patched.write_text(code, encoding="utf8")
        overlay = d / "overlay.json"
        overlay.write_text(json.dumps({"Replace": {str(source): str(patched)}}), encoding="utf8")
        subprocess.run([args.go, "build", "-overlay", overlay, "-o", helper, "."], cwd=root, check=True)
        env = dict(os.environ, LINKDESK_TEST_INSTALLED_HELPER=str(helper), LINKDESK_EXPECT_RELAY_TEST="1")
        subprocess.run([args.go, "test", "-run", "^TestTalkOnlyProcess$" if args.voice_only else "^TestInstalledFixedReconnect$", "-timeout", "130s",
                        "-count=1", "-v"], cwd=root, env=env, check=True)


if __name__ == "__main__":
    main()
