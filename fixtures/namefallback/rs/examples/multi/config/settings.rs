// A demo project's own Settings, unrelated to the crate's.
pub struct Settings { // def rs.demo.Settings
    pub verbose: bool,
}

impl Settings {
    pub fn load() -> Settings { // def rs.demo.Settings.load
        Settings { verbose: false }
    }
}
