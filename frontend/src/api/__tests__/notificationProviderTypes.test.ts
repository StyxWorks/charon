import { beforeEach, describe, expect, it, vi } from 'vitest'

import { providerTypesFixture } from '../../test-utils/notificationProviderTypes'
import client from '../client'
import { getProviderTypes } from '../notificationProviderTypes'

vi.mock('../client', () => ({ default: { get: vi.fn() } }))

describe('getProviderTypes', () => {
  beforeEach(() => {
    vi.resetAllMocks()
  })

  it('returns the types from the envelope of the endpoint', async () => {
    vi.mocked(client.get).mockResolvedValue({ data: { types: providerTypesFixture } })

    await expect(getProviderTypes()).resolves.toBe(providerTypesFixture)
    expect(client.get).toHaveBeenCalledWith('/notifications/provider-types')
  })

  it('passes a failure on', async () => {
    vi.mocked(client.get).mockRejectedValue(new Error('offline'))
    await expect(getProviderTypes()).rejects.toThrow('offline')
  })
})
