"""Two Windows PCs. The controller runs this file. The authorized peer runs compare_host.ps1."""
import argparse
import hashlib
import os
import queue
import secrets
import socket
import statistics
import subprocess
import tempfile
import threading
import time
from pathlib import Path

import compare


def remote(rc, peer, kind, marker, events):
    script = Path(__file__).with_name('compare_host.ps1').read_text(encoding='utf-8')
    with tempfile.TemporaryDirectory() as d:
        path = Path(d) / 'host.ps1'
        path.write_text(script.replace('__MARKER__', marker).replace('__MODE__', kind), encoding='utf-8')
        with subprocess.Popen([rc, 'exec', peer, '--timeout', '100', '--file', path],
                              stdout=subprocess.PIPE, stderr=subprocess.DEVNULL) as proc:
            for line in proc.stdout:
                events.put(line.strip().decode('utf-8', errors='replace'))
            events.put('exit')


def train(sock, tag, events):
    # 300 bursts at 60 Hz, with one 944-byte datagram per sequence number.
    # These are not encoded frames. Report losses, not a putative display FPS.
    seen = {13: set(), 26: set()}
    arrivals = {13: [], 26: []}
    deadline = compare.clock()+19
    retry = 0
    sock.settimeout(.15)
    while compare.clock() < deadline:
        if not any(seen.values()) and compare.clock() >= retry:
            sock.send(tag + bytes([1]))
            retry = compare.clock()+.3
        try:
            data = sock.recv(2100)
        except TimeoutError:
            continue
        if len(data)!=944 or data[:32]!=tag or data[32] not in seen:
            continue
        batch = data[32]
        seq = int.from_bytes(data[33:35], 'little')
        if seq < 300*batch and seq not in seen[batch]:
            seen[batch].add(seq)
            arrivals[batch].append(compare.clock())
    durations = {}
    while not events.empty():
        line = events.get()
        if line.startswith('train '):
            _, batch, ms = line.split()
            durations[int(batch)] = int(ms)
    for batch, seqs in seen.items():
        times = arrivals[batch]
        if batch not in durations:
            raise RuntimeError(f'no sender report for batch {batch}, received {len(seqs)}')
        print('  train',batch,'sender ms',durations[batch],'received',len(seqs),'/',batch*300,
              'Mbps %.2f'%(len(seqs)*944*8/durations[batch]/1000),
              'max arrival gap ms', round(max((b-a)*1000 for a,b in zip(times,times[1:])) if len(times)>1 else 0),flush=True)


