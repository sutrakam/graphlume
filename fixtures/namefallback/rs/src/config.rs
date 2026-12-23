// The crate's own Settings. A demo under examples/ declares another type of
// the same name; a `use` of this module's path says which one a call means.
pub struct Settings { // def rs.Settings
    pub name: String,
}

impl Settings {
    pub fn load() -> Settings { // def rs.Settings.load
        Settings { name: String::new() }
    }
}
