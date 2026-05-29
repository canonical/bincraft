public class App {
    public static void main(String[] args) {
        io.github.backpaper0.example.hello.Hello mavenHello = new io.github.backpaper0.example.hello.Hello();
        System.out.println(mavenHello.greeting("craft") + " And " + Hello.GREETING);
    }
}
