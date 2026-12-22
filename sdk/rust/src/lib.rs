//! ABI 1 for wasm32-unknown-unknown plugins.
pub use serde_json::{Value, json};
use std::cell::RefCell;
pub type Reply = Result<Value, String>;

#[cfg(target_arch = "wasm32")]
#[link(wasm_import_module = "cliamp")]
unsafe extern "C" {
    #[link_name = "call"]
    fn request(p: *const u8, n: u32) -> u32;
    fn read(p: *mut u8, n: u32) -> u32;
}

// Native tests have no guest imports. In particular, read is a libc symbol.
#[cfg(not(target_arch = "wasm32"))]
pub fn call(_: &str, _: Value) -> Reply {
    Err("cliamp host calls require WebAssembly".into())
}

#[cfg(target_arch = "wasm32")]
pub fn call(method: &str, params: Value) -> Reply {
    let data = json!({"method":method,"params":params}).to_string();
    let n = unsafe { request(data.as_ptr(), data.len() as u32) };
    if n == 0 || n > 8 << 20 {
        return Err("invalid host response size".into());
    }
    let mut bytes = vec![0; n as usize];
    if unsafe { read(bytes.as_mut_ptr(), n) } != n {
        return Err("cannot read host result".into());
    }
    let mut reply: Value = serde_json::from_slice(&bytes).map_err(|e| e.to_string())?;
    if let Some(e) = reply["error"].as_str() {
        return Err(e.into());
    }
    Ok(reply["result"].take())
}

thread_local! {
    static INPUT: RefCell<Vec<u8>> = const { RefCell::new(Vec::new()) };
    static OUTPUT: RefCell<Vec<u8>> = const { RefCell::new(Vec::new()) };
}

#[unsafe(no_mangle)]
pub extern "C" fn cliamp_alloc(n: u32) -> *mut u8 {
    INPUT.with_borrow_mut(|b| {
        b.resize(n as usize, 0);
        b.as_mut_ptr()
    })
}

fn send(data: Vec<u8>) -> u64 {
    let pair = ((data.as_ptr() as u64) << 32) | data.len() as u64;
    OUTPUT.set(data);
    pair
}

pub fn dispatch(callback: fn(&str, &Value) -> Reply) -> u64 {
    let req: Value = INPUT.with_borrow(|b| serde_json::from_slice(b).unwrap());
    let response = match callback(req["method"].as_str().unwrap(), &req["params"]) {
        Ok(v) => json!({"result":v}),
        Err(e) => json!({"error":e}),
    };
    send(response.to_string().into_bytes())
}

pub struct Frame {
    pub rows: usize,
    pub cols: usize,
    pub number: u64,
    pub bands: Vec<f32>,
}

// DEFAULT_FG and DEFAULT_BG select the default foreground and background of
// the terminal for a cell. Add one to the code point with |. The host then
// ignores that color byte. A theme with a background sets the default colors.
pub const DEFAULT_FG: u32 = 1 << 24;
pub const DEFAULT_BG: u32 = 1 << 25;

// A panic in WebAssembly drops no borrow, so the callback runs without one.
pub fn draw(callback: fn(&Frame) -> Vec<u8>) -> u64 {
    let frame = INPUT.with_borrow(|b| Frame {
        rows: u32::from_le_bytes(b[..4].try_into().unwrap()) as usize,
        cols: u32::from_le_bytes(b[4..8].try_into().unwrap()) as usize,
        number: u64::from_le_bytes(b[8..16].try_into().unwrap()),
        bands: b[16..]
            .chunks_exact(4)
            .map(|v| f32::from_le_bytes(v.try_into().unwrap()))
            .collect(),
    });
    send(callback(&frame))
}

#[macro_export]
macro_rules! plugin {
    ($handle:path $(, $draw:path)?) => {
        #[unsafe(no_mangle)]
        pub extern "C" fn cliamp_handle(_: u32) -> u64 { $crate::dispatch($handle) }
        $(#[unsafe(no_mangle)]
        pub extern "C" fn cliamp_render(_: u32) -> u64 { $crate::draw($draw) })?
    };
}
