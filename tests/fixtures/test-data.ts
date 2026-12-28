/**
 * Test Data Generators - Common test data factories
 *
 * This module provides functions to generate realistic test data
 * with unique identifiers to prevent collisions in parallel tests.
 *
 * @example
 * ```typescript
 * import { generateUniqueId, generateDomain } from './fixtures/test-data';
 *
 * const domain = generateDomain(generateUniqueId('proxy'));
 * ```
 */

import * as crypto from 'crypto';

/**
 * Generate a unique identifier with optional prefix
 * Uses timestamp + high-resolution time + random bytes for maximum uniqueness
 * @param prefix - Optional prefix for the ID
 * @returns Unique identifier string
 *
 * @example
 * ```typescript
 * const id = generateUniqueId('test');
 * // Returns: "test-m1abc123-0042-deadbeef"
 * ```
 */
export function generateUniqueId(prefix = ''): string {
  const timestamp = Date.now().toString(36);
  // Add high-resolution time component for nanosecond-level uniqueness
  const hrTime = process.hrtime.bigint().toString(36).slice(-4);
  const random = crypto.randomBytes(4).toString('hex');
  return prefix ? `${prefix}-${timestamp}-${hrTime}-${random}` : `${timestamp}-${hrTime}-${random}`;
}

/**
 * Generate a valid private IP address (RFC 1918)
 * Uses 10.x.x.x range to avoid conflicts with local networks
 * @param options - Configuration options
 * @returns Valid IP address string
 *
 * @example
 * ```typescript
 * const ip = generateIPAddress();
 * // Returns: "10.42.128.15"
 *
 * const specificRange = generateIPAddress({ octet2: 100 });
 * // Returns: "10.100.x.x"
 * ```
 */
export function generateIPAddress(options: {
  /** Second octet (0-255), random if not specified */
  octet2?: number;
  /** Third octet (0-255), random if not specified */
  octet3?: number;
  /** Fourth octet (1-254), random if not specified */
  octet4?: number;
} = {}): string {
  const o2 = options.octet2 ?? secureRandomInt(256);
  const o3 = options.octet3 ?? secureRandomInt(256);
  const o4 = options.octet4 ?? secureRandomInt(253) + 1; // 1-254
  return `10.${o2}.${o3}.${o4}`;
}

/**
 * Generate a valid CIDR range
 * @param prefix - CIDR prefix (8-32)
 * @returns Valid CIDR string
 *
 * @example
 * ```typescript
 * const cidr = generateCIDR(24);
 * // Returns: "10.42.128.0/24"
 * ```
 */
export function generateCIDR(prefix: number = 24): string {
  const ip = generateIPAddress({ octet4: 0 });
  return `${ip}/${prefix}`;
}

/**
 * Generate a valid port number
 * @param options - Configuration options
 * @returns Valid port number
 *
 * @example
 * ```typescript
 * const port = generatePort();
 * // Returns: 8080-65000 range
 *
 * const specificRange = generatePort({ min: 3000, max: 4000 });
 * // Returns: 3000-4000 range
 * ```
 */
export function generatePort(options: {
  /** Minimum port (default: 8080) */
  min?: number;
  /** Maximum port (default: 65000) */
  max?: number;
} = {}): number {
  const { min = 8080, max = 65000 } = options;
  return secureRandomInt(max - min + 1) + min;
}

function secureRandomInt(maxExclusive: number): number {
  if (maxExclusive <= 0) {
    throw new Error('maxExclusive must be positive');
  }
  const maxUint32 = 0xffffffff;
  const limit = maxUint32 - ((maxUint32 + 1) % maxExclusive);
  while (true) {
    const random = crypto.randomBytes(4).readUInt32BE(0);
    if (random <= limit) {
      return random % maxExclusive;
    }
  }
}

/**
 * Counter for additional uniqueness within same millisecond
 */
let domainCounter = 0;

/**
 * Generate a unique domain name for testing
 * Uses timestamp + counter for uniqueness while keeping length reasonable
 * @param subdomain - Optional subdomain prefix
 * @returns Unique domain string guaranteed to be unique even in rapid calls
 */
export function generateDomain(subdomain = 'app'): string {
  // Increment counter and wrap at 9999 to keep domain lengths reasonable
  domainCounter = (domainCounter + 1) % 10000;
  // Use shorter ID format: base36 timestamp (7 chars) + random (4 chars)
  const timestamp = Date.now().toString(36).slice(-7);
  const random = crypto.randomBytes(2).toString('hex');
  // Format: subdomain-timestamp-random-counter.test.local
  // Example: proxy-1abc123-a1b2-1.test.local (max ~35 chars)
  return `${subdomain}-${timestamp}-${random}-${domainCounter}.test.local`;
}
