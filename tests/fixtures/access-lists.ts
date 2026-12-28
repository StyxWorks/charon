/**
 * Access List (ACL) Test Fixtures
 *
 * Generators for Access List E2E tests.
 *
 * The backend expects AccessList with:
 * - type: 'whitelist' | 'blacklist' | 'geo_whitelist' | 'geo_blacklist'
 * - ip_rules: JSON string of {cidr, description} objects
 * - country_codes: comma-separated ISO country codes (for geo types)
 */

import { generateUniqueId, generateCIDR } from './test-data';
import type { AccessListData } from '../utils/TestDataManager';

/**
 * Complete access list configuration (matches backend AccessList model)
 */
export interface AccessListConfig extends AccessListData {
  /** Optional description */
  description?: string;
}

/**
 * Generate a unique access list configuration
 * Creates an ACL with unique name to avoid conflicts
 * @param overrides - Optional configuration overrides
 * @returns AccessListConfig with unique name
 *
 * @example
 * ```typescript
 * const acl = generateAccessList({ type: 'blacklist' });
 * ```
 */
export function generateAccessList(
  overrides: Partial<AccessListConfig> = {}
): AccessListConfig {
  const id = generateUniqueId();
  return {
    name: `ACL-${id}`,
    type: 'whitelist',
    ipRules: [
      { cidr: generateCIDR(24) },
    ],
    description: `Generated access list ${id}`,
    ...overrides,
  };
}

/**
 * Generate whitelist for specific IPs
 * @param allowedIPs - Array of IP/CIDR addresses to whitelist
 * @returns AccessListConfig
 */
export function generateAllowListForIPs(allowedIPs: string[]): AccessListConfig {
  return {
    name: `AllowList-${generateUniqueId()}`,
    type: 'whitelist',
    ipRules: allowedIPs.map((ip) => ({
      cidr: ip.includes('/') ? ip : `${ip}/32`,
    })),
    description: `Whitelist for ${allowedIPs.length} IPs`,
  };
}

/**
 * Generate blacklist for specific IPs
 * @param deniedIPs - Array of IP/CIDR addresses to blacklist
 * @returns AccessListConfig
 */
export function generateDenyListForIPs(deniedIPs: string[]): AccessListConfig {
  return {
    name: `DenyList-${generateUniqueId()}`,
    type: 'blacklist',
    ipRules: deniedIPs.map((ip) => ({
      cidr: ip.includes('/') ? ip : `${ip}/32`,
    })),
    description: `Blacklist for ${deniedIPs.length} IPs`,
  };
}
