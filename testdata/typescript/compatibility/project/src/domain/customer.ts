import { Entity, Auditable } from '@shared';
import type { Address } from './address';

export enum Tier {
  Standard = 'standard',
  Gold = 'gold',
}

export class Customer extends Entity implements Auditable {
  readonly createdAt = new Date();
  updatedBy?: string;
  addresses: Address[] = [];
  #note = '';

  constructor(id: string, public name: string, private tier: Tier = Tier.Standard) {
    super(id);
  }

  validate(): boolean {
    return this.name.length > 0;
  }
}

export type CustomerId = string;
