export abstract class Entity<ID = string> {
  protected constructor(public readonly id: ID) {}

  abstract validate(): boolean;

  equals(other?: Entity<ID>): boolean {
    return other !== undefined && other.id === this.id;
  }
}

export interface Auditable {
  readonly createdAt: Date;
  updatedBy?: string;
}
