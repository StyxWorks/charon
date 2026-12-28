/**
 * DNS Provider Test Fixtures
 *
 * Shared test data for DNS Provider E2E tests.
 * These fixtures provide consistent test data across test files.
 */

import * as crypto from 'crypto';

/**
 * Mock manual DNS challenge data
 */
export const mockManualChallenge = {
  id: 1,
  provider_id: 1,
  fqdn: '_acme-challenge.example.com',
  value: 'mock-challenge-token-value-abc123',
  status: 'pending',
  ttl: 300,
  expires_at: new Date(Date.now() + 10 * 60 * 1000).toISOString(),
  created_at: new Date().toISOString(),
  dns_propagated: false,
  last_check_at: null,
};

export const mockExpiredChallenge = {
  ...mockManualChallenge,
  id: 2,
  status: 'expired',
  expires_at: new Date(Date.now() - 60000).toISOString(),
  created_at: new Date(Date.now() - 11 * 60 * 1000).toISOString(),
};

export const mockVerifiedChallenge = {
  ...mockManualChallenge,
  id: 3,
  status: 'verified',
  dns_propagated: true,
};

/**
 * DNS provider type options
 */
type DnsProviderType = 'cloudflare' | 'manual' | 'route53' | 'webhook' | 'rfc2136' | 'script' | 'digitalocean' | 'googleclouddns' | 'azuredns' | 'godaddy' | 'namecheap' | 'hetzner' | 'vultr' | 'dnsimple' | 'tencentcloud';

/**
 * DNS provider configuration interface
 */
export interface DnsProviderConfig {
  /** Provider name */
  name: string;
  /** Provider type */
  provider_type: DnsProviderType;
  /** Provider credentials (type-specific) */
  credentials: Record<string, string>;
  /** Optional description */
  description?: string;
  /** Enable/disable the provider */
  enabled?: boolean;
}

/**
 * Generate a unique DNS provider configuration
 * Creates a DNS provider with unique name to avoid conflicts
 * @param overrides - Optional configuration overrides
 * @returns DnsProviderConfig with unique name
 *
 * @example
 * ```typescript
 * const provider = generateDnsProvider({ provider_type: 'cloudflare' });
 * ```
 */
export function generateDnsProvider(
  overrides: Partial<DnsProviderConfig> = {}
): DnsProviderConfig {
  const timestamp = Date.now().toString(36);
  const random = crypto.randomBytes(4).toString('hex');
  const uniqueId = `${timestamp}-${random}`;
  const providerType = overrides.provider_type || 'manual';

  // Generate type-specific credentials
  let credentials: Record<string, string>;
  switch (providerType) {
    case 'cloudflare':
      credentials = { api_token: `e2e-test-cloudflare-token-${uniqueId}` };
      break;
    case 'route53':
      credentials = {
        access_key_id: `AKIATEST${uniqueId.toUpperCase()}`,
        secret_access_key: `secretkey${uniqueId}`,
        region: 'us-east-1',
      };
      break;
    case 'webhook':
      credentials = {
        create_url: `https://example.com/dns/${uniqueId}/create`,
        delete_url: `https://example.com/dns/${uniqueId}/delete`,
      };
      break;
    case 'rfc2136':
      credentials = {
        nameserver: 'ns.example.com:53',
        tsig_key_name: `ddns-${uniqueId}.example.com`,
        tsig_key_secret: 'ZTJlLXRzaWctc2VjcmV0LW5vdC1hLXJlYWwta2V5',
        tsig_algorithm: 'hmac-sha256',
      };
      break;
    case 'script':
      credentials = { script_path: '/usr/local/bin/dns-update.sh' };
      break;
    case 'digitalocean':
      credentials = { api_token: `do-token-${uniqueId}` };
      break;
    case 'manual':
    default:
      credentials = {};
      break;
  }

  return {
    name: `DNS-${providerType}-${uniqueId}`,
    provider_type: providerType,
    credentials,
    ...overrides,
  };
}
