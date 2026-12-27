"""Compare desktop tunnels against the local LinkDesk service, without launching a stream.
Requires Python 3.10+. No tokens, IPs, device identifiers or credentials are printed.
"""
import argparse
import base64
import hashlib
import http.client
import json
import os
import queue
import socket
import statistics
import subprocess
import threading
import time
import xml.etree.ElementTree as ET
from contextlib import ExitStack, contextmanager
from pathlib import Path

clock = time.perf_counter


@contextmanager
def helper(binary, role, overrides=None):
    env = os.environ.copy()
    if overrides:
        env.update(overrides)
    if role == "host6-local":
        env["LINKDESK_SIGNAL_URL"] = "https://linkdesk-fixed-haden2007.pages.dev"
    child = subprocess.Popen([str(binary), role], env=env, stdin=subprocess.PIPE,
                             stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                             creationflags=subprocess.CREATE_NO_WINDOW)
    messages = queue.Queue()

    def reader():
        try:
            for line in child.stdout:
                messages.put(json.loads(line))
        finally:
            messages.put({"State": "eof"})

    threading.Thread(target=reader, daemon=True).start()

    def wait(state, deadline, forbid=()):
        while True:
            msg = messages.get(timeout=max(deadline-clock(), 0))
            if msg["State"] in forbid:
                raise RuntimeError("unexpected event " + msg["State"])
            if msg["State"] == state:
                return msg["Value"]
            if msg["State"] == "localOnly":
                print("  discovery: address hints only", flush=True)
            if msg["State"] in ("eof", "error", "waitingNetwork"):
                reason = msg.get("Value", "").split(":")[0]
                raise RuntimeError(msg["State"]+" "+(reason if reason.isalpha() else ""))

    try:
        yield child, wait
    finally:
        try:
            child.stdin.close()
            child.wait(timeout=5)
        except (subprocess.TimeoutExpired, BrokenPipeError):
            child.kill()
            child.wait()
        child.stdout.close()


def send(child, code):
    child.stdin.write(code.encode("ascii")+b"\n")
    child.stdin.flush()


def probe(port):
    web = http.client.HTTPConnection("127.0.0.1", port, timeout=4)
    try:
        web.request("GET", "/serverinfo?uniqueid=0", headers={"Connection": "close"})
        res = web.getresponse()
        xml = ET.fromstring(res.read(65536))
        if res.status != 200 or xml.get("status_code") != "200" or not xml.findtext("uniqueid"):
            raise RuntimeError("service unavailable")
        return xml.findtext("uniqueid")
    finally:
        web.close()


def host_service_base():
    selector = Path(os.environ["ProgramFiles"]) / "LinkDesk" / "host" / "linkdesk-stream.port"
    try:
        with selector.open("rb") as source:
            value = source.read(6)
    except FileNotFoundError:
        return 47989
    if value not in (b"47989", b"42989", b"40989", b"31989", b"29989"):
        raise RuntimeError("invalid host stream selector")
    return int(value)


def udp_probe(path, base=None):
    # Use only LinkDesk's unused fourth datagram channel, never the audio/video
    # ports. Bind an exclusive loopback socket and echo only this run's nonce.
    port = next((int(s[6:]) for s in path.split() if s.startswith("media=")), 57998)
    assert port in (57998, 37998, 35998, 33998)
    nonce = os.urandom(16)
    times = []
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as echo, socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as client:
        echo.setsockopt(socket.SOL_SOCKET, socket.SO_EXCLUSIVEADDRUSE, 1)
        group = host_service_base() if base is None else base
        if group not in (47989, 42989, 40989, 31989, 29989):
            raise ValueError("invalid test port group")
        echo.bind(("127.0.0.1", group + 13))
        echo.settimeout(.4)
        client.settimeout(.4)
        client.connect(("127.0.0.1",port+4))
        for i in range(40):
            packet = nonce + bytes([i]) + bytes((944 if i%2 == 0 else 1480) - 17)
            before = clock()
            client.send(packet)
            try:
                data, source = echo.recvfrom(2100)
                if data != packet or source[0]!="127.0.0.1":
                    raise RuntimeError("unexpected datagram")
                echo.sendto(data,source)
                if client.recv(2100) != packet:
                    raise RuntimeError("bad reply")
                times.append((clock()-before)*1000)
            except TimeoutError:
                continue
    return times


