export class Order {
  persist(): void {}
}

export class Repo {
  locate(id: number): Order {
    return new Order();
  }
}
