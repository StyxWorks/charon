import { beforeEach, describe, expect, it, vi } from 'vitest'

import { providerTypesFixture } from '../../test-utils/notificationProviderTypes'
import client from '../client'
import { getProviderTypes, setProviderTypeEnabled } from '../notificationProviderTypes'

vi.mock('../client', () => ({ default: { get: vi.fn(), put: vi.fn() } }))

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

describe('setProviderTypeEnabled', () => {
  beforeEach(() => {
    vi.resetAllMocks()
  })

  it.each([true, false])('sends enabled %s to the endpoint of the type and returns the answer', async (enabled) => {
    vi.mocked(client.put).mockResolvedValue({ data: { type: 'matrix', enabled } })

    await expect(setProviderTypeEnabled('matrix', enabled)).resolves.toEqual({ type: 'matrix', enabled })
    expect(client.put).toHaveBeenCalledWith('/notifications/provider-types/matrix', { enabled })
  })

  it('encodes the type in the path', async () => {
    vi.mocked(client.put).mockResolvedValue({ data: { type: 'a/b', enabled: true } })

    await setProviderTypeEnabled('a/b', true)
    expect(client.put).toHaveBeenCalledWith('/notifications/provider-types/a%2Fb', { enabled: true })
  })

  it('passes a failure on', async () => {
    vi.mocked(client.put).mockRejectedValue(new Error('offline'))
    await expect(setProviderTypeEnabled('matrix', true)).rejects.toThrow('offline')
  })
})
