import { describe, it, expect, vi, beforeEach } from 'vitest'

import client from './client'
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
  provisionWebPush,
  getWebPushVapidPublicKey,
  subscribeWebPush,
  listWebPushSubscriptions,
  unsubscribeWebPush,
} from './notifications'

vi.mock('./client', () => ({
  default: {
    get: vi.fn(),
    post: vi.fn(),
    put: vi.fn(),
    delete: vi.fn(),
  },
}))

const mockedClient = client as unknown as {
  get: ReturnType<typeof vi.fn>
  post: ReturnType<typeof vi.fn>
  put: ReturnType<typeof vi.fn>
  delete: ReturnType<typeof vi.fn>
}

describe('notifications api', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('fetches providers list', async () => {
    mockedClient.get.mockResolvedValue({
      data: [
        {
          id: '1',
          name: 'PagerDuty',
          type: 'webhook',
          url: 'https://hooks.example.com',
          enabled: true,
          notify_proxy_hosts: true,
          notify_remote_servers: false,
          notify_domains: false,
          notify_certs: false,
          notify_uptime: true,
          created_at: '2025-01-01T00:00:00Z',
        },
      ],
    })

    const result = await getProviders()

    expect(mockedClient.get).toHaveBeenCalledWith('/notifications/providers')
    expect(result[0].name).toBe('PagerDuty')
  })

  it('creates, updates, tests, and deletes a provider', async () => {
    mockedClient.post.mockResolvedValue({ data: { id: 'new', name: 'Slack' } })
    mockedClient.put.mockResolvedValue({ data: { id: 'new', name: 'Slack v2' } })

    const created = await createProvider({ name: 'Slack' })
    expect(mockedClient.post).toHaveBeenCalledWith('/notifications/providers', { name: 'Slack' })
    expect(created.id).toBe('new')

    const updated = await updateProvider('new', { enabled: false })
    expect(mockedClient.put).toHaveBeenCalledWith('/notifications/providers/new', { enabled: false })
    expect(updated.name).toBe('Slack v2')

    await testProvider({ id: 'new', name: 'Slack', enabled: true })
    expect(mockedClient.post).toHaveBeenCalledWith('/notifications/providers/test', {
      id: 'new',
      name: 'Slack',
      enabled: true,
    })

    mockedClient.delete.mockResolvedValue({})
    await deleteProvider('new')
    expect(mockedClient.delete).toHaveBeenCalledWith('/notifications/providers/new')
  })

  it('sends a generated type its settings, and never the older url and token fields', async () => {
    mockedClient.post.mockResolvedValue({ data: { id: 'ok' } })
    mockedClient.put.mockResolvedValue({ data: { id: 'ok' } })
    const settings = { base_url: 'https://gotify.example.com', token: 'secret-token' }

    await createProvider({ name: 'Gotify', type: 'Gotify', settings, url: 'https://old.example.com', token: 'old', gotify_token: 'old' })
    expect(mockedClient.post).toHaveBeenCalledWith('/notifications/providers', { name: 'Gotify', type: 'gotify', settings })

    await updateProvider('ok', { type: 'gotify', settings, clear_settings: ['token'], stored_secrets: ['token'], clear_token: true })
    expect(mockedClient.put).toHaveBeenCalledWith('/notifications/providers/ok', { type: 'gotify', settings, clear_settings: ['token'] })
  })

  it('tests a saved provider without sending its settings', async () => {
    mockedClient.post.mockResolvedValue({ data: {} })
    await testProvider({ id: 'ok', type: 'telegram', settings: { chat_id: '1' }, clear_settings: ['bot_token'], stored_secrets: ['bot_token'] })
    expect(mockedClient.post).toHaveBeenCalledWith('/notifications/providers/test', { id: 'ok', type: 'telegram' })
  })

  it('previews with settings but without the list of secrets to remove', async () => {
    mockedClient.post.mockResolvedValue({ data: {} })
    await previewProvider({ id: 'ok', type: 'telegram', settings: { chat_id: '1' }, clear_settings: ['bot_token'] })
    expect(mockedClient.post).toHaveBeenCalledWith('/notifications/providers/preview', { id: 'ok', type: 'telegram', settings: { chat_id: '1' } })
  })

  it('fetches templates and previews provider payloads with data', async () => {
    mockedClient.get.mockResolvedValueOnce({ data: [{ id: 'tpl', name: 'default' }] })
    mockedClient.post.mockResolvedValue({ data: { preview: 'ok' } })

    const templates = await getTemplates()
    expect(mockedClient.get).toHaveBeenCalledWith('/notifications/templates')
    expect(templates[0].id).toBe('tpl')

    const preview = await previewProvider({ id: 'p1', name: 'Provider' }, { foo: 'bar' })
    expect(mockedClient.post).toHaveBeenCalledWith('/notifications/providers/preview', {
      id: 'p1',
      name: 'Provider',
      data: { foo: 'bar' },
    })
    expect(preview).toEqual({ preview: 'ok' })
  })

  it('handles external templates lifecycle and previews', async () => {
    mockedClient.get.mockResolvedValueOnce({ data: [{ id: 'ext', name: 'External' }] })
    mockedClient.post.mockResolvedValueOnce({ data: { id: 'ext', name: 'created' } })
    mockedClient.put.mockResolvedValueOnce({ data: { id: 'ext', name: 'updated' } })
    mockedClient.post.mockResolvedValueOnce({ data: { preview: 'rendered' } })

    const list = await getExternalTemplates()
    expect(mockedClient.get).toHaveBeenCalledWith('/notifications/external-templates')
    expect(list[0].id).toBe('ext')

    const created = await createExternalTemplate({ name: 'External' })
    expect(mockedClient.post).toHaveBeenCalledWith('/notifications/external-templates', { name: 'External' })
    expect(created.name).toBe('created')

    const updated = await updateExternalTemplate('ext', { description: 'desc' })
    expect(mockedClient.put).toHaveBeenCalledWith('/notifications/external-templates/ext', { description: 'desc' })
    expect(updated.name).toBe('updated')

    await deleteExternalTemplate('ext')
    expect(mockedClient.delete).toHaveBeenCalledWith('/notifications/external-templates/ext')

    const preview = await previewExternalTemplate('ext', '<tpl>', { a: 1 })
    expect(mockedClient.post).toHaveBeenCalledWith('/notifications/external-templates/preview', {
      template_id: 'ext',
      template: '<tpl>',
      data: { a: 1 },
    })
    expect(preview).toEqual({ preview: 'rendered' })
  })

  it('provisions the Web Push provider', async () => {
    mockedClient.post.mockResolvedValue({ data: { id: 'wp1', name: 'Web Push', type: 'webpush', enabled: true, has_token: true } })

    const provider = await provisionWebPush({ name: 'Web Push', vapid_subject: 'mailto:admin@example.com' })

    expect(mockedClient.post).toHaveBeenCalledWith('/notifications/providers/webpush/provision', {
      name: 'Web Push',
      vapid_subject: 'mailto:admin@example.com',
    })
    expect(provider.id).toBe('wp1')
  })

  it('fetches the VAPID public key', async () => {
    mockedClient.get.mockResolvedValue({ data: { vapid_public_key: 'abc123' } })

    const result = await getWebPushVapidPublicKey()

    expect(mockedClient.get).toHaveBeenCalledWith('/notifications/providers/webpush/vapid-public-key')
    expect(result.vapid_public_key).toBe('abc123')
  })

  it('subscribes a device for Web Push', async () => {
    mockedClient.post.mockResolvedValue({ data: { id: 'sub1', endpoint: 'https://push.example.com/abc' } })

    const payload = {
      endpoint: 'https://push.example.com/abc',
      keys: { p256dh: 'p256dh-key', auth: 'auth-key' },
      user_agent: 'test-agent',
    }
    const result = await subscribeWebPush(payload)

    expect(mockedClient.post).toHaveBeenCalledWith('/notifications/providers/webpush/subscriptions', payload)
    expect(result).toEqual({ id: 'sub1', endpoint: 'https://push.example.com/abc' })
  })

  it('lists the caller\'s Web Push subscriptions', async () => {
    mockedClient.get.mockResolvedValue({
      data: [{ id: 'sub1', endpoint: 'https://push.example.com/abc', created_at: '2024-01-01T00:00:00Z', last_seen_at: '2024-01-02T00:00:00Z' }],
    })

    const result = await listWebPushSubscriptions()

    expect(mockedClient.get).toHaveBeenCalledWith('/notifications/providers/webpush/subscriptions')
    expect(result).toHaveLength(1)
    expect(result[0].id).toBe('sub1')
  })

  it('unsubscribes a Web Push subscription', async () => {
    mockedClient.delete.mockResolvedValue({})

    await unsubscribeWebPush('sub1')

    expect(mockedClient.delete).toHaveBeenCalledWith('/notifications/providers/webpush/subscriptions/sub1')
  })
})
