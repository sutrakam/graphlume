export class Shape {
  area(): number {
    return 0;
  }
}

export class Square extends Shape {
  constructor(private side: number) {
    super();
  }
  area(): number {
    return this.side * this.side;
  }
}

export function double(n: number): number {
  return n * 2;
}
