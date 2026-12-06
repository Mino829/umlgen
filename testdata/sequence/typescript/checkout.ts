import { now } from '@lib/clock';
import { total } from './index';
import { Order, Repository } from './repository';

export class Checkout {
  constructor(private readonly repository: Repository) {}

  private input(): number { return 40; }
  private check(): boolean { return true; }
  private notify(order: Order): void {}
  private reject(): void {}
  private log(line: string): void {}
  private cleanup(): void {}
  private done(): void {}
  private async saveAsync(order: Order): Promise<number> {
    await Promise.resolve(1);
    return 1;
  }

  public async placeOrder(order: Order, valid: boolean): Promise<number> {
    const amount = total(this.input(), 2);
    if (valid && this.check()) {
      this.notify(order);
    } else {
      this.reject();
    }
    for (const line of order.lines) {
      this.log(line);
    }
    this.repository.save(order);
    const callback = () => this.cleanup();
    callback();
    const saved = await this.saveAsync(order);
    console.log(saved);
    function local(): number {
      return now();
    }
    local();
    return amount;
  }

  public exceptional(order: Order): void {
    try {
      this.notify(order);
    } catch (e) {
      this.reject();
    } finally {
      this.done();
    }
    this.cleanup();
  }

  public dynamic(handlers: Record<string, () => void>, key: string): void {
    handlers[key]();
    this.extension();
  }

  public extension(): void {}
}
