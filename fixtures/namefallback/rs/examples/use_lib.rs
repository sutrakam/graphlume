// An example program uses the library by its crate name (the package name
// with `-` written `_`).
use ledger_kit::config::Settings;

fn main() {
    let s = Settings::load(); // bind load -> rs.Settings.load; cap load -> rs.demo.Settings.load
    println!("{}", s.name);
}
