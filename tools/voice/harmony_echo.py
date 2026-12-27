"""Host end of the synthetic HarmonyOS diagnostic adapter. No audio I/O.
Import from the disposable streaming test, using only that test's helper.
"""
import base64
import struct
import time


def arm(host, wait, mode, send):
    if mode not in (1, 2):
        raise ValueError("test direction must be 1 or 2")
    send(host, 'voice arm:'+str(mode))
    if wait('voiceArmed', time.perf_counter()+6) != str(mode):
        raise RuntimeError("host was not armed prior to test connection")


def exchange(host, wait, mode, send):
    if mode not in (1,2):
        raise ValueError("invalid test direction")
    offer=wait('voiceOffer',time.perf_counter()+16)
    if offer!='1:'+str(mode):
        raise RuntimeError('unexpected request or duplicate call')
    send(host,'voice accept:1')
    wait('voiceReady',time.perf_counter()+6)
    for i in range(151):
        frame=wait('voiceFrame',time.perf_counter()+4,('voiceEnded',))
        if not frame.startswith('1:'):
            raise RuntimeError('test frame from an unexpected call')
        record=base64.b64decode(frame[2:],validate=True)
        if i==150:
            if len(record)!=640 or record[:4]!=bytes([255,255,mode,150]) or any(record[12:]):
                raise RuntimeError('no acknowledgement from the synthetic fixture')
            p50,p95=struct.unpack('<II',record[4:12])
            if not (p50<=p95 and ((mode==2 and p95==0) or (mode==1 and p50>0))):
                raise RuntimeError('invalid time distribution')
            break
        expected=bytes((i&255,i>>8))+bytes((i*13+j*37)&255 for j in range(2,640))
        if record!=expected:
            raise RuntimeError(f'record {i} missing or corrupt')
        if mode==1 or i==10:
            # Mode 2 must discard this attempted reverse frame.
            send(host,'voice data:'+frame)
    send(host,'voice stop:1')
    wait('voiceEnded',time.perf_counter()+5,('voiceFrame',))
    return {'direction':mode, 'packets':150, 'p50_round_trip_ms':p50/1000 if mode==1 else None,
            'p95_round_trip_ms':p95/1000 if mode==1 else None, 'remote_verified':True}
