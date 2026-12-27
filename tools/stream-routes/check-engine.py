"""Windows integration check. No desktop stream, input or audio is requested."""
import argparse
import json
from contextlib import ExitStack
from http.client import HTTPConnection
import pathlib
import shutil
import socket
import statistics
import subprocess
import sys
import tempfile
import time
import xml.etree.ElementTree as xml

import psutil

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parents[1] / "iroh"))
import compare


def tunnel_check(folder, base, use_iroh, rounds):
    # Copy only the binaries next to the temporary host; never set ProgramFiles
    # in either helper or import an installation's profile into this fixture.
    direct = folder / "direct"
    binary = direct / ("LinkDeskIroh.exe" if use_iroh else "LinkDeskDirect.exe")
    label = "iroh" if use_iroh else "native ICE"
    local_id = compare.probe(base)
    times, setup, echoes = [], [], []
    for number in range(rounds):
        with ExitStack() as stack:
            began = time.perf_counter()
            env = {"LINKDESK_SIGNAL_URL": ""}
            host, read_host = stack.enter_context(compare.helper(binary, "host", env))
            client, read_client = stack.enter_context(compare.helper(binary, "client", env))
            deadline = began + 45
            invitation = read_host("offer", deadline)
            compare.send(client, invitation)
            if not use_iroh:
                compare.send(host, read_client("answer", deadline))
            read_host("connected", deadline)
            path = read_client("connected", deadline)
            assert compare.probe(57989) == local_id
            setup.append(1000 * (time.perf_counter() - began))
            for i in range(10):
                before = time.perf_counter()
                assert compare.probe(57989) == local_id
                times.append(1000 * (time.perf_counter() - before))
            latency = compare.udp_probe(path, base)
            assert len(latency) >= 38
            echoes.extend(latency)
            print(f"{label} round {number+1}: service identity matched, UDP {len(latency)}/40", flush=True)
    print(f"{label}: startup median {statistics.median(setup):.1f} ms, "
          f"local request median {statistics.median(times):.2f} ms, "
          f"UDP echo median {statistics.median(echoes):.2f} ms, "
          f"p95 {sorted(echoes)[int(len(echoes)*.95)]:.2f} ms", flush=True)


def hold(stack, port, kind=socket.SOCK_STREAM):
    s = stack.enter_context(socket.socket(type=kind))
    s.setsockopt(socket.SOL_SOCKET, socket.SO_EXCLUSIVEADDRUSE, 1)
    try:
        s.bind(("127.0.0.1", port))
    except OSError as exc:
        if exc.winerror not in (10013, 10048):
            raise
        return "already blocked"
    return "held by fixture"


