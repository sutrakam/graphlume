import java.util.List;

class Uses {
    int size(List<String> xs) {
        return count(xs);
    }

    private int count(List<String> xs) {
        return xs.size();
    }
}
