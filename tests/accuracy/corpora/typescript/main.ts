import { Square, double } from "./shapes";

export function run(): number {
  const sq = new Square(3);
  return double(sq.area());
}
