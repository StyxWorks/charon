import { describe, it, expect, vi, beforeEach } from 'vitest'

import client from '../client'
import {
  getProviders,
  createProvider,
  updateProvider,
  deleteProvider,
  testProvider,
  getTemplates,
  previewProvider,
  getExternalTemplates,
  createExternalTemplate,
  updateExternalTemplate,
  deleteExternalTemplate,
  previewExternalTemplate,
  getNotificationNetworkSettings,
  updateNotificationNetworkSettings,
} from '../notifications'

vi.mock('../client', () => ({
  default: {
    get: vi.fn(),
    post: vi.fn(),
    put: vi.fn(),
    delete: vi.fn(),
  },
}))

describe('notifications api', () => {
  beforeEach(() => {
    vi.resetAllMocks()
  })

  it('crud for providers uses correct endpoints', async () => {
    vi.mocked(client.get).mockResolvedValue({ data: [{ id: '1', name: 'discord', type: 'discord', url: 'http://', enabled: true } as never] })
    vi.mocked(client.post).mockResolvedValue({ data: { id: '2' } })
    vi.mocked(client.put).mockResolvedValue({ data: { id: '2', name: 'updated' } })

    const providers = await getProviders()
    expect(providers[0].id).toBe('1')
    expect(client.get).toHaveBeenCalledWith('/notifications/providers')

    await createProvider({ name: 'x', type: 'discord' })
    expect(client.post).toHaveBeenCalledWith('/notifications/providers', { name: 'x', type: 'discord' })

    await updateProvider('2', { name: 'updated', type: 'discord' })
    expect(client.put).toHaveBeenCalledWith('/notifications/providers/2', { name: 'updated', type: 'discord' })

    await deleteProvider('2')
    expect(client.delete).toHaveBeenCalledWith('/notifications/providers/2')

    await testProvider({ id: '2', name: 'test', type: 'discord' })
    expect(client.post).toHaveBeenCalledWith('/notifications/providers/test', { id: '2', name: 'test', type: 'discord' })

    await expect(createProvider({ name: 'x', type: 'pagerduty' })).rejects.toThrow('Unsupported notification provider type: pagerduty')
    await expect(updateProvider('2', { name: 'updated', type: 'generic' })).rejects.toThrow('Unsupported notification provider type: generic')
    await testProvider({ id: '2', name: 'test', type: 'telegram' })
    expect(client.post).toHaveBeenCalledWith('/notifications/providers/test', { id: '2', name: 'test', type: 'telegram' })
  })

  it('templates and previews use merged payloads', async () => {
    vi.mocked(client.get).mockResolvedValueOnce({ data: [{ id: 't1', name: 'default' }] })
    const templates = await getTemplates()
    expect(templates[0].name).toBe('default')
    expect(client.get).toHaveBeenCalledWith('/notifications/templates')

    vi.mocked(client.post).mockResolvedValueOnce({ data: { preview: 'ok' } })
    const preview = await previewProvider({ name: 'provider', type: 'discord' }, { user: 'alice' })
    expect(preview).toEqual({ preview: 'ok' })
    expect(client.post).toHaveBeenCalledWith('/notifications/providers/preview', { name: 'provider', type: 'discord', data: { user: 'alice' } })

    vi.mocked(client.post).mockResolvedValueOnce({ data: { preview: 'webhook-ok' } })
    const webhookPreview = await previewProvider({ name: 'provider', type: 'webhook' }, { user: 'alice' })
    expect(webhookPreview).toEqual({ preview: 'webhook-ok' })
    expect(client.post).toHaveBeenCalledWith('/notifications/providers/preview', { name: 'provider', type: 'webhook', data: { user: 'alice' } })
  })

  it('external template endpoints shape payloads', async () => {
    vi.mocked(client.get).mockResolvedValueOnce({ data: [{ id: 'ext', name: 'External' }] })
    const external = await getExternalTemplates()
    expect(external[0].id).toBe('ext')
    expect(client.get).toHaveBeenCalledWith('/notifications/external-templates')

    vi.mocked(client.post).mockResolvedValueOnce({ data: { id: 'ext2' } })
    await createExternalTemplate({ name: 'n' })
    expect(client.post).toHaveBeenCalledWith('/notifications/external-templates', { name: 'n' })

    vi.mocked(client.put).mockResolvedValueOnce({ data: { id: 'ext', name: 'updated' } })
    await updateExternalTemplate('ext', { name: 'updated' })
    expect(client.put).toHaveBeenCalledWith('/notifications/external-templates/ext', { name: 'updated' })

    await deleteExternalTemplate('ext')
    expect(client.delete).toHaveBeenCalledWith('/notifications/external-templates/ext')

    vi.mocked(client.post).mockResolvedValueOnce({ data: { id: 'ext2' } })
    const result = await previewExternalTemplate('ext', 'tpl', { id: 1 })
    expect(result).toEqual({ id: 'ext2' })
    expect(client.post).toHaveBeenCalledWith('/notifications/external-templates/preview', { template_id: 'ext', template: 'tpl', data: { id: 1 } })
  })
})

