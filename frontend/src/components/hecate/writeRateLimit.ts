export type WriteRateBounds = { readonly min: number; readonly max: number; readonly default: number };

/**
 * Parses a whole number typed into a write-rate input. Empty, decimal, non-numeric and
 * out-of-range text all return null, which the dialog shows as an inline error.
 * @param text - The raw value of the input
 * @param bounds - The allowed range and default for this field
 * @returns The whole number, or null when the text is not a valid value
 */
export function parseWriteRateInput(text: string, bounds: WriteRateBounds): number | null {
  const trimmed = text.trim();
  if (!/^\d+$/.test(trimmed)) return null;
  const value = Number(trimmed);
  return value >= bounds.min && value <= bounds.max ? value : null;
}

/**
 * The value the backend actually enforces for a stored write-rate setting (write_limit.go
 * normalized()): a missing or below-minimum value falls back to the default, and a value above the
 * maximum is capped. Compare against this, never the raw stored number, so a stored value outside
 * the bounds does not leave the reconnect notice on forever.
 * @param stored - The stored value from the agent, if any
 * @param bounds - The allowed range and default for this field
 * @returns The effective value
 */
export function normalizeWriteRate(stored: number | undefined, bounds: WriteRateBounds): number {
  return stored === undefined || stored < bounds.min ? bounds.default : Math.min(stored, bounds.max);
}
