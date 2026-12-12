use cliamp_plugin::{Frame, Reply, Value, json, plugin};

fn handle(method: &str, _: &Value) -> Reply {
    if method == "command.test" {
        let mut frame = Frame {
            rows: 1,
            cols: 1,
            number: 0,
            bands: vec![0.0],
        };
        let quiet = draw(&frame);
        frame.bands[0] = 1.0;
        let loud = draw(&frame);
        if quiet == loud || loud.len() != 7 {
            return Err("invalid one-cell frame".into());
        }
        return Ok(json!("frame check passed"));
    }
    Ok(Value::Null)
}

fn draw(f: &Frame) -> Vec<u8> {
    let mut out = Vec::with_capacity(1 + 6 * f.rows * f.cols);
    out.push(0xff);
    for y in (0..f.rows).rev() {
        for x in 0..f.cols {
            let band = x * f.bands.len() / f.cols;
            let level = f.bands.get(band).copied().unwrap_or(0.0);
            let ch = if level * f.rows as f32 > y as f32 {
                '█'
            } else {
                ' '
            };
            out.extend_from_slice(&(ch as u32).to_le_bytes());
            out.extend_from_slice(&[45, 234]);
        }
    }
    out
}

plugin!(handle, draw);
