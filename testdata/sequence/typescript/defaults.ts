function helper(): number {
  return 1;
}

export default function () {
  return helper();
}

export const arrow = (x: number) => helper() + x;
