use hello_lib::greeting;

fn main() {
    let args = std::env::args().collect::<Vec<String>>();
    let greeting = greeting(args.get(1).map_or("World", String::as_ref));
    println!("{greeting}");
}
