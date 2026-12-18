import { Controller, Post } from '@nestjs/common';
import { CommandBus } from '@nestjs/cqrs';
import { CreateUserCommand } from './create-user.command';

@Controller('users')
export class UsersController {
  constructor(private readonly commandBus: CommandBus) {}

  @Post()
  async create() {
    return this.commandBus.execute(new CreateUserCommand('bob'));
  }

  async notABus(runner: Runner) {
    return runner.execute(new CreateUserCommand('bob'));
  }
}
