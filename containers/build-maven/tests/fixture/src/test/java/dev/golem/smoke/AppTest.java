package dev.golem.smoke;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;

import org.junit.jupiter.api.Test;

class AppTest {
    @Test
    void greets() {
        assertEquals("svc", App.greeting());
    }

    // The smoke test sets SMOKE_FAIL to check that a failing test fails the build.
    @Test
    void failsOnRequest() {
        assertNull(System.getenv("SMOKE_FAIL"));
    }
}
