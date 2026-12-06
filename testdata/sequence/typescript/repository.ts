export interface Order {
  lines: string[];
}

export interface Repository {
  save(order: Order): void;
}

export class MemoryRepository implements Repository {
  save(order: Order): void {}
}

export class SqlRepository implements Repository {
  save(order: Order): void {}
}
