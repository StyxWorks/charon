import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import * as notificationsApi from '../../api/notifications'
import { toast } from '../../utils/toast'
import { useNotificationNetworkSettings, useUpdateNotificationNetworkSettings } from '../useNotificationNetworkSettings'

import type { ReactNode } from 'react'

vi.mock('../../api/notifications', () => ({
  getNotificationNetworkSettings: vi.fn(),
  updateNotificationNetworkSettings: vi.fn(),
}))

vi.mock('../../utils/toast', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

const createWrapper = (queryClient: QueryClient) =>
  function Wrapper({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  }

const newClient = () =>
  new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })

describe('useNotificationNetworkSettings', () => {
  beforeEach(() => {
    vi.resetAllMocks()
  })

  it('loads the stored setting', async () => {
    vi.mocked(notificationsApi.getNotificationNetworkSettings).mockResolvedValue({ allow_private_destinations: true })

    const { result } = renderHook(() => useNotificationNetworkSettings(), { wrapper: createWrapper(newClient()) })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(result.current.data).toEqual({ allow_private_destinations: true })
    expect(notificationsApi.getNotificationNetworkSettings).toHaveBeenCalledTimes(1)
  })

  it('surfaces a query failure as an error state', async () => {
    vi.mocked(notificationsApi.getNotificationNetworkSettings).mockRejectedValue(new Error('boom'))

    const { result } = renderHook(() => useNotificationNetworkSettings(), { wrapper: createWrapper(newClient()) })

    await waitFor(() => expect(result.current.isError).toBe(true))
  })
})

describe('useUpdateNotificationNetworkSettings', () => {
  beforeEach(() => {
    vi.resetAllMocks()
  })

  it('sends the new value, refreshes the cached setting and shows a success toast', async () => {
    const queryClient = newClient()
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries')
    vi.mocked(notificationsApi.updateNotificationNetworkSettings).mockResolvedValue({ allow_private_destinations: true })

    const { result } = renderHook(() => useUpdateNotificationNetworkSettings(), { wrapper: createWrapper(queryClient) })

    await act(async () => {
      await result.current.mutateAsync({ allow_private_destinations: true })
    })

    expect(notificationsApi.updateNotificationNetworkSettings).toHaveBeenCalledWith({ allow_private_destinations: true })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['notificationNetworkSettings'] })
    expect(toast.success).toHaveBeenCalledWith('notificationProviders.privateNetwork.saved')
  })

  it('shows the error message and does not invalidate when the write fails', async () => {
    const queryClient = newClient()
    const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries')
    vi.mocked(notificationsApi.updateNotificationNetworkSettings).mockRejectedValue(new Error('Forbidden'))

    const { result } = renderHook(() => useUpdateNotificationNetworkSettings(), { wrapper: createWrapper(queryClient) })

    await act(async () => {
      await result.current.mutateAsync({ allow_private_destinations: true }).catch(() => undefined)
    })

    await waitFor(() => expect(toast.error).toHaveBeenCalledWith('Forbidden'))
    expect(invalidateSpy).not.toHaveBeenCalled()
  })
})
