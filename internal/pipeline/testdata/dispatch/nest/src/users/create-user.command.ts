export class CreateUserCommand {
  constructor(public readonly name: string) {}
}

export class UserCreatedEvent {
  constructor(public readonly id: string) {}
}
