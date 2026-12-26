// Calls written inside the arguments of a macro are calls.
pub struct Tally { n: u32 }

impl Tally {
    pub fn start(n: u32) -> Tally { Tally { n } } // def Tally.start
    pub fn read(&self) -> u32 { self.n } // def Tally.read
}

pub struct Meter;

impl Meter {
    pub fn start(n: u32) -> Meter { Meter } // def Meter.start
    pub fn read(&self) -> u32 { 0 } // def Meter.read
}

pub fn sum_of(xs: &[Tally]) -> u32 { xs.len() as u32 } // def macro_args.sum_of

pub fn show() -> String {
    let t = Tally::start(2); // call start -> Tally.start high
    println!("{}", sum_of(&[Tally::start(1)])); // call sum_of -> macro_args.sum_of high; call start -> Tally.start high
    let v = vec![Tally::start(3)]; // call start -> Tally.start high
    assert_eq!(t.read(), 2); // call read -> Tally.read high
    format!("sum_of({})", sum_of(&v)) // call sum_of -> macro_args.sum_of high
}

pub fn template() {
    // A macro of its own language: a name before `(` is no Rust call.
    html!(sum_of(rows)); // nocall sum_of
}

pub fn joined(v: &[Tally]) {
    // Any other macro is taken to hold Rust.
    both!(sum_of(v)); // call sum_of -> macro_args.sum_of high
}
