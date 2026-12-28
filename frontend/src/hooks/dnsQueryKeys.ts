import type { QueryClient } from '@tanstack/react-query'

/** Query key factory for DNS providers */
export const dnsProviderQueryKeys = {
  all: ['dns-providers'] as const,
  lists: () => [...dnsProviderQueryKeys.all, 'list'] as const,
  list: () => [...dnsProviderQueryKeys.lists()] as const,
  details: () => [...dnsProviderQueryKeys.all, 'detail'] as const,
  detail: (id: string) => [...dnsProviderQueryKeys.details(), id] as const,
  types: () => [...dnsProviderQueryKeys.all, 'types'] as const,
}

/** Query key factory for zone credentials */
export const credentialQueryKeys = {
  all: ['credentials'] as const,
  byProvider: (providerId: string) => [...credentialQueryKeys.all, 'provider', providerId] as const,
  detail: (providerId: string, credentialId: string) =>
    [...credentialQueryKeys.byProvider(providerId), 'detail', credentialId] as const,
}

/**
 * Refreshes a DNS provider and its zone credentials. A save of either applies the proxy config, which can change the
 * provider's `config_issue` and `zone_credential_count` (GitHub #2490, #2497).
 */
export function invalidateDNSProvider(queryClient: QueryClient, providerId: string): void {
  queryClient.invalidateQueries({ queryKey: dnsProviderQueryKeys.list() })
  queryClient.invalidateQueries({ queryKey: dnsProviderQueryKeys.detail(providerId) })
  queryClient.invalidateQueries({ queryKey: credentialQueryKeys.byProvider(providerId) })
}
