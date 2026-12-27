import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, it, expect, vi, beforeEach } from 'vitest'

import { getProviderTypes } from '../../api/notificationProviderTypes'
import * as notificationsApi from '../../api/notifications'
import { providerTypesFixture } from '../../test-utils/notificationProviderTypes'
import { renderWithQueryClient } from '../../test-utils/renderWithQueryClient'
import Notifications from '../Notifications'

import type { NotificationProvider } from '../../api/notifications'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => key,
  }),
}))

vi.mock('../../api/notificationProviderTypes', () => ({
  getProviderTypes: vi.fn(),
}))

vi.mock('../../api/notifications', () => ({
  getProviders: vi.fn(),
  getNotificationNetworkSettings: vi.fn(),
  updateNotificationNetworkSettings: vi.fn(),
  createProvider: vi.fn(),
  updateProvider: vi.fn(),
  deleteProvider: vi.fn(),
  testProvider: vi.fn(),
  getTemplates: vi.fn(),
  previewProvider: vi.fn(),
  getExternalTemplates: vi.fn(),
  previewExternalTemplate: vi.fn(),
  createExternalTemplate: vi.fn(),
  updateExternalTemplate: vi.fn(),
  deleteExternalTemplate: vi.fn(),
  provisionWebPush: vi.fn(),
  getWebPushVapidPublicKey: vi.fn(),
  subscribeWebPush: vi.fn(),
  listWebPushSubscriptions: vi.fn(),
  unsubscribeWebPush: vi.fn(),
}))

vi.mock('../../utils/toast', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
  },
}))

const mockUseAuth = vi.fn()
vi.mock('../../hooks/useAuth', () => ({
  useAuth: () => mockUseAuth(),
}))

const baseProvider = {
  template: 'minimal',
  enabled: true,
  notify_proxy_hosts: true,
  notify_remote_servers: true,
  notify_domains: true,
  notify_certs: true,
  notify_uptime: true,
  notify_security_waf_blocks: false,
  notify_security_acl_denies: false,
  notify_security_rate_limit_hits: false,
  notify_security_crowdsec_decisions: false,
  created_at: '2024-01-01T00:00:00Z',
} satisfies Partial<NotificationProvider>

const storedGotify: NotificationProvider = {
  ...baseProvider,
  id: 'provider-gotify',
  name: 'Gotify Alerts',
  type: 'gotify',
  settings: { base_url: 'https://gotify.example.com' },
  stored_secrets: ['token'],
  has_token: true,
}

const storedNtfy: NotificationProvider = {
  ...baseProvider,
  id: 'provider-ntfy',
  name: 'Ntfy Alerts',
  type: 'ntfy',
  settings: {},
  stored_secrets: ['url', 'token'],
  has_token: true,
}

const unstoredGotify: NotificationProvider = {
  ...baseProvider,
  id: 'provider-gotify-empty',
  name: 'Gotify Empty',
  type: 'gotify',
  settings: { base_url: 'https://gotify.example.com' },
  has_token: false,
}

const storedApprise: NotificationProvider = {
  ...baseProvider,
  id: 'provider-apprise',
  name: 'Apprise Alerts',
  type: 'apprise',
  has_token: true,
  apprise: {
    base_url: 'https://apprise.example.com',
    config_key: 'team',
    tag: 'ops',
    notify_type: 'warning',
    format: 'markdown',
  },
}

const setupMocks = (providers: NotificationProvider[] = []) => {
  vi.mocked(getProviderTypes).mockResolvedValue(providerTypesFixture)
  vi.mocked(notificationsApi.getProviders).mockResolvedValue(providers)
  vi.mocked(notificationsApi.getTemplates).mockResolvedValue([])
  vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([])
  vi.mocked(notificationsApi.createProvider).mockResolvedValue(storedGotify)
  vi.mocked(notificationsApi.updateProvider).mockResolvedValue(storedGotify)
  vi.mocked(notificationsApi.listWebPushSubscriptions).mockResolvedValue([])
  mockUseAuth.mockReturnValue({ user: { id: 'u1', username: 'admin', role: 'admin' } })
}

const openEdit = async (user: ReturnType<typeof userEvent.setup>, providerId: string) => {
  const row = await screen.findByTestId(`provider-row-${providerId}`)
  await user.click(within(row).getByRole('button', { name: 'common.edit' }))
}

const lastUpdatePayload = () => {
  const calls = vi.mocked(notificationsApi.updateProvider).mock.calls
  expect(calls).toHaveLength(1)
  return calls[0][1]
}

let user: ReturnType<typeof userEvent.setup>

