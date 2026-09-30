pub fn greeting(user: &str) -> String {
    format!("Hello, {}!", user)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn greet_world() {
        let result = greeting("World");
        assert_eq!(result, "Hello, World!");
    }

    #[test]
    fn greet_bincraft() {
        let result = greeting("Bincraft");
        assert_eq!(result, "Hello, Bincraft!");
    }
}
