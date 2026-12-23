public class Settings {
    public String name { get; set; }
    private Integer low = 1, high = 9;

    public void apply() {
        Integer local = low;
    }

    public interface Limits {
        Integer CEILING = 100;
    }
}
