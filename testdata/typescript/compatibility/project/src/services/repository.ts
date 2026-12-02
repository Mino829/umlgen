import { Entity } from '@shared';

export interface Repository<T extends Entity> {
  findById(id: string): Promise<T | undefined>;
  findAll(): Promise<readonly T[]>;
  save(entity: T): Promise<void>;
}
