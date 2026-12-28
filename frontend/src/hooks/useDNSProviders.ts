import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

import {
  getDNSProviders,
  getDNSProvider,
  getDNSProviderTypes,
  createDNSProvider,
  updateDNSProvider,
  deleteDNSProvider,
  testDNSProvider,
  testDNSProviderCredentials,
  type DNSProvider,
  type DNSProviderRequest,
  type DNSProviderTypeInfo,
  type DNSProviderField,
  type DNSTestResult,
  type UpdateDNSProviderRequest,
} from '../api/dnsProviders'
import { dnsProviderQueryKeys, invalidateDNSProvider } from './dnsQueryKeys'

/**
 * Hook for fetching all DNS providers.
 * @returns Query result with providers array
 */
export function useDNSProviders() {
  return useQuery({
    queryKey: dnsProviderQueryKeys.list(),
    queryFn: getDNSProviders,
  })
}

/**
 * Hook for fetching a single DNS provider.
 * @param id - DNS provider UUID
 * @returns Query result with provider data
 */
export function useDNSProvider(id: string) {
  return useQuery({
    queryKey: dnsProviderQueryKeys.detail(id),
    queryFn: () => getDNSProvider(id),
    enabled: !!id,
  })
}

/**
 * Hook for fetching supported DNS provider types.
 * @returns Query result with provider types array
 */
export function useDNSProviderTypes() {
  return useQuery({
    queryKey: dnsProviderQueryKeys.types(),
    queryFn: getDNSProviderTypes,
    staleTime: 1000 * 60 * 60, // 1 hour - types rarely change
  })
}

/**
 * Hook providing DNS provider mutation operations.
 * @returns Object with mutation functions for create, update, delete, and test
 */
export function useDNSProviderMutations() {
  const queryClient = useQueryClient()

  const createMutation = useMutation({
    mutationFn: (data: DNSProviderRequest) => createDNSProvider(data),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: dnsProviderQueryKeys.list() })
    },
  })

  const updateMutation = useMutation({
    mutationFn: ({ id, data }: { id: string; data: UpdateDNSProviderRequest }) =>
      updateDNSProvider(id, data),
    onSuccess: (updated, { id }) => {
      // The server can store other values than those sent (GitHub #2497). Show its answer until the refetch is done.
      queryClient.setQueryData<DNSProvider[]>(dnsProviderQueryKeys.list(), (providers) =>
        providers?.map((provider) => (provider.uuid === id ? updated : provider))
      )
      invalidateDNSProvider(queryClient, id)
    },
  })

  const deleteMutation = useMutation({
    mutationFn: (id: string) => deleteDNSProvider(id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: dnsProviderQueryKeys.list() })
    },
  })

  const testMutation = useMutation({
    mutationFn: (id: string) => testDNSProvider(id),
  })

  const testCredentialsMutation = useMutation({
    mutationFn: (data: DNSProviderRequest) => testDNSProviderCredentials(data),
  })

  return {
    createMutation,
    updateMutation,
    deleteMutation,
    testMutation,
    testCredentialsMutation,
  }
}

export type {
  DNSProvider,
  DNSProviderRequest,
  DNSProviderTypeInfo,
  DNSProviderField,
  DNSTestResult,
  UpdateDNSProviderRequest,
}
