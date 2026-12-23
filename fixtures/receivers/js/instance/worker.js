import { queue } from './queue.js';

export function work() {
  queue.push(1); // call push -> Queue.push high
}
