import React from 'react';
import type { Order } from '@domain/order';
import { OrderService } from '../services/order-service';

interface Props {
  order: Order;
  service?: OrderService;
}

export class OrderView extends React.Component<Props> {
  render() {
    return <section>{this.props.order.lines.length} lines</section>;
  }
}
