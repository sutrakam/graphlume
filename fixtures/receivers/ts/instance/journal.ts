// A module that builds one instance of its class and exports it.
export class Journal {
  write(line: string): void {} // def Journal.write
  flush(): void {} // def Journal.flush
}

export class Ledger {
  write(line: string): void {} // def Ledger.write
}

export const journal = new Journal();
export const ledger: Ledger = makeLedger();

function makeLedger(): Ledger {
  return new Ledger();
}
