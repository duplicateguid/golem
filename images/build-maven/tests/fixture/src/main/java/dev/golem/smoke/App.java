package dev.golem.smoke;

/** Smallest program the build-maven smoke test can package. */
public final class App {
    private App() {
    }

    static String greeting() {
        return "svc";
    }

    public static void main(String[] args) {
        System.out.println(greeting());
    }
}
