import { journal, ledger } from './journal';
import { journal as jr } from './journal';

export function report(): void {
  journal.write('start'); // call write -> Journal.write high
  jr.flush(); // call flush -> Journal.flush high
  ledger.write('total'); // call write -> Ledger.write high
}
