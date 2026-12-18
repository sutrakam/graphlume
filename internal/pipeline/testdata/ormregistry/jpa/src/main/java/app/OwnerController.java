package app;

public class OwnerController {

    private final OwnerRepository owners;

    public OwnerController(OwnerRepository owners) {
        this.owners = owners;
    }

    public String create(Owner owner) {
        this.owners.save(owner);
        return "ok";
    }

    public Owner show(Integer id) {
        return this.owners.findById(id).get();
    }

    public void unrelated(PlainDao plain) {
        plain.save("x");
    }
}
