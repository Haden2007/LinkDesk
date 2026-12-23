use anyhow::{Result, bail, ensure};
use base64::{Engine, engine::general_purpose::URL_SAFE_NO_PAD as B64};
use iroh::{EndpointAddr, EndpointId, RelayMode, RelayUrl};
use sha2::{Digest, Sha256};
use std::net::{IpAddr, SocketAddr};

pub const PREFIX: &str = "LD-I1-";
pub type Secret = [u8; 24];

pub fn relays() -> Vec<RelayUrl> {
    RelayMode::Default.relay_map().urls()
}

fn allowed(addr: &SocketAddr) -> bool {
    let ip = addr.ip().to_canonical();
    addr.port() >= 1024
        && !ip.is_unspecified()
        && !ip.is_multicast()
        && !ip.is_loopback()
        && match ip {
            IpAddr::V4(a) => !a.is_link_local() && !a.is_broadcast(),
            IpAddr::V6(a) => !a.is_unicast_link_local(),
        }
}

// Only names already in the compiled-in relay map can be included.
pub fn encode(addr: &EndpointAddr, secret: Secret) -> Result<String> {
    let mut raw = Vec::from(addr.id.as_bytes().as_slice());
    raw.extend(secret);
    let relay = addr
        .relay_urls()
        .next()
        .and_then(|u| relays().into_iter().find(|r| r == u));
    let name = relay.as_ref().map_or("", |u| u.as_str());
    raw.push(name.len().try_into()?);
    raw.extend(name.as_bytes());
    let mut addresses: Vec<_> = addr.ip_addrs().filter(|a| allowed(a)).collect();
    addresses.sort_by_key(|a| (a.is_ipv6(), a.ip()));
    // Include both families even on machines with many VPN adapters.
    let v4 = addresses.iter().filter(|a| a.is_ipv4()).take(6);
    let v6 = addresses.iter().filter(|a| a.is_ipv6()).take(4);
    ensure!(!addresses.is_empty() || !name.is_empty(), "noRoute");
    for a in v4.chain(v6) {
        match a.ip() {
            IpAddr::V4(ip) => {
                raw.push(4);
                raw.extend(ip.octets());
            }
            IpAddr::V6(ip) => {
                raw.push(6);
                raw.extend(ip.octets());
            }
        }
        raw.extend(a.port().to_be_bytes());
    }
    raw.extend_from_slice(&Sha256::digest(&raw)[..4]);
    Ok(format!("{PREFIX}{}", B64.encode(raw)))
}

pub fn decode(code: &str) -> Result<(EndpointAddr, Secret)> {
    ensure!(code.len() <= 512);
    let raw = B64.decode(
        code.strip_prefix(PREFIX)
            .ok_or_else(|| anyhow::anyhow!("prefix"))?,
    )?;
    ensure!(raw.len() >= 61);
    let (payload, sum) = raw.split_at(raw.len() - 4);
    ensure!(&Sha256::digest(payload)[..4] == sum);
    let mut addr = EndpointAddr::new(EndpointId::from_bytes(payload[..32].try_into()?)?);
    let secret = payload[32..56].try_into()?;
    let len = payload[56] as usize;
    let mut rest = &payload[57..];
    ensure!(rest.len() >= len);
    if len != 0 {
        let url = relays()
            .into_iter()
            .find(|u| u.as_str().as_bytes() == &rest[..len])
            .ok_or_else(|| anyhow::anyhow!("relay"))?;
        addr = addr.with_relay_url(url);
    }
    rest = &rest[len..];
    let mut count = 0;
    while !rest.is_empty() {
        count += 1;
        ensure!(count <= 10);
        let n = match rest[0] {
            4 => 4,
            6 => 16,
            _ => bail!("family"),
        };
        ensure!(rest.len() >= n + 3);
        let ip = if n == 4 {
            IpAddr::from(<[u8; 4]>::try_from(&rest[1..5])?)
        } else {
            IpAddr::from(<[u8; 16]>::try_from(&rest[1..17])?)
        };
        let a = SocketAddr::new(ip, u16::from_be_bytes([rest[1 + n], rest[2 + n]]));
        ensure!(allowed(&a));
        addr = addr.with_ip_addr(a);
        rest = &rest[n + 3..];
    }
    ensure!(len + count > 0);
    Ok((addr, secret))
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn roundtrip() {
        let id = iroh::SecretKey::from_bytes(&[8; 32]).public();
        let addr = EndpointAddr::new(id)
            .with_ip_addr("192.168.1.8:34899".parse().unwrap())
            .with_ip_addr("[2001:db8::1]:40000".parse().unwrap())
            .with_relay_url(relays()[0].clone());
        let code = encode(&addr, [7; 24]).unwrap();
        assert_eq!(decode(&code).unwrap(), (addr, [7; 24]));
        for i in 0..code.len() {
            assert!(decode(&code[..i]).is_err());
        }
        let mut broken = code.into_bytes();
        broken[35] ^= 1;
        assert!(decode(std::str::from_utf8(&broken).unwrap()).is_err());
        assert!(
            encode(
                &EndpointAddr::new(id).with_ip_addr("127.0.0.1:47990".parse().unwrap()),
                [7; 24]
            )
            .is_err()
        );
    }
}
