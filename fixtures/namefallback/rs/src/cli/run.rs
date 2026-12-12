use crate::config::Settings;

pub fn run() -> String {
    let s = Settings::load(); // bind load -> rs.Settings.load; cap load -> rs.demo.Settings.load
    s.name
}

// The crate root re-exports the type; the `use` names it there.
pub fn reexported() -> String {
    use crate::Settings;
    let s = Settings::load(); // bind load -> rs.Settings.load; cap load -> rs.demo.Settings.load
    s.name
}
