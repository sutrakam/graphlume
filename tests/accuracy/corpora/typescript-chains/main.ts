import { Repo } from "./repo";

export function run(): void {
  const repo: Repo = new Repo();
  repo.locate(1).persist();
}

run();
