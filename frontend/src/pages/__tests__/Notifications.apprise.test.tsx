import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, it, expect, vi, beforeEach } from 'vitest'

import { getProviderTypes } from '../../api/notificationProviderTypes'
import * as notificationsApi from '../../api/notifications'
import enTranslation from '../../locales/en/translation.json'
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

const storedApprise: NotificationProvider = {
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
}

const setupMocks = (providers: NotificationProvider[] = []) => {
  vi.mocked(getProviderTypes).mockResolvedValue(providerTypesFixture)
  vi.mocked(notificationsApi.getProviders).mockResolvedValue(providers)
  vi.mocked(notificationsApi.getTemplates).mockResolvedValue([])
  vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([])
  vi.mocked(notificationsApi.createProvider).mockResolvedValue(storedApprise)
  vi.mocked(notificationsApi.updateProvider).mockResolvedValue(storedApprise)
  vi.mocked(notificationsApi.previewProvider).mockResolvedValue({ rendered: '{"body":"x"}' })
  vi.mocked(notificationsApi.listWebPushSubscriptions).mockResolvedValue([])
  mockUseAuth.mockReturnValue({ user: { id: 'u1', username: 'admin', role: 'admin' } })
}

const fillCreateForm = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.click(await screen.findByTestId('add-provider-btn'))
  await user.type(screen.getByTestId('provider-name'), 'Apprise Alerts')
  await user.selectOptions(screen.getByTestId('provider-type'), 'apprise')
  await user.type(screen.getByTestId('provider-apprise-base-url'), 'https://apprise.example.com')
  await user.type(screen.getByTestId('provider-apprise-config-key'), 'team')
}

const openEditForStoredApprise = async (user: ReturnType<typeof userEvent.setup>) => {
  const row = await screen.findByTestId('provider-row-provider-apprise')
  await user.click(within(row).getByRole('button', { name: 'common.edit' }))
}

let user: ReturnType<typeof userEvent.setup>

