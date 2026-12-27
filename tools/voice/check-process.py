"""Paired desktop helpers, ephemeral ICE offer, synthetic PCM only.
The token stays in process memory. No streaming client or audio endpoint is used.
"""
import argparse
import base64
from contextlib import ExitStack
from pathlib import Path
import statistics
import sys
import time
sys.path.insert(0,str(Path(__file__).resolve().parents[1]/'iroh'))
from compare import helper, clock, send

def check(args,mode):
    with ExitStack() as stack:
        host,read_host = stack.enter_context(helper(args.helper,'host',{'LINKDESK_SIGNAL_URL':''}))
        client,read_client = stack.enter_context(helper(args.helper,'client',{'LINKDESK_SIGNAL_URL':''}))
        deadline=clock()+22
        invitation=read_host('offer',deadline)
        if mode:
            send(host,'voice arm:'+str(mode))
            assert read_host('voiceArmed',deadline)==str(mode)
        send(client,invitation)
        send(host,read_client('answer',deadline))
        read_host('connected',deadline)
        read_client('connected',deadline)
        send(host,'voice arm:1')
        assert read_host('voiceArmed',deadline)=='0'
        send(client,'voice dial:'+str(mode or 1))
        assert read_client('voiceOffer',deadline)=='1:'+str(mode or 1)
        if not mode:
            assert read_client('voiceEnded',deadline,('voiceReady','voiceFrame'))=='1:3'
            print('No pre-grant: denied while connected',flush=True)
            return
        assert read_host('voiceOffer',deadline)=='1:'+str(mode)
        send(host,'voice accept:1')
        read_host('voiceReady',deadline)
        read_client('voiceReady',deadline)
        samples=[]
        start=clock()
        for i in range(args.frames):
            payload=base64.b64encode(bytes([i%239])*640).decode('ascii')
            before=clock()
            send(client,'voice data:1:'+payload)
            assert read_host('voiceFrame',clock()+2)=='1:'+payload
            if mode==1:
                send(host,'voice data:1:'+payload)
                assert read_client('voiceFrame',clock()+2)=='1:'+payload
            samples.append((clock()-before)*1000)
            time.sleep(max(0,start+0.02*(i+1)-clock()))
        if mode==2:  # next event must be Ended, never a reverse frame
            send(host,'voice data:1:'+payload)
        send(host,'voice stop:1')
        read_host('voiceEnded',clock()+2)
        read_client('voiceEnded',clock()+2,('voiceFrame',))
        send(client,'voice dial:'+str(mode))
        assert read_client('voiceEnded',clock()+3,('voiceReady','voiceFrame'))=='2:3'
        print(('Duplex round trip' if mode==1 else 'Microphone uplink')+
              f': {len(samples)} valid frames, p50={statistics.median(samples):.2f} ms, p95={sorted(samples)[int(.95*len(samples))]:.2f} ms; grant consumed',flush=True)

if __name__=='__main__':
    p=argparse.ArgumentParser()
    p.add_argument('helper',type=Path)
    p.add_argument('--frames',type=int,default=150)
    args=p.parse_args()
    if args.frames < 1:
        p.error('--frames must be at least 1')
    for mode in (0,1,2): check(args,mode)