def run(rc, peer, kind, samples, load=False, packets=40, overrides=None):
    direct = Path(os.environ['ProgramFiles']) / 'LinkDesk' / 'direct'
    binary = direct / ('LinkDeskDirect.exe' if kind == 'ice' else 'LinkDeskIroh.exe')
    marker = secrets.token_hex(16)
    events = queue.Queue()
    worker = threading.Thread(target=remote, args=(rc, peer, kind, marker, events))
    worker.start()
    try:
        deadline = compare.clock() + 35
        while True:
            event = events.get(timeout=max(0, deadline-compare.clock()))
            if event.startswith('offer '):
                _, expected, setup_ms, code = event.split()
                break
            if event in ('error', 'exit', 'waitingNetwork'):
                raise RuntimeError('host ' + event)
        if not code.startswith('LD-F-' if kind == 'ice' else 'LD-I1-'):
            raise RuntimeError('wrong offer')
        start = compare.clock()
        with compare.helper(binary, 'client', overrides) as (proc, wait):
            compare.send(proc, code)
            path = wait('connected', start+40)
            dial_ms = 1000*(compare.clock()-start)
            def request():
                t = compare.clock()
                if hashlib.sha256(compare.probe(57989).encode()).hexdigest().upper() != expected:
                    raise RuntimeError('device mismatch')
                return 1000*(compare.clock()-t)
            request()
            first_ms = 1000*(compare.clock()-start)
            family = path.split()[0]
            print('connected', family if family in ('IPv4','IPv6') else 'direct',
                  'offer/dial/first ms', setup_ms, round(dial_ms), round(first_ms), flush=True)
            http = [request() for _ in range(samples)]
            base = next((int(s[6:]) for s in path.split() if s.startswith('media=')),57998)
            if base not in (57998,37998,35998,33998):
                raise RuntimeError('unknown port group')
            udp = []
            small = 0
            with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
                sock.setsockopt(socket.SOL_SOCKET, socket.SO_RCVBUF, 2*1024*1024)
                sock.connect(('127.0.0.1', base+4))
                for i in range(packets):
                    data = marker.encode() + bytes([i]) + bytes((944 if i%2==0 else 1480)-33)
                    t = compare.clock()
                    sock.send(data)
                    while compare.clock()-t < 0.5:
                        sock.settimeout(max(.001,.5-(compare.clock()-t)))
                        try:
                            if sock.recv(2100) == data:
                                udp.append(1000*(compare.clock()-t))
                                small += i%2 == 0
                                break
                        except TimeoutError:
                            break
                if load:
                    train(sock,marker.encode(),events)
                for _ in range(3):
                    sock.send(marker.encode()+bytes([255]))
                    time.sleep(.02)
            print('HTTP', summary(http), 'UDP',len(udp),'/',packets,summary(udp),
                  '944 B',small,'/',packets//2,'1480 B',len(udp)-small,'/',packets//2,flush=True)
            return first_ms,http,udp
    finally:
        worker.join(2)
        if worker.is_alive():
            subprocess.run([rc,'exec',peer,'--timeout','6',
                            f"New-Item -Path (Join-Path $env:TEMP 'ld-comparison-{marker}.stop') -ItemType File | Out-Null"],
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=12)
        worker.join(10)
        if worker.is_alive():
            raise SystemExit('remote cleanup pending')


def summary(values):
    if not values:
        return 'no replies'
    return 'median/p95 ms %.1f/%.1f' % (statistics.median(values),sorted(values)[(len(values)*95-1)//100])


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('peer')
    parser.add_argument('--rc', default=str(Path(os.environ['LOCALAPPDATA'])/'Programs/Remote Control/remote-control.exe'))
    parser.add_argument('--rounds', type=int,default=3)
    parser.add_argument('--samples', type=int,default=10)
    parser.add_argument('--load', action='store_true', help='Add 6 and 12 Mbps downstream synthetic traffic')
    parser.add_argument('--proxy-ab', type=int, metavar='PORT',
                        help='Compare ICE with a local HTTP proxy vs a signal domain exemption in the client only')
    args = parser.parse_args()
    if args.rounds < 1 or args.samples < 1 or (args.proxy_ab is not None and not 1 <= args.proxy_ab <= 65535):
        parser.error('invalid rounds, sample count or port')
    results = {'proxy':[], 'bypass':[]} if args.proxy_ab else {'iroh':[], 'ice':[]}
    packets = 16 if args.proxy_ab else 40
    for n in range(args.rounds):
        for label in (list(results) if n%2==0 else list(reversed(results))):
            print('round',n+1,label,flush=True)
            overrides = None
            kind = label
            if args.proxy_ab:
                kind = 'ice'
                overrides = {'HTTPS_PROXY':f'http://127.0.0.1:{args.proxy_ab}',
                             'NO_PROXY':'linkdesk-fixed-haden2007.pages.dev' if label=='bypass' else ''}
            try:
                results[label].append(run(args.rc,args.peer,kind,args.samples,args.load,packets,overrides))
            except Exception as exc:
                print('failed:', type(exc).__name__,str(exc) if isinstance(exc,RuntimeError) else '',flush=True)
            time.sleep(.5)
    for kind, rows in results.items():
        print(kind,len(rows),'/',args.rounds,'first',summary([r[0] for r in rows]),
              'HTTP',summary([v for r in rows for v in r[1]]),
              'UDP',sum(len(r[2]) for r in rows),'/',packets*len(rows),summary([v for r in rows for v in r[2]]))
    if any(len(rows)!=args.rounds or any(len(r[2])!=packets for r in rows) for rows in results.values()):
        raise SystemExit(1)
