// The crate's own Gauge. A dependency exports a type of the same name.
pub struct Gauge { // def rs.Gauge
    pub n: u64,
}

impl Gauge {
    pub fn new() -> Gauge { // def rs.Gauge.new
        Gauge { n: 0 }
    }

    pub fn tick(&mut self, by: u64) { // def rs.Gauge.tick
        self.n += by;
    }
}

pub fn local_use() {
    let mut g = Gauge::new(); // bind new -> rs.Gauge.new
    g.tick(1); // bind tick -> rs.Gauge.tick
}
