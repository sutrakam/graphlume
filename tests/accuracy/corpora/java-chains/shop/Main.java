package shop;

public class Main {
    public void run() {
        Repo repo = new Repo();
        repo.locate(1).persist();
        repo.locate(2).stamp();
    }
}
