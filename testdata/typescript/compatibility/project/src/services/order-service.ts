import { EventEmitter } from 'events';
import * as domain from '../domain';
import { Customer, Order } from '../domain';
import { Clock } from '@shared';
import { Repository } from './repository';

type OrderRepository = Repository<Order>;

export class OrderService extends EventEmitter {
  private readonly cache = new Map<string, Order>();

  constructor(private readonly orders: OrderRepository, private readonly clock: Clock) {
    super();
  }

  async place(customer: Customer, lines: domain.OrderLine[]): Promise<Order> {
    const order = new Order(String(this.clock.now().getTime()), customer);
    lines.forEach((line) => order.addLine(line));
    await this.orders.save(order);
    return order;
  }

  status(order: Order): domain.OrderStatus {
    return order.status;
  }
}
