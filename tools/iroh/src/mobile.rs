//! HarmonyOS client only. A slot is held until every socket has been dropped.
use super::*;
use std::{
    ffi::{CStr, c_char},
    sync::Mutex,
};

#[derive(Default)]
struct Session {
    stop: Option<mpsc::Sender<String>>,
    connection: Option<Connection>,
    status: String,
}
static SLOT: Mutex<Session> = Mutex::new(Session {
    stop: None,
    connection: None,
    status: String::new(),
});

fn status(state: &str, value: &str) -> String {
    serde_json::json!({"State":state,"Value":value,"Answer":""}).to_string()
}
pub fn event(state: &str, value: &str) {
    if state == "connected" {
        SLOT.lock().unwrap().status = status(state, value);
    }
}
pub fn track(c: &Connection) {
    SLOT.lock().unwrap().connection = Some(c.clone());
}

/// # Safety
/// Input must be a NUL-terminated invitation, borrowed for this call only.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn LDIrohStart(ptr: *const c_char) -> i32 {
    if ptr.is_null() {
        return 1;
    }
    let Ok(code) = unsafe { CStr::from_ptr(ptr) }.to_str() else {
        return 1;
    };
    if invite::decode(code).is_err() {
        return 1;
    }
    let mut slot = SLOT.lock().unwrap();
    if slot.stop.is_some() {
        return 2;
    }
    let (tx, rx) = mpsc::channel(1);
    let code = code.to_owned();
    slot.stop = Some(tx);
    slot.status = status("checking", "");
    let worker = std::thread::Builder::new()
        .name("ld-iroh".into())
        .spawn(move || {
            let outcome = std::panic::catch_unwind(|| -> Result<()> {
                let rt = tokio::runtime::Builder::new_multi_thread()
                    .enable_all()
                    .worker_threads(3)
                    .build()?;
                rt.block_on(run(false, Some(code), rx))
            });
            let mut slot = SLOT.lock().unwrap();
            slot.connection = None;
            slot.stop = None;
            slot.status = match outcome {
                Ok(Ok(())) => status("closed", ""),
                _ => status("error", "irohDirect"),
            };
        });
    if worker.is_err() {
        *slot = Session::default();
        return 1;
    }
    0
}

#[unsafe(no_mangle)]
pub extern "C" fn LDIrohStop() {
    if let Some(tx) = &SLOT.lock().unwrap().stop {
        let _ = tx.try_send(String::new());
    }
}

/// # Safety
/// Output must point to at least capacity writable bytes.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn LDIrohPoll(out: *mut u8, capacity: usize) {
    let slot = SLOT.lock().unwrap();
    if !out.is_null() && capacity > slot.status.len() {
        unsafe {
            std::ptr::copy_nonoverlapping(slot.status.as_ptr(), out, slot.status.len());
            *out.add(slot.status.len()) = 0;
        }
    }
}
#[unsafe(no_mangle)]
pub extern "C" fn LDIrohRttMs() -> i32 {
    let slot = SLOT.lock().unwrap();
    let Some(c) = slot.connection.as_ref() else {
        return -1;
    };
    c.paths()
        .iter()
        .find(|p| p.is_selected())
        .map(|p| p.rtt().as_millis().max(1) as i32)
        .unwrap_or(-1)
}
