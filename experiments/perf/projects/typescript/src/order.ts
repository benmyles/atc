import { parse } from "./line";

export function totals(items: Iterable<unknown>): Map<string, number> {
  const costs = new Map<string, number>();
  for (const item of items) {
    const { sku, cents, units } = parse(item);
    const total = (costs.get(sku) ?? 0) + cents * units;
    if (!Number.isSafeInteger(total)) throw new RangeError("amount too large");
    costs.set(sku, total);
  }
  return costs;
}
