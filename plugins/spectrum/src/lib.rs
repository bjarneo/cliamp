use cliamp_plugin::{Frame, Reply, Value, json, plugin};

fn handle(method: &str, _: &Value) -> Reply {
    Ok(if method == "command.ping" {
        json!("pong")
    } else {
        Value::Null
    })
}

fn draw(f: &Frame) -> Vec<u8> {
    let mut cells = Vec::with_capacity(1 + 6 * f.rows * f.cols);
    cells.push(0xff);
    for y in (0..f.rows).rev() {
        for x in 0..f.cols {
            let level = f.bands[x * f.bands.len() / f.cols];
            let lit = level * f.rows as f32 > y as f32;
            let ch = if lit { '█' } else { ' ' };
            cells.extend_from_slice(&(ch as u32).to_le_bytes());
            cells.push(39 + (5 * y / f.rows) as u8 * 36);
            cells.push(234);
        }
    }
    cells
}

plugin!(handle, draw);
