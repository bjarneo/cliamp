use cliamp_plugin::{cliamp_alloc, draw};

// The callback stands for a frame that panics. The host allocates the next
// input after it, so the callback must not hold the input.
#[test]
fn draw_does_not_hold_the_input() {
    cliamp_alloc(16);
    draw(|_| {
        cliamp_alloc(16);
        Vec::new()
    });
}
