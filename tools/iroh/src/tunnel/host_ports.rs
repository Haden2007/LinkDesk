//! Windows host only. Never take a port, path or destination from the caller.
use super::Services;
use anyhow::{Context, Result, bail};
use std::{
    env,
    fs::File,
    io::{ErrorKind, Read},
    path::Path,
};

pub(super) fn load() -> Result<Services> {
    from_executable(&env::current_exe()?)
}

fn from_executable(exe: &Path) -> Result<Services> {
    let install = exe.parent().and_then(Path::parent).context("install")?;
    let file = match File::open(install.join("host").join("linkdesk-stream.port")) {
        Ok(file) => file,
        // An old installation does not have the selector file. Never use the
        // default when the installed selector is unreadable or malformed.
        Err(e) if e.kind() == ErrorKind::NotFound => return Ok(Services::STANDARD),
        Err(e) => return Err(e.into()),
    };
    let mut value = Vec::with_capacity(6);
    file.take(6).read_to_end(&mut value)?;
    decode(&value)
}

fn decode(value: &[u8]) -> Result<Services> {
    let base = match value {
        b"47989" => return Ok(Services::STANDARD),
        b"42989" => 42989,
        b"40989" => 40989,
        b"31989" => 31989,
        b"29989" => 29989,
        _ => bail!("invalid stream selector"),
    };
    Ok(Services {
        tcp: [base, base - 5, base + 21],
        udp: [base + 9, base + 10, base + 11, base + 13],
    })
}

#[cfg(test)]
mod tests;
