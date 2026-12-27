use super::super::{BASES, LOCAL, TCP, UDP, sockets};
use super::*;
use std::{
    fs::{self, OpenOptions},
    net::Ipv4Addr,
    os::windows::fs::OpenOptionsExt,
    path::PathBuf,
    sync::atomic::{AtomicUsize, Ordering},
    time::Duration,
};
use tokio::{
    io::{AsyncReadExt, AsyncWriteExt},
    net::{TcpListener, UdpSocket},
    time::timeout,
};

// Each test gets its own fake installation next to the test binary. Never
// read the installed service, its port selector or any real session state.
struct Fixture(PathBuf);
impl Fixture {
    fn new() -> Result<Self> {
        static NEXT: AtomicUsize = AtomicUsize::new(0);
        let dir = env::current_exe()?.with_file_name(format!(
            "port-test-{}-{}",
            std::process::id(),
            NEXT.fetch_add(1, Ordering::Relaxed)
        ));
        fs::create_dir(&dir)?;
        fs::create_dir(dir.join("host"))?;
        Ok(Self(dir))
    }

    fn path(&self) -> PathBuf {
        self.0.join("host/linkdesk-stream.port")
    }

    fn snapshot(&self) -> Result<Services> {
        from_executable(&self.0.join("direct/LinkDeskIroh.exe"))
    }
}
impl Drop for Fixture {
    fn drop(&mut self) {
        let _ = fs::remove_file(self.path());
        let _ = fs::remove_dir(self.0.join("host"));
        let _ = fs::remove_dir(&self.0);
    }
}

#[test]
fn five_exact_selectors_only() -> Result<()> {
    let allowed = [47989, 42989, 40989, 31989, 29989];
    for n in 0..100_000 {
        assert_eq!(
            decode(format!("{n:05}").as_bytes()).is_ok(),
            allowed.contains(&n)
        );
    }
    let fixture = Fixture::new()?;
    assert_eq!(fixture.snapshot()?, Services::STANDARD);
    for base in allowed {
        fs::write(fixture.path(), base.to_string())?;
        let services = fixture.snapshot()?;
        let base = base as u16;
        assert_eq!(services.tcp, [base, base - 5, base + 21]);
        assert_eq!(services.udp, [base + 9, base + 10, base + 11, base + 13]);
        assert_eq!(Services::for_session(false)?, Services::STANDARD);
    }
    assert_eq!(LOCAL, Ipv4Addr::LOCALHOST);
    assert_eq!(TCP, [47989, 47984, 48010]);
    assert_eq!(UDP, [47998, 47999, 48000, 48002]);
    assert_eq!(BASES, [57998, 37998, 35998, 33998]);
    Ok(())
}

#[test]
fn malformed_and_unreadable_fail_closed() -> Result<()> {
    let fixture = Fixture::new()?;
    for bytes in [
        &b""[..],
        b"0",
        b"4798",
        b"47990",
        b"47989\n",
        b"40989\r\n",
        b" 42989",
        b"29989 ",
        b"31989\0",
        b"+2989",
        b"\xef\xbb\xbf47989",
        b"47989:80",
        b"47989\xff",
        "４７９８９".as_bytes(),
    ] {
        fs::write(fixture.path(), bytes)?;
        assert!(fixture.snapshot().is_err());
    }
    let mut oversized = vec![0u8; 65536];
    oversized[..5].copy_from_slice(b"47989");
    fs::write(fixture.path(), oversized)?;
    assert!(fixture.snapshot().is_err());
    fs::write(fixture.path(), b"42989")?;
    let lock = OpenOptions::new()
        .read(true)
        .share_mode(0)
        .open(fixture.path())?;
    assert!(fixture.snapshot().is_err());
    drop(lock);
    assert_eq!(fixture.snapshot()?.tcp[0], 42989);
    Ok(())
}

async fn reserve(base: u16) -> Result<(Vec<TcpListener>, Vec<UdpSocket>)> {
    let mut tcp = Vec::new();
    let mut udp = Vec::new();
    for port in [base, base - 5, base + 21] {
        tcp.push(TcpListener::bind((LOCAL, port)).await?);
    }
    for port in [base + 9, base + 10, base + 11, base + 13] {
        udp.push(UdpSocket::bind((LOCAL, port)).await?);
    }
    Ok((tcp, udp))
}

#[tokio::test]
async fn one_session_keeps_all_seven_loopback_targets() -> Result<()> {
    // Never send to a pre-existing listener. Own all seven spare ports before
    // doing any I/O, and skip busy groups without probing them.
    for base in [29989, 31989, 40989, 42989] {
        let Ok((tcp, udp)) = reserve(base).await else {
            continue;
        };
        let fixture = Fixture::new()?;
        fs::write(fixture.path(), base.to_string())?;
        let session = fixture.snapshot()?;
        fs::write(fixture.path(), b"47989")?;
        assert_eq!(fixture.snapshot()?, Services::STANDARD);
        fs::write(fixture.path(), b"invalid")?;
        assert!(fixture.snapshot().is_err());

        return timeout(Duration::from_secs(4), async {
            assert!(session.connect_tcp(3).await.is_err());
            assert!(session.connect_tcp(255).await.is_err());
            for (id, listener) in tcp.iter().enumerate() {
                let mut outgoing = session.connect_tcp(id as u8).await?;
                assert_eq!(outgoing.peer_addr()?, listener.local_addr()?);
                let (mut incoming, source) = listener.accept().await?;
                assert_eq!(source.ip(), Ipv4Addr::LOCALHOST);
                outgoing.write_u8(id as u8).await?;
                assert_eq!(incoming.read_u8().await?, id as u8);
                incoming.write_u8(42).await?;
                assert_eq!(outgoing.read_u8().await?, 42);
            }
            let (media, channels) = sockets(true, session).await?;
            assert_eq!(media, BASES[0]);
            assert_eq!(channels.len(), udp.len());
            for (id, destination) in udp.iter().enumerate() {
                let src = &channels[id].socket;
                assert_eq!(src.peer_addr()?, destination.local_addr()?);
                src.send(&[id as u8]).await?;
                let mut data = [0; 2];
                let (size, from) = destination.recv_from(&mut data).await?;
                assert_eq!(from, src.local_addr()?);
                assert_eq!(&data[..size], &[id as u8]);
                destination.send_to(&[42], from).await?;
                let size = src.recv(&mut data).await?;
                assert_eq!(&data[..size], &[42]);
            }
            Ok(())
        })
        .await?;
    }
    bail!("all spare loopback service groups are busy")
}
