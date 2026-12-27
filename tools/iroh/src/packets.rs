use anyhow::{Context, Result, ensure};
use iroh::{
    Endpoint, EndpointAddr, EndpointId, RelayMode, SecretKey,
    endpoint::{Connection, presets},
};
use std::io::{Read, Write};
use tokio::{
    sync::mpsc,
    time::{Duration, timeout},
};

// A separate ALPN. This helper has no desktop, clipboard, or port-forwarding
// capability. The bytes on this pipe are already encrypted LinkDesk QUIC packets.
const ALPN: &[u8] = b"linkdesk/packet/1";

async fn open(
    ep: &Endpoint,
    host: bool,
    peer: EndpointId,
    addr: EndpointAddr,
) -> Result<Connection> {
    if !host {
        return Ok(ep.connect(addr, ALPN).await?);
    }
    loop {
        let incoming = ep.accept().await.context("closed")?;
        if let Ok(Ok(conn)) = timeout(Duration::from_secs(3), incoming.into_future()).await {
            if conn.remote_id() == peer {
                return Ok(conn);
            }
            conn.close(1u32.into(), b"rejected");
        }
    }
}

async fn run(
    host: bool,
    relay_only: bool,
    seed: [u8; 32],
    peer: EndpointId,
    mut pipe: mpsc::Receiver<Vec<u8>>,
    mut closed: tokio::sync::oneshot::Receiver<()>,
) -> Result<()> {
    // Both ends try the same compiled-in URLs, with no user-provided redirect.
    let mut urls = super::invite::relays();
    urls.sort_by_key(|url| match url.as_str().split('.').next() {
        Some("https://aps1-1") => 0,
        Some("https://usw1-1") => 1,
        Some("https://euc1-1") => 2,
        _ => 3,
    });
    for url in urls.into_iter().take(3) {
        let mut builder = Endpoint::builder(presets::Minimal)
            .secret_key(SecretKey::from_bytes(&seed))
            .relay_mode(RelayMode::custom([url.clone()]));
        if relay_only {
            builder = builder.clear_ip_transports();
        }
        if host {
            builder = builder.alpns(vec![ALPN.to_vec()]);
        }
        let ep = builder.bind().await?;
        let addr = EndpointAddr::new(peer).with_relay_url(url);
        let attempt = async {
            if !host {
                tokio::time::sleep(Duration::from_millis(350)).await;
            }
            let c = open(&ep, host, peer, addr).await?;
            ensure!(c.remote_id() == peer);
            let (mut tx, mut rx) = if host {
                c.accept_bi().await?
            } else {
                c.open_bi().await?
            };
            let mut ack = [0];
            if !host {
                tx.write_all(&[1]).await?;
            }
            rx.read_exact(&mut ack).await?;
            ensure!(ack == [1]);
            if host {
                tx.write_all(&[1]).await?;
            }
            Ok::<_, anyhow::Error>((c, tx, rx))
        };
        let attempt = tokio::select! {
            r = timeout(Duration::from_secs(7),attempt) => r,
            _ = &mut closed => return Ok(())
        };
        let Ok(Ok((c, mut tx, mut rx))) = attempt else {
            drop(ep);
            continue;
        };
        // One byte describes the initial path. iroh can upgrade to direct later.
        let mut out = std::io::stdout();
        out.write_all(&[if super::direct_path(&c).is_some() {
            1
        } else {
            2
        }])?;
        out.flush()?;
        let send = async {
            while let Some(packet) = pipe.recv().await {
                tx.write_all(&packet).await?;
            }
            Ok::<_, anyhow::Error>(())
        };
        let recv = async {
            let mut frame = [0u8; 2050];
            loop {
                rx.read_exact(&mut frame[..2]).await?;
                let n = u16::from_be_bytes([frame[0], frame[1]]) as usize;
                ensure!((1..=2048).contains(&n));
                rx.read_exact(&mut frame[2..n + 2]).await?;
                out.write_all(&frame[..n + 2])?;
                out.flush()?;
            }
            #[allow(unreachable_code)]
            Ok::<_, anyhow::Error>(())
        };
        let result = tokio::select! {
            r=send=>r, r=recv=>r, _=c.closed()=>Ok(()), _=&mut closed=>Ok(())
        };
        // Let the peer immediately rotate its fixed invitation, even if the
        // parent has exited before flushing the inner QUIC close packet.
        c.close(0u32.into(), b"end");
        let _ = timeout(Duration::from_secs(1), ep.close()).await;
        return result;
    }
    anyhow::bail!("noRoute")
}

pub async fn app(host: bool) -> Result<()> {
    let mut params = [0u8; 65];
    std::io::stdin().read_exact(&mut params)?;
    let seed = params[1..33].try_into()?;
    let peer = EndpointId::from_bytes(params[33..].try_into()?)?;
    let (tx, rx) = mpsc::channel(32);
    let (end, closed) = tokio::sync::oneshot::channel::<()>();
    std::thread::spawn(move || {
        let _end = end;
        let mut input = std::io::stdin().lock();
        let mut header = [0u8; 2];
        while input.read_exact(&mut header).is_ok() {
            let n = u16::from_be_bytes(header) as usize;
            if !(1..=2048).contains(&n) {
                break;
            }
            let mut frame = vec![0; n + 2];
            frame[..2].copy_from_slice(&header);
            if input.read_exact(&mut frame[2..]).is_err() || tx.blocking_send(frame).is_err() {
                break;
            }
        }
    });
    run(host, params[0] == 1, seed, peer, rx, closed).await
}