def run(binary, iroh, device, count):
    with ExitStack() as stack:
        start = clock()
        _, host = stack.enter_context(helper(binary, "host" if iroh else "host6-local"))
        code = host("offer", start + 30)
        ready = clock()
        if not code.startswith("LD-I1-" if iroh else "LD-F-"):
            raise RuntimeError("unexpected code type")
        child, client = stack.enter_context(helper(binary, "client"))
        send(child, code)
        path = client("connected", ready+40)
        host("connected", ready+40)
        if probe(57989) != device:
            raise RuntimeError("wrong PC")
        first = clock()
        times = []
        for _ in range(count):
            time.sleep(0.05)
            before = clock()
            if probe(57989) != device:
                raise RuntimeError("wrong PC")
            times.append((clock()-before)*1000)
        result = [1000*(ready-start),1000*(first-ready),1000*(first-start)]
        print(" ", path.split()[0], "code/dial/total ms", *[round(t,1) for t in result],
              "request median ms", round(statistics.median(times),2), flush=True)
        udp = udp_probe(path)
        print("  UDP echo",len(udp),"/ 40",flush=True)
        return result, times, udp


def verify_lifetime(binary, device):
    def reject(code):
        with helper(binary, "client") as (child, wait):
            send(child, code)
            try:
                wait("connected", clock() + 31)
            except RuntimeError as exc:
                if str(exc) in ("error invalidCode", "error irohDirect"):
                    return
                raise
            raise RuntimeError("unexpected admission")

    with helper(binary, "host") as (host, wait_host):
        code = wait_host("offer", clock() + 12)
        reject(code[:-2])
        raw = bytearray(base64.urlsafe_b64decode(code[6:] + "==="))
        raw[32] ^= 4
        raw[-4:] = hashlib.sha256(raw[:-4]).digest()[:4]
        reject("LD-I1-" + base64.urlsafe_b64encode(raw).decode().rstrip("="))
        with helper(binary, "client") as (client, wait_client):
            send(client, code)
            wait_client("connected", clock() + 32)
            wait_host("connected", clock() + 6)
            if probe(57989) != device:
                raise RuntimeError("wrong PC")
        host.wait(timeout=6)
        print("Malformed code and incorrect secret rejected, valid peer accepted, host exited on disconnect")


def main():
    parser = argparse.ArgumentParser()
    folder = Path(os.environ["ProgramFiles"])/"LinkDesk"/"direct"
    parser.add_argument("--iroh", type=Path, default=folder/"LinkDeskIroh.exe")
    parser.add_argument("--ice", type=Path, default=folder/"LinkDeskDirect.exe")
    parser.add_argument("--rounds", type=int, default=4)
    parser.add_argument("--samples", type=int, default=20)
    parser.add_argument("--check-lifetime", action="store_true")
    args = parser.parse_args()
    if args.rounds < 1 or args.samples < 1:
        parser.error("rounds and samples must be positive")
    # The Windows service can report Running before the engine binds HTTP.
    deadline = clock() + 45
    while True:
        try:
            device = probe(host_service_base())
            break
        except (OSError, http.client.HTTPException):
            if clock() >= deadline:
                raise SystemExit("Host service did not become ready. Check Allow remote control.")
            time.sleep(.5)
    if args.check_lifetime:
        verify_lifetime(args.iroh, device)
    results = {"iroh": [], "ice": []}
    for i in range(args.rounds):
        for name in (["iroh", "ice"] if i%2 == 0 else ["ice", "iroh"]):
            print(name, i+1, flush=True)
            try:
                results[name].append(run(getattr(args,name),name=="iroh",device,args.samples))
            except Exception as e:
                print("failed:", type(e).__name__, str(e) if isinstance(e,RuntimeError) else "", flush=True)
            time.sleep(.5)
    for name, rows in results.items():
        print(name, len(rows), "/",args.rounds)
        if rows:
            req = sorted(t for _,samples,_ in rows for t in samples)
            print("medians ms (code/dial/total):",*[round(statistics.median(col),1) for col in zip(*(row[0] for row in rows))])
            print("serverinfo p50/p95 ms:",round(statistics.median(req),2),round(req[(len(req)*95-1)//100],2))
            udp = sorted(t for _,_,samples in rows for t in samples)
            print("UDP replies",len(udp),"/",40*len(rows))
            if udp:
                print("UDP p50/p95 ms:",round(statistics.median(udp),2),round(udp[(len(udp)*95-1)//100],2))
    if any(len(rows) != args.rounds or any(len(r[2]) != 40 for r in rows) for rows in results.values()):
        raise SystemExit(1)


if __name__ == "__main__":
    main()
