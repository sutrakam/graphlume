// The dependency's Gauge, by a `use` of the crate it comes from.
use meterkit::Gauge;

pub struct View {
    bar: Gauge,
}

impl View {
    pub fn step(&mut self) {
        self.bar.tick(2); // cap tick -> rs.Gauge.tick
    }
}

pub fn fresh() {
    let mut g: Gauge = Gauge::new(); // cap new -> rs.Gauge.new
    g.tick(3); // cap tick -> rs.Gauge.tick
}
