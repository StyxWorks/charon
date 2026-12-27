import client from './client'

/** Supported DNS provider types */
export type DNSProviderType =
  | 'cloudflare'
  | 'route53'
  | 'digitalocean'
  | 'googleclouddns'
  | 'namecheap'
  | 'godaddy'
  | 'azure'
  | 'hetzner'
  | 'vultr'
  | 'dnsimple'
  | 'tencentcloud'
  // Custom plugin types
  | 'manual'
  | 'webhook'
  | 'rfc2136'
  | 'script'

/** Represents a configured DNS provider */
export interface DNSProvider {
  uuid: string
  name: string
  provider_type: DNSProviderType
  enabled: boolean
  is_default: boolean
  /** Zone credentials are used instead of the provider's own credentials. */
  use_multi_credentials: boolean
  has_credentials: boolean
  /** Stored zone credentials, enabled or not, whether or not the mode is on. */
  zone_credential_count: number
  propagation_timeout: number
  last_used_at?: string
  success_count: number
  failure_count: number
  /** Result of the last test. */
  last_error?: string
  /** Why the running proxy config leaves the provider out, fully or in part. */
  config_issue?: string
  created_at: string
  updated_at: string
}

/** Request payload for creating DNS providers and testing their credentials */
export interface DNSProviderRequest {
  name: string
  provider_type: DNSProviderType
  credentials: Record<string, string>
  /** Seconds, 30 to 600. 0 selects the recommended value. */
  propagation_timeout?: number
  is_default?: boolean
}

/** Request payload for updating DNS providers. A missing field keeps its stored value. */
export interface UpdateDNSProviderRequest extends Partial<Omit<DNSProviderRequest, 'provider_type'>> {
  /** Only turns multi-credential mode off. `enableMultiCredentials` turns it on. */
  use_multi_credentials?: false
}

/** DNS provider test result */
export interface DNSTestResult {
  success: boolean
  message?: string
  error?: string
  code?: string
  propagation_time_ms?: number
}

/** Field definition for DNS provider credentials */
export interface DNSProviderField {
  name: string
  label: string
  type: 'text' | 'password' | 'textarea' | 'select'
  required: boolean
  default?: string
  hint?: string
  placeholder?: string
  options?: Array<{
    value: string
    label: string
  }>
}

/** DNS provider type information with field definitions */
export interface DNSProviderTypeInfo {
  type: DNSProviderType
  name: string
  description?: string
  documentation_url?: string
  is_built_in?: boolean
  /** False for types that cannot answer a certificate challenge on their own. */
  supports_automatic_certificates: boolean
  fields: DNSProviderField[]
}

/** Response for list endpoint */
interface ListDNSProvidersResponse {
  providers: DNSProvider[]
  total: number
}

/** Response for types endpoint */
interface DNSProviderTypesResponse {
  types: DNSProviderTypeInfo[]
}

/**
 * Fetches all configured DNS providers.
 * @returns Promise resolving to array of DNS providers
 * @throws {AxiosError} If the request fails
 */
export async function getDNSProviders(): Promise<DNSProvider[]> {
  const response = await client.get<ListDNSProvidersResponse>('/dns-providers')
  return response.data.providers
}

/**
 * Fetches a single DNS provider by UUID.
 * @param id - The DNS provider UUID
 * @returns Promise resolving to the DNS provider
 * @throws {AxiosError} If not found or request fails
 */
export async function getDNSProvider(id: string): Promise<DNSProvider> {
  const response = await client.get<DNSProvider>(`/dns-providers/${id}`)
  return response.data
}

/**
 * Creates a new DNS provider.
 * @param data - DNS provider configuration
 * @returns Promise resolving to the created provider
 * @throws {AxiosError} If validation fails or request fails
 */
export async function createDNSProvider(data: DNSProviderRequest): Promise<DNSProvider> {
  const response = await client.post<DNSProvider>('/dns-providers', data)
  return response.data
}

/**
 * Updates an existing DNS provider.
 * @param id - The DNS provider UUID
 * @param data - Updated configuration
 * @returns Promise resolving to the updated provider
 * @throws {AxiosError} If not found, validation fails, or request fails
 */
export async function updateDNSProvider(id: string, data: UpdateDNSProviderRequest): Promise<DNSProvider> {
  const response = await client.put<DNSProvider>(`/dns-providers/${id}`, data)
  return response.data
}

/**
 * Deletes a DNS provider.
 * @param id - The DNS provider UUID
 * @throws {AxiosError} If not found or in use by proxy hosts
 */
export async function deleteDNSProvider(id: string): Promise<void> {
  await client.delete(`/dns-providers/${id}`)
}

/**
 * Tests connectivity of a saved DNS provider.
 * @param id - The DNS provider UUID
 * @returns Promise resolving to test result
 * @throws {AxiosError} If not found or request fails
 */
export async function testDNSProvider(id: string): Promise<DNSTestResult> {
  const response = await client.post<DNSTestResult>(`/dns-providers/${id}/test`)
  return response.data
}

/**
 * Tests DNS provider credentials before saving.
 * @param data - Provider configuration to test
 * @returns Promise resolving to test result
 * @throws {AxiosError} If validation fails or request fails
 */
export async function testDNSProviderCredentials(data: DNSProviderRequest): Promise<DNSTestResult> {
  const response = await client.post<DNSTestResult>('/dns-providers/test', data)
  return response.data
}

/**
 * Fetches supported DNS provider types with field definitions.
 * @returns Promise resolving to array of provider type info
 * @throws {AxiosError} If request fails
 */
export async function getDNSProviderTypes(): Promise<DNSProviderTypeInfo[]> {
  const response = await client.get<DNSProviderTypesResponse>('/dns-providers/types')
  return response.data.types
}
