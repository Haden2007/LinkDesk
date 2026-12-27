//! Private Windows desktop transport. The stream number selects an allowlisted
//! loopback service. No caller-selected host, admin, shell or arbitrary port.
use anyhow::{Context, Result, bail, ensure};
use bytes::Bytes;
use iroh::endpoint::Connection;
use std::{
    net::{Ipv4Addr, SocketAddr},
    sync::{Arc, Mutex},
    time::Duration,
};
use tokio::{
    io::{self, AsyncWriteExt},
    net::{TcpListener, TcpStream, UdpSocket},
    task::JoinSet,
    time::timeout,
};

#[cfg(windows)]
mod host_ports;

#[cfg(not(target_env = "ohos"))]
const LOCAL: Ipv4Addr = Ipv4Addr::LOCALHOST;
#[cfg(target_env = "ohos")]
const LOCAL: Ipv4Addr = Ipv4Addr::new(127, 0, 0, 2);
#[cfg(target_env = "ohos")]
const BASES: &[u16] = &[47998];
#[cfg(not(target_env = "ohos"))]
const BASES: &[u16] = &[57998, 37998, 35998, 33998];
const TCP: [u16; 3] = [47989, 47984, 48010];
const UDP: [u16; 4] = [47998, 47999, 48000, 48002];
const FRAGMENT: usize = 1000;

// The wire carries channel numbers, never port numbers. Only an authenticated
// Windows host can select an alternate local service group. Snapshot it once
// so that all TCP connections and datagrams stay on the same service.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
struct Services {
    tcp: [u16; 3],
    udp: [u16; 4],
}
impl Services {
    const STANDARD: Self = Self { tcp: TCP, udp: UDP };

    fn for_session(host: bool) -> Result<Self> {
        #[cfg(windows)]
        if host {
            return host_ports::load().context("hostUnavailable");
        }
        #[cfg(not(windows))]
        let _ = host;
        Ok(Self::STANDARD)
    }

    async fn connect_tcp(self, id: u8) -> Result<TcpStream> {
        let port = self.tcp.get(id as usize).context("port")?;
        Ok(TcpStream::connect((LOCAL, *port)).await?)
    }
}

enum Side {
    Dial(Connection, u8, TcpStream),
    Accept(
        iroh::endpoint::SendStream,
        iroh::endpoint::RecvStream,
        Services,
    ),
}
async fn bridge(side: Side) -> Result<()> {
    let (mut tx, mut rx, mut tcp) = timeout(Duration::from_secs(8), async {
        let (tx, rx, tcp) = match side {
            Side::Dial(c, id, tcp) => {
                let (mut tx, mut rx) = c.open_bi().await?;
                tx.write_all(&[id]).await?;
                let mut ack = [0];
                rx.read_exact(&mut ack).await?;
                ensure!(ack == [1]);
                (tx, rx, tcp)
            }
            Side::Accept(mut tx, mut rx, services) => {
                let mut id = [0];
                rx.read_exact(&mut id).await?;
                let tcp = services.connect_tcp(id[0]).await?;
                tx.write_all(&[1]).await?;
                (tx, rx, tcp)
            }
        };
        tcp.set_nodelay(true)?;
        tx.set_priority(1)?;
        Ok::<_, anyhow::Error>((tx, rx, tcp))
    })
    .await??;
    let (mut rd, mut wr) = tcp.split();
    tokio::try_join!(
        async {
            io::copy(&mut rd, &mut tx).await?;
            tx.finish()?;
            Ok::<_, anyhow::Error>(())
        },
        async {
            io::copy(&mut rx, &mut wr).await?;
            wr.shutdown().await?;
            Ok::<_, anyhow::Error>(())
        }
    )?;
    Ok(())
}

struct Channel {
    socket: UdpSocket,
    peer: Mutex<Option<SocketAddr>>,
}
async fn sockets(host: bool, services: Services) -> Result<(u16, Vec<Arc<Channel>>)> {
    'group: for &base in BASES {
        let mut channels = Vec::new();
        for port in if host { services.udp } else { UDP } {
            let local = if host { 0 } else { base + (port - UDP[0]) };
            let Ok(socket) = UdpSocket::bind((LOCAL, local)).await else {
                continue 'group;
            };
            if host {
                socket.connect((LOCAL, port)).await?;
            }
            channels.push(Arc::new(Channel {
                socket,
                peer: Mutex::new(None),
            }));
        }
        return Ok((base, channels));
    }
    bail!("portsBusy")
}

