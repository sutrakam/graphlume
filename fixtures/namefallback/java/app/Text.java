package app;

import java.util.*;

public class Text { // def java.Text
    private String raw;

    // A method that wraps the library method of the same name.
    public String trim() { // def java.Text.trim
        return raw.trim(); // cap trim -> java.Text.trim
    }

    public String label(Object o) {
        Map<String, Object> m = new HashMap<>();
        m.put("a", o); // cap put -> java.Registry.put
        java.util.Objects.requireNonNull(o); // cap requireNonNull -> java.Checks.requireNonNull
        return String.format("%s", o); // cap format -> java.Checks.format
    }
}
