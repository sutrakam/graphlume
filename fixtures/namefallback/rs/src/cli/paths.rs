// The type named by its full path, with no `use` in the file.
pub fn by_path() -> String {
    let a = crate::config::Settings::load(); // bind load -> rs.Settings.load; cap load -> rs.demo.Settings.load
    let b = super::super::config::Settings::load(); // bind load -> rs.Settings.load; cap load -> rs.demo.Settings.load
    a.name + &b.name
}
