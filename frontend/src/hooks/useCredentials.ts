import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

import {
  getCredentials,
  getCredential,
  createCredential,
  updateCredential,
  deleteCredential,
  testCredential,
  enableMultiCredentials,
  type DNSProviderCredential,
  type CredentialRequest,
  type CredentialTestResult,
} from '../api/credentials'
import { credentialQueryKeys, invalidateDNSProvider } from './dnsQueryKeys'

/**
 * Hook for fetching all credentials for a DNS provider.
 * @param providerId - DNS provider UUID
 * @returns Query result with credentials array
 */
export function useCredentials(providerId: string) {
  return useQuery({
    queryKey: credentialQueryKeys.byProvider(providerId),
    queryFn: () => getCredentials(providerId),
    enabled: !!providerId,
  })
}

/**
 * Hook for fetching a single credential.
 * @param providerId - DNS provider UUID
 * @param credentialId - Credential UUID
 * @returns Query result with credential data
 */
export function useCredential(providerId: string, credentialId: string) {
  return useQuery({
    queryKey: credentialQueryKeys.detail(providerId, credentialId),
    queryFn: () => getCredential(providerId, credentialId),
    enabled: !!providerId && !!credentialId,
  })
}

/**
 * Hook for creating a new credential.
 * @returns Mutation function for creating credentials
 */
export function useCreateCredential() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: ({ providerId, data }: { providerId: string; data: CredentialRequest }) =>
      createCredential(providerId, data),
    onSuccess: (_, { providerId }) => invalidateDNSProvider(queryClient, providerId),
  })
}

/**
 * Hook for updating an existing credential.
 * @returns Mutation function for updating credentials
 */
export function useUpdateCredential() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: ({
      providerId,
      credentialId,
      data,
    }: {
      providerId: string
      credentialId: string
      data: CredentialRequest
    }) => updateCredential(providerId, credentialId, data),
    onSuccess: (_, { providerId }) => invalidateDNSProvider(queryClient, providerId),
  })
}

/**
 * Hook for deleting a credential.
 * @returns Mutation function for deleting credentials
 */
export function useDeleteCredential() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: ({ providerId, credentialId }: { providerId: string; credentialId: string }) =>
      deleteCredential(providerId, credentialId),
    onSuccess: (_, { providerId }) => invalidateDNSProvider(queryClient, providerId),
  })
}

/**
 * Hook for testing a credential.
 * @returns Mutation function for testing credentials
 */
export function useTestCredential() {
  return useMutation({
    mutationFn: ({ providerId, credentialId }: { providerId: string; credentialId: string }) =>
      testCredential(providerId, credentialId),
  })
}

/**
 * Hook for enabling multi-credential mode.
 * @returns Mutation function for enabling multi-credential mode
 */
export function useEnableMultiCredentials() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: (providerId: string) => enableMultiCredentials(providerId),
    onSuccess: (_, providerId) => invalidateDNSProvider(queryClient, providerId),
  })
}

export type {
  DNSProviderCredential,
  CredentialRequest,
  CredentialTestResult,
}