describe('Notifications page: removing a saved Gotify or ntfy token', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    setupMocks()
    user = userEvent.setup({ delay: null })
  })

  it.each([
    ['gotify', storedGotify],
    ['ntfy', storedNtfy],
  ])('shows the remove-token checkbox for a stored %s token', async (_type, provider) => {
    setupMocks([provider])
    renderWithQueryClient(<Notifications />)
    await openEdit(user, provider.id)

    const checkbox = await screen.findByTestId('provider-setting-token-clear')
    expect(checkbox).toBeInTheDocument()
    expect(checkbox).not.toBeChecked()
    expect(screen.getByText('notificationProviders.settingClear')).toBeInTheDocument()
  })

  it('hides the remove-token checkbox when no token is stored', async () => {
    setupMocks([unstoredGotify])
    renderWithQueryClient(<Notifications />)
    await openEdit(user, unstoredGotify.id)

    await screen.findByTestId('provider-setting-token')
    expect(screen.queryByTestId('provider-setting-token-clear')).not.toBeInTheDocument()
  })

  it('hides the remove-token checkbox on create', async () => {
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.selectOptions(screen.getByTestId('provider-type'), 'gotify')

    expect(screen.queryByTestId('provider-setting-token-clear')).not.toBeInTheDocument()
  })

  it('disables the token input while the remove-token checkbox is ticked', async () => {
    setupMocks([storedGotify])
    renderWithQueryClient(<Notifications />)
    await openEdit(user, storedGotify.id)

    const tokenInput = await screen.findByTestId('provider-setting-token')
    expect(tokenInput).not.toBeDisabled()

    await user.click(screen.getByTestId('provider-setting-token-clear'))

    expect(screen.getByTestId('provider-setting-token-clear')).toBeChecked()
    expect(tokenInput).toBeDisabled()
  })

  it.each([
    ['gotify', storedGotify, { base_url: 'https://gotify.example.com' }],
    ['ntfy', storedNtfy, {}],
  ])('asks the server to remove the saved %s token and sends no token', async (_type, provider, settings) => {
    setupMocks([provider])
    renderWithQueryClient(<Notifications />)
    await openEdit(user, provider.id)

    await user.click(await screen.findByTestId('provider-setting-token-clear'))
    await user.click(screen.getByTestId('provider-save-btn'))

    await waitFor(() => expect(notificationsApi.updateProvider).toHaveBeenCalledTimes(1))
    const payload = lastUpdatePayload()
    expect(payload.clear_settings).toEqual(['token'])
    expect(payload.settings).toEqual(settings)
    for (const key of ['clear_token', 'token', 'gotify_token', 'url', 'apprise', 'cleared_settings']) {
      expect(payload).not.toHaveProperty(key)
    }
  })

  it('sends the typed token and removes nothing when the box is not ticked', async () => {
    setupMocks([storedGotify])
    renderWithQueryClient(<Notifications />)
    await openEdit(user, storedGotify.id)

    await user.type(await screen.findByTestId('provider-setting-token'), 'new-token')
    await user.click(screen.getByTestId('provider-save-btn'))

    await waitFor(() => expect(notificationsApi.updateProvider).toHaveBeenCalledTimes(1))
    const payload = lastUpdatePayload()
    expect(payload.clear_settings).toEqual([])
    expect(payload.settings).toMatchObject({ token: 'new-token' })
  })

  it('clears the remove-token choice when opening another provider', async () => {
    setupMocks([storedGotify, storedNtfy])
    renderWithQueryClient(<Notifications />)
    await openEdit(user, storedGotify.id)

    await user.click(await screen.findByTestId('provider-setting-token-clear'))
    expect(screen.getByTestId('provider-setting-token-clear')).toBeChecked()

    await user.click(screen.getByRole('button', { name: 'common.cancel' }))
    await openEdit(user, storedNtfy.id)

    expect(await screen.findByTestId('provider-setting-token-clear')).not.toBeChecked()
    expect(screen.getByTestId('provider-setting-token')).not.toBeDisabled()
  })

  it('sends clear_token for a stored Apprise provider through the shared field', async () => {
    setupMocks([storedApprise])
    renderWithQueryClient(<Notifications />)
    await openEdit(user, storedApprise.id)

    await user.click(await screen.findByTestId('provider-apprise-auth-clear'))
    await user.click(screen.getByTestId('provider-save-btn'))

    await waitFor(() => expect(notificationsApi.updateProvider).toHaveBeenCalledTimes(1))
    const payload = lastUpdatePayload()
    expect(payload.clear_token).toBe(true)
    expect(payload).not.toHaveProperty('token')
    expect(payload.apprise).not.toHaveProperty('clear_basic_auth')
  })
})
