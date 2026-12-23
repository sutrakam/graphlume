// An example naming the library's type by the crate name and full path.
fn main() {
    let s = ledger_kit::config::Settings::load(); // bind load -> rs.Settings.load; cap load -> rs.demo.Settings.load
    println!("{}", s.name);
}
