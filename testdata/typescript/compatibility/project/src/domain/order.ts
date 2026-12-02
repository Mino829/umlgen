import { Entity } from '../shared/entity';
import { Customer } from './customer';

export enum OrderStatus {
  Draft,
  Placed,
  Shipped,
}

export interface OrderLine {
  sku: string;
  quantity: number;
}

export class Order extends Entity {
  status = OrderStatus.Draft;
  lines: Array<OrderLine> = [];

  constructor(id: string, readonly customer: Customer, private discount: number | null = null) {
    super(id);
  }

  validate(): boolean {
    return this.lines.length > 0;
  }

  addLine(line: OrderLine): void;
  addLine(sku: string, quantity: number): void;
  addLine(value: OrderLine | string, quantity = 1): void {
    this.lines.push(typeof value === 'string' ? { sku: value, quantity } : value);
  }
}
