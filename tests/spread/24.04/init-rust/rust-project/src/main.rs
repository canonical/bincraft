cfg_if::cfg_if! {
    if #[cfg(unix)] {
        fn cargo_use() { println!("hello cargo-use!"); /* unix specific functionality */ }
    } else if #[cfg(target_pointer_width = "32")] {
        fn cargo_use() { println!("hello cargo-use!"); /* non-unix, 32-bit functionality */ }
    } else {
        fn cargo_use() { println!("hello cargo-use!"); /* fallback implementation */ }
    }
}

fn main() {
    cargo_use();
}