def exercise(package, blocked, direct=None, iroh=False, repeat=1, partial_state=False):
    with ExitStack() as stack:
        # Use an isolated copy, never import the installed config or its keys.
        root_dir = pathlib.Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="linkdesk-port-")))
        work = root_dir / "host"
        work.mkdir()
        if direct:
            (root_dir / "direct").mkdir()
            for filename in (["LinkDeskDirect.exe", "LinkDeskIroh.exe"] if iroh else ["LinkDeskDirect.exe"]):
                shutil.copyfile(direct / filename, root_dir / "direct" / filename)
        for name in ("sunshine.exe", "zlib1.dll"):
            shutil.copyfile(package / name, work / name)
        shutil.copytree(package / "assets", work / "assets")
        config = work / "config"
        config.mkdir()
        if partial_state:
            # No real identity, credential or private key enters the fixture.
            # The server ID read back over loopback proves the fixture was loaded.
            state_id = "10000000-0000-4000-8000-000000000099"
            state = config / "sunshine_state.json"
            original = json.dumps({"root": {"uniqueid": state_id, "named_devices": [
                {"name": "lost identifier", "cert": "invalid-test-only"},
                {"name": "missing certificate", "uuid": "missing", "enabled": False},
                {"cert": "test-only", "uuid": "", "enabled": True},
            ], "devices": [{"certs": []}]}})
            state.write_text(original, encoding="utf-8")
        (config / "sunshine.conf").write_text(
            "bind_address = 127.0.0.1\naddress_family = ipv4\nupnp = off\norigin_web_ui_allowed = pc\n"
            "keyboard = disabled\nmouse = disabled\ncontroller = disabled\nstream_audio = disabled\n"
            "dd_configuration_option = disabled\nencoder = quicksync\n", encoding="ascii")
        if blocked:
            print("48010:", hold(stack, 48010))
        if blocked > 1:
            print("42999 UDP:", hold(stack, 42999, socket.SOCK_DGRAM))
        marker = work / "linkdesk-stream.port"
        marker.write_bytes(b"stale")
        start = time.monotonic()
        child = subprocess.Popen([str(work / "sunshine.exe")], cwd=work, stdin=subprocess.DEVNULL,
                                 stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                                 creationflags=subprocess.CREATE_NO_WINDOW)
        try:
            process = psutil.Process(child.pid)
            while time.monotonic() - start < 85:
                if child.poll() is not None:
                    raise RuntimeError("isolated host exited with " + str(child.returncode))
                try:
                    raw = marker.read_bytes() if marker.exists() else b"47989"
                except (OSError, PermissionError):
                    time.sleep(0.1)
                    continue
                if raw not in (b"47989", b"42989", b"40989", b"31989", b"29989"):
                    time.sleep(0.2)
                    continue
                base = int(raw)
                if blocked:
                    assert base != 47989
                if blocked > 1:
                    assert base != 42989
                sockets = process.net_connections(kind="tcp")
                listeners = [s.laddr for s in sockets if s.status == psutil.CONN_LISTEN]
                assert all(ep.ip == "127.0.0.1" for ep in listeners), "unexpected external listener"
                if {base - 5, base, base + 1, base + 21} <= {ep.port for ep in listeners}:
                    break
                time.sleep(0.2)
            else:
                raise RuntimeError("isolated host not ready")
            http = HTTPConnection("127.0.0.1", base, timeout=3)
            http.request("GET", "/serverinfo?uniqueid=0&uuid=00000000-0000-4000-8000-000000000000")
            response = http.getresponse()
            assert response.status == 200
            root = xml.fromstring(response.read(65536))
            http.close()
            assert root.get("status_code") == "200" and root.findtext("HttpsPort") == "47984"
            assert root.findtext("ExternalPort") == "47989"
            if partial_state:
                assert root.findtext("uniqueid") == state_id, "isolated test state not loaded"
                assert json.loads(state.read_text(encoding="utf-8")) == json.loads(original)
                print("PASS incomplete client records. Host ID and original test records preserved.")
            assert not (work / "linkdesk-stream.port.new").exists()
            print(f"OK isolated host, held={blocked}, base={base}, four loopback listeners, "
                  f"standard wire ports, ready after {time.monotonic() - start:.2f}s", flush=True)
            if direct:
                tunnel_check(root_dir, base, False, repeat)
                if iroh:
                    tunnel_check(root_dir, base, True, repeat)
        except Exception:
            log = config / "sunshine.log"
            if log.is_file():
                for line in log.read_text(errors='replace').splitlines()[-40:]:
                    if "Fatal:" in line or "LinkDeskLoopbackV1" in line:
                        print(line[:200])
            raise
        finally:
            if child.poll() is None:
                child.terminate()
            child.wait(timeout=10)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("package", type=pathlib.Path)
    parser.add_argument("--rounds", default="1,2,0")
    parser.add_argument("--direct", type=pathlib.Path)
    parser.add_argument("--iroh", action="store_true")
    parser.add_argument("--partial-state", action="store_true")
    parser.add_argument("--repeat", type=int, default=1, choices=range(1,21))
    args = parser.parse_args()
    for value in args.rounds.split(","):
        exercise(args.package.resolve(), int(value), args.direct, args.iroh, args.repeat, args.partial_state)
