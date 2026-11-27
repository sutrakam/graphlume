export class Payments {
  constructor(apiKey) { this.key = apiKey; }
}
export function createClient(apiKey) { return new Payments(apiKey); }
