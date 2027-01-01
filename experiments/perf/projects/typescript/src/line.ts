export interface Line {
  sku: string;
  cents: number;
  units: number;
}

export function parse(value: unknown): Line {
  if (value && typeof value === "object") {
    const { sku, cents, units } = value as Partial<Line>;
    if (typeof sku === "string" && sku.trim() &&
        typeof cents === "number" && Number.isSafeInteger(cents) && cents >= 0 &&
        typeof units === "number" && Number.isSafeInteger(units) && units > 0) {
      return { sku, cents, units };
    }
  }
  throw new TypeError("invalid order line");
}
