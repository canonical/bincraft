use hello_lib::greeting;

fn main() {
    let args = std::env::args().collect::<Vec<String>>();
    let greeting = greeting(args.get(1).as_deref().unwrap_or("World"));
    println!("{greeting}");
}
