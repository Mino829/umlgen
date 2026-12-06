export abstract class Base {
  constructor(protected readonly name: string) {
    this.init();
  }

  private init(): void {}
  protected hook(): void {}
  abstract render(): string;

  get total(): number { return 1; }
  set total(value: number) {}

  run(): void {
    this.hook();
  }
}

export class Derived extends Base {
  constructor() {
    super('derived');
    this.prepare();
  }

  private prepare(): void {}

  protected hook(): void {
    super.hook();
  }

  render(): string { return 'derived'; }

  useAccessors(): number {
    this.total = 2;
    return this.total;
  }
}

export namespace Tools {
  export function helper(): void {
    inner();
  }

  function inner(): void {}
}
