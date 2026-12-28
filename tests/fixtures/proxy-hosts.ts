/**
 * Proxy Host Test Fixtures
 *
 * Generator for proxy host E2E tests.
 */

import {
  generateDomain,
  generateIPAddress,
  generatePort,
} from './test-data';

/**
 * Proxy host configuration interface
 */
export interface ProxyHostConfig {
  /** Domain name for the proxy */
  domain: string;
  /** Target hostname or IP */
  forwardHost: string;
  /** Target port */
  forwardPort: number;
  /** Friendly name for the proxy host */
  name?: string;
  /** Protocol scheme */
  scheme: 'http' | 'https';
  /** Enable WebSocket support */
  websocketSupport: boolean;
  /** Enable HTTP/2 */
  http2Support?: boolean;
  /** Enable gzip compression */
  gzipEnabled?: boolean;
  /** Custom headers */
  customHeaders?: Record<string, string>;
  /** Access list ID (if applicable) */
  accessListId?: string;
  /** Certificate ID (if applicable) */
  certificateId?: string;
  /** Enable HSTS */
  hstsEnabled?: boolean;
  /** Force SSL redirect */
  forceSSL?: boolean;
  /** Block exploits */
  blockExploits?: boolean;
  /** Custom Caddy configuration */
  advancedConfig?: string;
  /** Enable/disable the proxy */
  enabled?: boolean;
}

/**
 * Generate a unique proxy host configuration
 * Creates a proxy host with unique domain to avoid conflicts
 * @param overrides - Optional configuration overrides
 * @returns ProxyHostConfig with unique domain
 *
 * @example
 * ```typescript
 * const host = generateProxyHost({ websocketSupport: true });
 * ```
 */
export function generateProxyHost(
  overrides: Partial<ProxyHostConfig> = {}
): ProxyHostConfig {
  const domain = generateDomain('proxy');
  return {
    domain,
    forwardHost: generateIPAddress(),
    forwardPort: generatePort({ min: 3000, max: 9000 }),
    name: `Test Host ${Date.now()}`,
    scheme: 'http',
    websocketSupport: false,
    ...overrides,
  };
}