describe('Notifications page with an Apprise provider', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    setupMocks()
    user = userEvent.setup({ delay: null })
  })

  it('offers Apprise in the type select and hides the generic URL and token fields for it', async () => {
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    const typeSelect = screen.getByTestId('provider-type') as HTMLSelectElement
    expect(Array.from(typeSelect.options).map((option) => option.value)).toContain('apprise')

    await user.selectOptions(typeSelect, 'apprise')
    expect(screen.queryByTestId('provider-url')).not.toBeInTheDocument()
    expect(screen.queryByTestId('provider-gotify-token')).not.toBeInTheDocument()
    expect(screen.getByTestId('provider-apprise-base-url')).toBeInTheDocument()
    expect(screen.getByTestId('provider-config')).toBeInTheDocument()
  })

  it('switches the template presets to the Apprise toJSON template', async () => {
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.selectOptions(screen.getByTestId('provider-type'), 'apprise')
    await user.click(screen.getByRole('button', { name: 'notificationProviders.minimalTemplate' }))

    expect(screen.getByTestId('provider-config')).toHaveValue('{"body": {{toJSON .Message}}, "title": {{toJSON .Title}}}')
  })

  it('says that Detailed looks the same as Minimal for Apprise', async () => {
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.selectOptions(screen.getByTestId('provider-type'), 'apprise')
    await user.click(screen.getByRole('button', { name: 'notificationProviders.detailedTemplate' }))

    expect(screen.getByTestId('provider-apprise-detailed-note')).toHaveTextContent('notificationProviders.appriseDetailedSameAsMinimal')
    expect(screen.queryByTestId('provider-pinglet-detailed-warning')).not.toBeInTheDocument()
  })

  it('explains in the custom-template help that values must use toJSON', async () => {
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.selectOptions(screen.getByTestId('provider-type'), 'apprise')

    expect(screen.getByTestId('provider-apprise-template-help')).toHaveTextContent('notificationProviders.appriseTemplateHelp')
    expect(enTranslation.notificationProviders.appriseTemplateHelp).toContain('toJSON')
  })

  it('submits the typed apprise object and the packed Basic Auth as the token, with no form-only key or url', async () => {
    renderWithQueryClient(<Notifications />)
    await fillCreateForm(user)
    await user.type(screen.getByTestId('provider-apprise-tag'), 'ops')
    await user.click(screen.getByText('notificationProviders.appriseAdvanced'))
    await user.type(screen.getByTestId('provider-apprise-auth-username'), 'alice')
    await user.type(screen.getByTestId('provider-apprise-auth-password'), 'p:q')

    await user.click(screen.getByTestId('provider-save-btn'))

    await waitFor(() => expect(notificationsApi.createProvider).toHaveBeenCalledTimes(1))
    const payload = vi.mocked(notificationsApi.createProvider).mock.calls[0][0]
    expect(payload.type).toBe('apprise')
    expect(payload.token).toBe('alice:p:q')
    expect(payload.apprise).toMatchObject({ base_url: 'https://apprise.example.com', config_key: 'team', tag: 'ops' })
    expect(payload.url).toBeFalsy()
    expect(payload.gotify_token).toBeUndefined()
    expect(payload).not.toHaveProperty('apprise_auth')
    expect(payload.pinglet).toBeUndefined()
  })

  it('opens an existing Apprise provider with its settings pre-filled and the credentials left blank', async () => {
    vi.mocked(notificationsApi.getProviders).mockResolvedValue([storedApprise])
    renderWithQueryClient(<Notifications />)

    await openEditForStoredApprise(user)

    expect(screen.getByTestId('provider-apprise-base-url')).toHaveValue('https://apprise.example.com')
    expect(screen.getByTestId('provider-apprise-config-key')).toHaveValue('team')
    expect(screen.getByTestId('provider-apprise-auth-username')).toHaveValue('')
    expect(screen.getByTestId('provider-apprise-auth-password')).toHaveValue('')
    expect(screen.getByTestId('provider-apprise-auth-stored')).toBeInTheDocument()
    expect(screen.getByTestId('provider-apprise-advanced')).not.toHaveAttribute('open')
    await user.click(screen.getByText('notificationProviders.appriseAdvanced'))
    expect(screen.getByTestId('provider-apprise-tag')).toHaveValue('ops')
    expect(screen.getByTestId('provider-apprise-notify-type')).toHaveValue('warning')
    expect(screen.getByTestId('provider-apprise-format')).toHaveValue('markdown')
  })

  it('updates without sending a token when the stored credentials are kept', async () => {
    vi.mocked(notificationsApi.getProviders).mockResolvedValue([storedApprise])
    renderWithQueryClient(<Notifications />)
    await openEditForStoredApprise(user)

    await user.clear(screen.getByTestId('provider-apprise-config-key'))
    await user.type(screen.getByTestId('provider-apprise-config-key'), 'new-team')
    await user.click(screen.getByTestId('provider-save-btn'))

    await waitFor(() => expect(notificationsApi.updateProvider).toHaveBeenCalledTimes(1))
    const [id, payload] = vi.mocked(notificationsApi.updateProvider).mock.calls[0]
    expect(id).toBe('provider-apprise')
    expect(payload.token).toBeUndefined()
    expect(payload.apprise).toMatchObject({ config_key: 'new-team' })
    expect(payload).not.toHaveProperty('clear_token')
  })

  it('removes the stored credentials by sending clear_token and no token', async () => {
    vi.mocked(notificationsApi.getProviders).mockResolvedValue([storedApprise])
    renderWithQueryClient(<Notifications />)
    await openEditForStoredApprise(user)

    await user.click(screen.getByTestId('provider-apprise-auth-clear'))
    await user.click(screen.getByTestId('provider-save-btn'))

    await waitFor(() => expect(notificationsApi.updateProvider).toHaveBeenCalledTimes(1))
    const [, payload] = vi.mocked(notificationsApi.updateProvider).mock.calls[0]
    expect(payload.token).toBeUndefined()
    expect(payload.clear_token).toBe(true)
    expect(payload.apprise).not.toHaveProperty('clear_basic_auth')
    expect(payload).not.toHaveProperty('apprise_auth')
  })

  it('previews with the form apprise settings in the request', async () => {
    renderWithQueryClient(<Notifications />)
    await fillCreateForm(user)

    await user.click(screen.getByTestId('provider-preview-btn'))

    await waitFor(() => expect(notificationsApi.previewProvider).toHaveBeenCalledTimes(1))
    const [previewed] = vi.mocked(notificationsApi.previewProvider).mock.calls[0]
    expect(previewed.type).toBe('apprise')
    expect(previewed.apprise).toMatchObject({ base_url: 'https://apprise.example.com', config_key: 'team' })
    expect(previewed).not.toHaveProperty('apprise_auth')
  })

  it('clears the Apprise state when switching to Discord, so no apprise object or credentials are sent', async () => {
    renderWithQueryClient(<Notifications />)
    await fillCreateForm(user)
    await user.click(screen.getByText('notificationProviders.appriseAdvanced'))
    await user.type(screen.getByTestId('provider-apprise-auth-username'), 'alice')
    await user.type(screen.getByTestId('provider-apprise-auth-password'), 'secret')

    await user.selectOptions(screen.getByTestId('provider-type'), 'discord')
    await user.type(screen.getByTestId('provider-setting-webhook_url'), 'https://discord.com/api/webhooks/x')
    await user.click(screen.getByTestId('provider-save-btn'))

    await waitFor(() => expect(notificationsApi.createProvider).toHaveBeenCalledTimes(1))
    const payload = vi.mocked(notificationsApi.createProvider).mock.calls[0][0]
    expect(payload.type).toBe('discord')
    expect(payload.apprise).toBeUndefined()
    expect(payload.token).toBeUndefined()
    expect(payload).not.toHaveProperty('apprise_auth')
  })
})
