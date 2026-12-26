import { describe, it, expect, vi, beforeEach } from 'vitest'

import client from '../client'
import {
  DEDICATED_PROVIDER_META,
  isDedicatedProviderType,
  providerCanRemoveToken,
  providerHasTypedSettings,
  providerTokenLabelKey,
  providerTokenPlaceholderKey,
  providerUrlPlaceholder,
  providerUserEntersToken,
} from '../notificationProviderMeta'
import { createProvider, testProvider } from '../notifications'

vi.mock('../client', () => ({
  default: {
    get: vi.fn(),
    post: vi.fn(),
    put: vi.fn(),
    delete: vi.fn(),
  },
}))

const mockedClient = vi.mocked(client)

const DEDICATED_TYPES = ['apprise', 'email', 'pinglet', 'webpush']
/** Types that have no metadata of their own: drawn from a description, unknown, missing or an object member name. */
const OTHER_TYPES = ['discord', 'gotify', 'matrix', 'unknown', 'toString', '', undefined]

describe('dedicated provider type metadata', () => {
  it('covers exactly the four types with fields of their own', () => {
    expect(Object.keys(DEDICATED_PROVIDER_META).sort()).toEqual(DEDICATED_TYPES)
  })

  it.each(DEDICATED_TYPES)('recognises %s in any case', (type) => {
    expect(isDedicatedProviderType(type)).toBe(true)
    expect(isDedicatedProviderType(type.toUpperCase())).toBe(true)
  })

  it.each(OTHER_TYPES)('says nothing about %s, and never borrows the texts of another type', (type) => {
    expect(isDedicatedProviderType(type)).toBe(false)
    expect(providerUserEntersToken(type)).toBe(false)
    expect(providerHasTypedSettings(type)).toBe(false)
    expect(providerCanRemoveToken(type)).toBe(false)
    expect(providerTokenLabelKey(type)).toBe('')
    expect(providerTokenPlaceholderKey(type)).toBe('')
    expect(providerUrlPlaceholder(type)).toBe('')
  })

  it.each([
    ['apprise', true, true, true],
    ['email', false, false, false],
    ['pinglet', true, true, false],
    ['webpush', false, false, false],
  ])('knows how %s takes its credential and settings', (type, entersToken, typedSettings, removable) => {
    expect(providerUserEntersToken(type)).toBe(entersToken)
    expect(providerHasTypedSettings(type)).toBe(typedSettings)
    expect(providerCanRemoveToken(type)).toBe(removable)
  })

  it('returns the texts of the Pinglet key and the email recipients', () => {
    expect(providerTokenLabelKey('pinglet')).toBe('notificationProviders.pingletApiKey')
    expect(providerTokenPlaceholderKey('pinglet')).toBe('notificationProviders.pingletApiKeyPlaceholder')
    expect(providerUrlPlaceholder('email')).toBe('user@example.com, admin@example.com')
  })
})

describe('provider write sanitizer', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    mockedClient.post.mockResolvedValue({ data: { id: 'p1' } })
  })

  it.each(['email', 'webpush'])('drops any token for %s', async (type) => {
    await createProvider({ name: 'n', type, gotify_token: 'secret', token: 'other' })
    expect(mockedClient.post).toHaveBeenCalledWith('/notifications/providers', { name: 'n', type })
  })

  it('removes an empty token for a token type', async () => {
    await createProvider({ name: 'n', type: 'pinglet', gotify_token: '   ' })
    expect(mockedClient.post).toHaveBeenCalledWith('/notifications/providers', { name: 'n', type: 'pinglet' })
  })

  it('sends the typed pinglet settings and trimmed token for pinglet, and never the display url or generated settings', async () => {
    const pinglet = { namespace: 'acme', topic: 'alerts', base_url: '', priority: 'urgent' as const, level: '' as const }
    await createProvider({
      name: 'n',
      type: 'Pinglet',
      url: 'https://pinglet.dev/acme/alerts',
      gotify_token: ' pinglet_key ',
      pinglet,
      settings: { url: 'x' },
      clear_settings: [],
    })
    expect(mockedClient.post).toHaveBeenCalledWith('/notifications/providers', { name: 'n', type: 'pinglet', token: 'pinglet_key', pinglet })
  })

  it('drops the pinglet settings for every other type', async () => {
    const pinglet = { namespace: 'acme', topic: 'alerts', base_url: '', priority: '' as const, level: '' as const }
    await createProvider({ name: 'n', type: 'email', url: 'admin@example.com', pinglet })
    expect(mockedClient.post).toHaveBeenCalledWith('/notifications/providers', { name: 'n', type: 'email', url: 'admin@example.com' })
  })

  it('removes the pinglet url and token from a test request', async () => {
    const pinglet = { namespace: 'acme', topic: 'alerts', base_url: '', priority: '' as const, level: '' as const }
    await testProvider({ id: 'p1', name: 'n', type: 'pinglet', url: 'https://pinglet.dev/acme/alerts', token: 'pinglet_key', pinglet })
    expect(mockedClient.post).toHaveBeenCalledWith('/notifications/providers/test', { id: 'p1', name: 'n', type: 'pinglet', pinglet })
  })
})
