import { describe, it, expect } from 'vitest';

import { WRITE_RATE_LIMITS } from '../../../api/orthrus';
import { normalizeWriteRate, parseWriteRateInput } from '../writeRateLimit';

const { burst, perMinute } = WRITE_RATE_LIMITS;

describe('parseWriteRateInput', () => {
  it.each([
    ['at the minimum', '1', burst, 1],
    ['at the maximum', '100', burst, 100],
    ['a default', '5', burst, 5],
    ['surrounding spaces', ' 30 ', perMinute, 30],
  ])('accepts %s', (_label, text, bounds, expected) => {
    expect(parseWriteRateInput(text, bounds)).toBe(expected);
  });

  it.each([
    ['empty', '', burst],
    ['whitespace only', '   ', burst],
    ['decimal', '2.5', burst],
    ['exponent form', '1e2', burst],
    ['non-numeric', 'abc', burst],
    ['zero', '0', burst],
    ['negative', '-1', burst],
    ['one above the burst maximum', '101', burst],
    ['one above the per-minute maximum', '121', perMinute],
    ['an absurdly large number', '99999999999999999999', perMinute],
  ])('rejects %s', (_label, text, bounds) => {
    expect(parseWriteRateInput(text, bounds)).toBeNull();
  });
});

describe('normalizeWriteRate', () => {
  it('returns an in-bounds stored value unchanged', () => {
    expect(normalizeWriteRate(42, burst)).toBe(42);
    expect(normalizeWriteRate(1, burst)).toBe(1);
    expect(normalizeWriteRate(120, perMinute)).toBe(120);
  });

  it('falls back to the default for a missing value', () => {
    expect(normalizeWriteRate(undefined, burst)).toBe(5);
    expect(normalizeWriteRate(undefined, perMinute)).toBe(30);
  });

  it('falls back to the default for zero and negative values', () => {
    expect(normalizeWriteRate(0, burst)).toBe(5);
    expect(normalizeWriteRate(-4, perMinute)).toBe(30);
  });

  it('caps a value above the maximum', () => {
    expect(normalizeWriteRate(500, burst)).toBe(100);
    expect(normalizeWriteRate(121, perMinute)).toBe(120);
  });
});
