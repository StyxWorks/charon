import { AxiosError, AxiosHeaders } from 'axios'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import client from '../client'
import { encryptionErrorCode, getMatrixEncryption, resetMatrixEncryptionUser, setUpMatrixEncryption } from '../matrixEncryption'
import { createProvider, previewProvider, testProvider } from '../notifications'

vi.mock('../client', () => ({ default: { get: vi.fn(), post: vi.fn() } }))

const encryption = { enabled: true, allowed_users: ['@a:x.org'], on_failure: 'notice' as const }
const slow = { timeout: 75_000 }

describe('matrix encryption API', () => {
  beforeEach(() => {
    vi.mocked(client.get).mockReset().mockResolvedValue({ data: 'view' })
    vi.mocked(client.post).mockReset().mockResolvedValue({ data: 'view' })
  })

  it('reads the status', async () => {
    await expect(getMatrixEncryption('p 1')).resolves.toBe('view')
    expect(client.get).toHaveBeenCalledWith('/notifications/providers/p%201/encryption')
  })

  it('sets up and trusts again with the long timeout', async () => {
    await setUpMatrixEncryption('p1', { recovery_key: 'k', start_over: false })
    expect(client.post).toHaveBeenCalledWith('/notifications/providers/p1/encryption/setup', { recovery_key: 'k', start_over: false }, slow)

    await resetMatrixEncryptionUser('p1', '@a:x.org')
    expect(client.post).toHaveBeenCalledWith('/notifications/providers/p1/encryption/reset-user', { user_id: '@a:x.org' }, slow)
  })

  it('reads the error code of a refusal', () => {
    const config = { headers: new AxiosHeaders() }
    const error = new AxiosError('x', '409', config, null, { data: { code: 'E2EE_CONFLICT' }, status: 409, statusText: '', headers: {}, config })
    expect(encryptionErrorCode(error)).toBe('E2EE_CONFLICT')
    expect(encryptionErrorCode(new Error('x'))).toBeUndefined()
  })

  it('sends encryption for Matrix only', async () => {
    await createProvider({ type: 'matrix', encryption })
    expect(vi.mocked(client.post).mock.calls[0][1]).toMatchObject({ encryption })

    await createProvider({ type: 'ntfy', encryption })
    expect(vi.mocked(client.post).mock.calls[1][1]).not.toHaveProperty('encryption')
  })

  it('gives only a Matrix test the long timeout, and leaves encryption out of a preview', async () => {
    await testProvider({ id: 'p1', type: 'matrix' })
    expect(vi.mocked(client.post).mock.calls[0][2]).toEqual(slow)

    await testProvider({ id: 'p2', type: 'ntfy' })
    expect(vi.mocked(client.post).mock.calls[1]).toHaveLength(2)

    await previewProvider({ type: 'matrix', encryption })
    expect(vi.mocked(client.post).mock.calls[2][1]).not.toHaveProperty('encryption')
  })
})