describe('notification network settings api', () => {
  beforeEach(() => {
    vi.resetAllMocks()
  })

  it('reads the setting from the typed network endpoint', async () => {
    vi.mocked(client.get).mockResolvedValue({ data: { allow_private_destinations: true } })

    await expect(getNotificationNetworkSettings()).resolves.toEqual({ allow_private_destinations: true })
    expect(client.get).toHaveBeenCalledWith('/notifications/settings/network')
  })

  it('writes the setting to the typed network endpoint and returns the stored value', async () => {
    vi.mocked(client.put).mockResolvedValue({ data: { allow_private_destinations: false } })

    await expect(updateNotificationNetworkSettings({ allow_private_destinations: false })).resolves.toEqual({ allow_private_destinations: false })
    expect(client.put).toHaveBeenCalledWith('/notifications/settings/network', { allow_private_destinations: false })
  })

  it('propagates a refused write', async () => {
    vi.mocked(client.put).mockRejectedValue(new Error('forbidden'))

    await expect(updateNotificationNetworkSettings({ allow_private_destinations: true })).rejects.toThrow('forbidden')
  })
})

describe('provider write sanitizer for apprise', () => {
  const apprise = { base_url: 'https://apprise.example.com', config_key: 'team', tag: '', notify_type: '' as const, format: '' as const }

  beforeEach(() => {
    vi.resetAllMocks()
  })

  it('keeps the apprise settings and token, and drops the url, for apprise', async () => {
    vi.mocked(client.post).mockResolvedValue({ data: {} })
    await createProvider({ name: 'n', type: 'apprise', url: 'https://apprise.example.com', token: 'user:pass', apprise })
    expect(client.post).toHaveBeenCalledWith('/notifications/providers', { name: 'n', type: 'apprise', token: 'user:pass', apprise })
  })

  it('drops the apprise settings for every other type', async () => {
    vi.mocked(client.post).mockResolvedValue({ data: {} })
    await createProvider({ name: 'n', type: 'discord', url: 'https://discord.com/api/webhooks/x', apprise })
    expect(client.post).toHaveBeenCalledWith('/notifications/providers', { name: 'n', type: 'discord', url: 'https://discord.com/api/webhooks/x' })
  })

  it('sends the apprise settings without a token when none is entered', async () => {
    vi.mocked(client.put).mockResolvedValue({ data: {} })
    await updateProvider('p1', { name: 'n', type: 'apprise', token: '', apprise })
    expect(client.put).toHaveBeenCalledWith('/notifications/providers/p1', { name: 'n', type: 'apprise', apprise })
  })

  it('removes the apprise url and token from a test request', async () => {
    vi.mocked(client.post).mockResolvedValue({ data: {} })
    await testProvider({ id: 'p1', name: 'n', type: 'apprise', url: 'https://apprise.example.com', apprise })
    expect(client.post).toHaveBeenCalledWith('/notifications/providers/test', { id: 'p1', name: 'n', type: 'apprise', apprise })
  })
})
