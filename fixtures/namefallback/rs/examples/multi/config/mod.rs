// A module of the demo program: its `use` is relative to the demo, which is a
// crate of its own, and never names the library's Settings.
pub mod settings;

pub use settings::Settings;

pub fn fresh() -> Settings {
    Settings::load() // cap load -> rs.Settings.load
}