async fn send(c: Connection, ch: Arc<Channel>, host: bool, id: u8) -> Result<()> {
    let mut buf = [0; 2048];
    let mut sequence = 0u16;
    loop {
        let (n, addr) = match ch.socket.recv_from(&mut buf).await {
            Ok(pair) => pair,
            Err(e) if e.raw_os_error() == Some(10054) => continue,
            Err(e) => return Err(e.into()),
        };
        if !addr.ip().is_loopback() || n > 2 * FRAGMENT || n == 0 {
            continue;
        }
        if !host {
            *ch.peer.lock().unwrap() = Some(addr);
        }
        sequence = sequence.wrapping_add(1);
        for (index, data) in buf[..n].chunks(FRAGMENT).enumerate() {
            let mut frame = Vec::with_capacity(4 + data.len());
            frame.extend([id, if n > FRAGMENT { 1 + index as u8 } else { 0 }]);
            frame.extend(sequence.to_be_bytes());
            frame.extend(data);
            c.send_datagram(Bytes::from(frame))?;
        }
    }
}

#[derive(Default)]
struct Pieces([Option<(u16, u8, Bytes)>; 32]);
impl Pieces {
    fn push(&mut self, data: Bytes) -> Option<Bytes> {
        if !(5..=4 + FRAGMENT).contains(&data.len()) {
            return None;
        }
        let kind = data[1];
        if kind == 0 {
            return Some(data.slice(4..));
        }
        if kind > 2 {
            return None;
        }
        let seq = u16::from_be_bytes([data[2], data[3]]);
        let slot = &mut self.0[seq as usize % 32];
        let piece = data.slice(4..);
        if let Some((prev, k, other)) = slot.take()
            && prev == seq
            && k != kind
        {
            let (a, b) = if kind == 1 {
                (piece, other)
            } else {
                (other, piece)
            };
            let mut combined = a.to_vec();
            combined.extend_from_slice(&b);
            return Some(combined.into());
        }
        *slot = Some((seq, kind, piece));
        None
    }
}

async fn receive(c: Connection, channels: Vec<Arc<Channel>>, host: bool) -> Result<()> {
    let mut fragments: [Pieces; 4] = Default::default();
    loop {
        let data = c.read_datagram().await?;
        let Some(&id) = data.first() else { continue };
        let Some(ch) = channels.get(id as usize) else {
            continue;
        };
        let Some(bytes) = fragments[id as usize].push(data) else {
            continue;
        };
        if host {
            ch.socket.send(&bytes).await?;
        } else {
            let peer = *ch.peer.lock().unwrap();
            if let Some(dst) = peer {
                ch.socket.send_to(&bytes, dst).await?;
            }
        }
    }
}

pub async fn serve(c: &Connection, host: bool) -> Result<()> {
    let services = Services::for_session(host)?;
    let (base, channels) = sockets(host, services).await?;
    let mut workers = JoinSet::new();
    for (id, ch) in channels.iter().enumerate() {
        workers.spawn(send(c.clone(), ch.clone(), host, id as u8));
    }
    workers.spawn(receive(c.clone(), channels, host));
    let keep = c.clone();
    workers.spawn(async move {
        loop {
            tokio::time::sleep(Duration::from_secs(3)).await;
            keep.send_datagram(Bytes::from_static(&[255]))?;
        }
    });
    if host {
        let conn = c.clone();
        workers.spawn(async move {
            let mut active = JoinSet::new();
            loop {
                while active.try_join_next().is_some() {}
                if active.len() >= 32 {
                    active.join_next().await;
                    continue;
                }
                let (tx, rx) = conn.accept_bi().await?;
                active.spawn(bridge(Side::Accept(tx, rx, services)));
            }
        });
    } else {
        for (id, port) in TCP.iter().enumerate() {
            let listener = TcpListener::bind((
                LOCAL,
                port + if cfg!(target_env = "ohos") { 0 } else { 10000 },
            ))
            .await
            .context("portsBusy")?;
            let conn = c.clone();
            workers.spawn(async move {
                let mut active = JoinSet::new();
                loop {
                    let (tcp, _) = listener.accept().await?;
                    while active.try_join_next().is_some() {}
                    if active.len() < 32 {
                        active.spawn(bridge(Side::Dial(conn.clone(), id as u8, tcp)));
                    }
                }
            });
        }
    }
    let family = super::direct_path(c).context("irohDirect")?;
    super::event("connected", &format!("{family} iroh media={base}"));
    if let Some(result) = workers.join_next().await {
        result??;
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn fragments_do_not_cross_sequences() {
        let mut f = Pieces::default();
        assert!(f.push(Bytes::from_static(&[1, 2, 0, 12, 6])).is_none());
        assert!(f.push(Bytes::from_static(&[1, 1, 0, 13, 9])).is_none());
        assert_eq!(
            &f.push(Bytes::from_static(&[1, 1, 0, 12, 5])).unwrap()[..],
            &[5, 6]
        );
        assert!(f.push(Bytes::from_static(&[0, 9, 1, 2, 3])).is_none());
    }
}
