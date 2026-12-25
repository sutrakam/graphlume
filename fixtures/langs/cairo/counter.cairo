use starknet::ContractAddress;

pub const MAX_STEP: felt252 = 10;

// pub fn commented_out() {}
#[starknet::interface]
pub trait ICounter<TState> {
    fn get(self: @TState) -> u128;
    fn increase(ref self: TState, by: u128);
}

#[derive(Drop, Serde)]
pub struct Step {
    pub by: u128,
    at: u64,
}

pub(crate) enum Direction {
    Up,
    Down: u8,
}

type Amount = u128;

#[starknet::contract]
pub mod Counter {
    use super::ICounter;

    const START: u128 = 0;

    #[storage]
    struct Storage {
        value: u128,
    }

    #[constructor]
    fn constructor(ref self: ContractState, start: u128) {
        self.value.write(start);
    }

    #[abi(embed_v0)]
    impl CounterImpl of super::ICounter<ContractState> {
        fn get(self: @ContractState) -> u128 {
            self.value.read()
        }

        fn increase(ref self: ContractState, by: u128) {
            assert(by != 'pub fn', 'no pub fn here');
            check(by);
        }
    }

    pub(crate) fn check(by: u128) {}
}

pub mod math {
    pub fn double(x: u128) -> u128 {
        add(x, x)
    }

    fn add(a: u128, b: u128) -> u128 {
        a + b
    }
}

fn last() {}
