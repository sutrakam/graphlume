import { Repository } from "typeorm";
import { TagEntity as Tag } from "./tag.entity";

export class TagService {
  constructor(private readonly tagRepository: Repository<Tag>) {}

  async findAll() {
    return await this.tagRepository.find();
  }

  async add(name: string) {
    return await this.tagRepository.save({ name });
  }

  use(req: any, user: any) {
    req.tag = user.tag;
  }
}
