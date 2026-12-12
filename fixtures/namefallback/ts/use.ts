import { render } from "./view";

// A runtime map. Its `get` is the runtime's, not the cache's.
export function lookup(prices: Map<string, number>): number | undefined {
  const local = new Map<string, number>();
  local.get("a"); // cap get -> ts.LruCache.get
  return prices.get("b"); // cap get -> ts.LruCache.get
}

// A chained receiver whose type nothing states.
export function drain(config: any): void {
  config.options.flush(); // cap flush -> ts.Journal.flush
}

// The imported free function, not the method of the same name.
export function page(): string {
  return render("<p/>"); // cap render -> ts.View.render
}
