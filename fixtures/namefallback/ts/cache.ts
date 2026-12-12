// The only method called `get` in the project.
export class LruCache { // def ts.LruCache
  private slots: Record<string, number> = {};
  get(key: string): number { // def ts.LruCache.get
    return this.slots[key];
  }
}

// The only `flush` in the project.
export class Journal { // def ts.Journal
  flush(): void {} // def ts.Journal.flush
}
