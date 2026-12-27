mod invite;
#[cfg(any(target_os = "windows", target_os = "android"))]
mod packets;
mod tunnel;

use anyhow::{Context, Result, ensure};
use hmac::{Hmac, Mac};
use iroh::{
    Endpoint, EndpointAddr, RelayMode, TransportAddr,
    endpoint::{Connection, presets},
};
use sha2::Sha256;
#[cfg(not(target_env = "ohos"))]
use std::io::{self, BufRead};
use std::time::Duration;
use tokio::{
    sync::mpsc,
    time::{sleep, timeout},
};

const ALPN: &[u8] = b"linkdesk/desktop/iroh/1";
const TTL: Duration = Duration::from_secs(600);

#[cfg(not(target_env = "ohos"))]
fn event(state: &str, value: &str) {
    println!("{}", serde_json::json!({"State":state,"Value":value}));
}

fn proof(c: &Connection, secret: &invite::Secret) -> Result<Hmac<Sha256>> {
    // Bind the proof to this TLS connection, including its two endpoints.
    let mut material = [0; 32];
    c.export_keying_material(&mut material, b"EXPORTER-LinkDesk-iroh-1", ALPN)
        .map_err(|_| anyhow::anyhow!("export"))?;
    let mut mac = Hmac::<Sha256>::new_from_slice(secret)?;
    mac.update(&material);
    Ok(mac)
}

fn direct_path(c: &Connection) -> Option<&'static str> {
    c.paths().iter().find_map(|p| match p.remote_addr() {
        TransportAddr::Ip(a) if p.is_selected() => Some(if a.is_ipv4() { "IPv4" } else { "IPv6" }),
        _ => None,
    })
}

async fn require_direct(ep: &Endpoint, c: &Connection) -> Result<()> {
    // Rendezvous can use the public relays. Drop them before exposing the
    // desktop, then require both peers to acknowledge over the IP path.
    timeout(Duration::from_secs(14), async {
        while direct_path(c).is_none() {
            ensure!(c.close_reason().is_none());
            sleep(Duration::from_millis(40)).await;
        }
        for url in invite::relays() {
            ep.remove_relay(&url).await;
        }
        ensure!(direct_path(c).is_some());
        Ok::<_, anyhow::Error>(())
    })
    .await??;
    Ok(())
}

async fn authenticate(
    ep: &Endpoint,
    c: &Connection,
    secret: &invite::Secret,
    host: bool,
) -> Result<()> {
    let (mut tx, mut rx) = if host {
        c.accept_bi().await?
    } else {
        c.open_bi().await?
    };
    let mac = proof(c, secret)?;
    if host {
        let mut tag = [0; 32];
        rx.read_exact(&mut tag).await?;
        mac.verify_slice(&tag)?;
    } else {
        tx.write_all(&mac.finalize().into_bytes()).await?;
    }
    require_direct(ep, c).await?;
    tx.write_all(&[1]).await?;
    tx.finish()?;
    let mut ack = [0];
    rx.read_exact(&mut ack).await?;
    ensure!(ack == [1] && direct_path(c).is_some());
    Ok(())
}

async fn listen(ep: &Endpoint) -> Result<Connection> {
    let mut secret = [0; 24];
    getrandom::fill(&mut secret).map_err(|_| anyhow::anyhow!("rng"))?;
    // A slow or unreachable public relay must not block LAN invitations.
    let _ = timeout(Duration::from_millis(1800), ep.online()).await;
    let addr = ep.addr();
    let code = invite::encode(&addr, secret).context("noRoute")?;
    event("offer", &code);
    if addr.relay_urls().next().is_none() {
        event("localOnly", "");
    }
    timeout(TTL, async {
        loop {
            let incoming = ep.accept().await.context("closed")?;
            let Ok(Ok(conn)) = timeout(Duration::from_secs(6), incoming.into_future()).await else {
                continue;
            };
            if matches!(
                timeout(
                    Duration::from_secs(18),
                    authenticate(ep, &conn, &secret, true)
                )
                .await,
                Ok(Ok(()))
            ) {
                return Ok::<_, anyhow::Error>(conn);
            }
            conn.close(1u32.into(), b"rejected");
        }
    })
    .await
    .context("expired")?
}

async fn dial(ep: &Endpoint, addr: EndpointAddr, secret: invite::Secret) -> Result<Connection> {
    timeout(Duration::from_secs(28), async {
        let c = ep.connect(addr, ALPN).await?;
        authenticate(ep, &c, &secret, false).await?;
        Ok::<_, anyhow::Error>(c)
    })
    .await
    .context("irohDirect")?
    .context("irohDirect")
}

async fn run(host: bool, code: Option<String>, mut rx: mpsc::Receiver<String>) -> Result<()> {
    let dest = code
        .map(|s| invite::decode(&s))
        .transpose()
        .context("invalidCode")?;
    let mut builder = Endpoint::builder(presets::Minimal).relay_mode(RelayMode::Default);
    if host {
        builder = builder.alpns(vec![ALPN.to_vec()]);
    }
    let ep = builder.bind().await.context("irohBind")?;
    let c = tokio::select! {
        _ = rx.recv() => return Ok(()),
        connection = async {
            match dest {
                Some((addr,secret)) => dial(&ep,addr,secret).await,
                None => listen(&ep).await,
            }
        } => connection?,
    };
    #[cfg(target_env = "ohos")]
    mobile::track(&c);
    let result = tokio::select! {
        _=rx.recv()=>Ok(()),
        r=tunnel::serve(&c,host)=>r,
        _=c.closed()=>Ok(()),
        _=async{
            while direct_path(&c).is_some(){sleep(Duration::from_millis(150)).await;}
        }=>Err(anyhow::anyhow!("irohDirect"))
    };
    c.close(0u32.into(), b"end");
    ep.close().await;
    result
}

#[cfg(not(target_env = "ohos"))]
async fn app() -> Result<()> {
    let host = match std::env::args().nth(1).as_deref() {
        Some("host") => true,
        Some("client") => false,
        _ => anyhow::bail!("invalidRole"),
    };
    // All sensitive input stays on the parent pipe. EOF closes even a pending invitation.
    let (tx, mut rx) = mpsc::channel(1);
    std::thread::spawn(move || {
        for line in io::stdin().lock().lines().map_while(Result::ok) {
            if line.len() > 512 || tx.blocking_send(line).is_err() {
                break;
            }
        }
    });
    let code = if host {
        None
    } else {
        Some(rx.recv().await.context("invalidCode")?)
    };
    run(host, code, rx).await
}

#[cfg(not(target_env = "ohos"))]
#[tokio::main(worker_threads = 3)]
async fn main() {
    #[cfg(any(target_os = "windows", target_os = "android"))]
    if let Some(role @ ("packet-host" | "packet-client")) = std::env::args().nth(1).as_deref() {
        if packets::app(role == "packet-host").await.is_err() {
            std::process::exit(1);
        }
        return;
    }
    if let Err(err) = app().await {
        let kind = err.to_string();
        let reason = match kind.as_str() {
            "expired" | "noRoute" | "invalidCode" | "portsBusy" | "irohBind" | "irohDirect"
            | "hostUnavailable" => &kind,
            _ => "irohClosed",
        };
        event("error", reason);
        std::process::exit(1);
    }
}
