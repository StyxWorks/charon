import { QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { getProviderTypes, setProviderTypeEnabled } from '../../api/notificationProviderTypes'
import { providerTypesFixture } from '../../test-utils/notificationProviderTypes'
import { createTestQueryClient } from '../../test-utils/renderWithQueryClient'
import { toast } from '../../utils/toast'
import {
  findProviderType,
  NOTIFICATION_PROVIDER_TYPES_QUERY_KEY,
  useNotificationProviderTypes,
  useSetProviderTypeEnabled,
} from '../useNotificationProviderTypes'

import type { ReactNode } from 'react'

vi.mock('../../api/notificationProviderTypes', () => ({ getProviderTypes: vi.fn(), setProviderTypeEnabled: vi.fn() }))
vi.mock('../../utils/toast', () => ({ toast: { error: vi.fn() } }))

const renderTypesHook = () => {
  const client = createTestQueryClient()
  return renderHook(() => useNotificationProviderTypes(), {
    wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
  })
}

describe('useNotificationProviderTypes', () => {
  beforeEach(() => {
    vi.resetAllMocks()
  })

  it('has no data while loading, then the types', async () => {
    vi.mocked(getProviderTypes).mockResolvedValue(providerTypesFixture)
    const { result } = renderTypesHook()

    expect(result.current.data).toBeUndefined()
    await waitFor(() => expect(result.current.data).toEqual(providerTypesFixture))
  })

  it('keeps data undefined when loading fails', async () => {
    vi.mocked(getProviderTypes).mockRejectedValue(new Error('offline'))
    const { result } = renderTypesHook()

    await waitFor(() => expect(result.current.isError).toBe(true))
    expect(result.current.data).toBeUndefined()
  })
})

describe('useSetProviderTypeEnabled', () => {
  const renderSwitchHook = () => {
    const client = createTestQueryClient()
    const invalidate = vi.spyOn(client, 'invalidateQueries')
    const { result } = renderHook(() => useSetProviderTypeEnabled(), {
      wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
    })
    return { result, invalidate }
  }

  beforeEach(() => {
    vi.resetAllMocks()
  })

  it('switches the type and refreshes the types and the saved providers', async () => {
    vi.mocked(setProviderTypeEnabled).mockResolvedValue({ type: 'matrix', enabled: true })
    const { result, invalidate } = renderSwitchHook()

    await act(() => result.current.mutateAsync({ type: 'matrix', enabled: true }))

    expect(setProviderTypeEnabled).toHaveBeenCalledWith('matrix', true)
    expect(invalidate).toHaveBeenCalledWith({ queryKey: NOTIFICATION_PROVIDER_TYPES_QUERY_KEY })
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['notificationProviders'] })
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('shows the message of a failure and refreshes nothing', async () => {
    vi.mocked(setProviderTypeEnabled).mockRejectedValue(new Error('unknown type'))
    const { result, invalidate } = renderSwitchHook()

    act(() => result.current.mutate({ type: 'matrix', enabled: true }))

    await waitFor(() => expect(toast.error).toHaveBeenCalledWith('unknown type'))
    expect(invalidate).not.toHaveBeenCalled()
  })
})

describe('findProviderType', () => {
  it('ignores case, and finds nothing for an unknown or missing type', () => {
    expect(findProviderType(providerTypesFixture, 'Discord')?.display_name).toBe('Discord')
    expect(findProviderType(providerTypesFixture, 'legacy_sms')).toBeUndefined()
    expect(findProviderType(providerTypesFixture, undefined)).toBeUndefined()
    expect(findProviderType(undefined, 'discord')).toBeUndefined()
  })
})
