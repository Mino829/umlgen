export function total(base: number, count: number): number {
  return discount(base) * count;
}

export function discount(base: number): number {
  return base;
}

export function recur(n: number): number {
  return n > 0 ? recur(n - 1) : 0;
}
