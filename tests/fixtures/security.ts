/**
 * Security Test Fixtures
 *
 * Emergency-server credentials and token used by E2E tests.
 */

/**
 * Reads an emergency-server setting from the environment. There are no committed
 * fallbacks: CI generates these values per run, and local runs read them from the
 * git-ignored .env file. A missing value throws with the variable name.
 */
export function requireEmergencyEnv(name: string): string {
  const value = process.env[name];
  if (!value) {
    throw new Error(
      `${name} is not set. CI generates it per run; locally, run the docker-rebuild-e2e skill so it is written to .env.`
    );
  }
  return value;
}

/**
 * Emergency token for E2E tests. Empty when unset; the callers that need it check
 * for that and fail or skip with a clear message.
 */
export const EMERGENCY_TOKEN = process.env.CHARON_EMERGENCY_TOKEN ?? '';

/**
 * Emergency server configuration for E2E tests
 * Port 2020 is the emergency server. Caddy's admin API is a unix socket inside the container.
 * Credentials are read lazily so importing this module never fails.
 */
export const EMERGENCY_SERVER = {
  baseURL: 'http://localhost:2020',
  get username(): string {
    return requireEmergencyEnv('CHARON_EMERGENCY_USERNAME');
  },
  get password(): string {
    return requireEmergencyEnv('CHARON_EMERGENCY_PASSWORD');
  },
};
