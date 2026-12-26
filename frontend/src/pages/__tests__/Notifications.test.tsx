import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'

import { getProviderTypes } from '../../api/notificationProviderTypes'
import * as notificationsApi from '../../api/notifications'
import { GENERIC_TEMPLATE_PRESETS } from '../../components/notifications/genericTemplates'
import { providerTypesFixture, providerTypesWith } from '../../test-utils/notificationProviderTypes'
import { renderWithQueryClient } from '../../test-utils/renderWithQueryClient'
import { toast } from '../../utils/toast'
import Notifications from '../Notifications'

import type { ExternalTemplate, NotificationProvider } from '../../api/notifications'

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

const baseProvider: NotificationProvider = {
  id: 'provider-1',
  name: 'Discord Alerts',
  type: 'discord',
  settings: {},
  stored_secrets: ['webhook_url'],
  has_token: true,
  config: '{"message":"test"}',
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
  vi.mocked(notificationsApi.createProvider).mockResolvedValue(baseProvider)
  vi.mocked(notificationsApi.updateProvider).mockResolvedValue(baseProvider)
  vi.mocked(notificationsApi.listWebPushSubscriptions).mockResolvedValue([])
  mockUseAuth.mockReturnValue({ user: { id: 'u1', username: 'admin', role: 'admin' } })
}

let user: ReturnType<typeof userEvent.setup>

describe('Notifications', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    setupMocks()
    user = userEvent.setup({ delay: null })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('rejects invalid protocol URLs', async () => {
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.type(screen.getByTestId('provider-name'), 'Webhook')
    await user.type(screen.getByTestId('provider-setting-webhook_url'), 'ftp://example.com/hook')
    await user.click(screen.getByTestId('provider-save-btn'))

    expect(screen.getByTestId('provider-setting-webhook_url-error')).toHaveTextContent('notificationProviders.invalidUrl')
    expect(notificationsApi.createProvider).not.toHaveBeenCalled()
  })

  it('rejects malformed URLs', async () => {
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.type(screen.getByTestId('provider-name'), 'Webhook')
    await user.type(screen.getByTestId('provider-setting-webhook_url'), 'not-a-url')
    await user.click(screen.getByTestId('provider-save-btn'))

    expect(screen.getByTestId('provider-setting-webhook_url-error')).toHaveTextContent('notificationProviders.invalidUrl')
    expect(notificationsApi.createProvider).not.toHaveBeenCalled()
  })

  it('accepts a valid https URL', async () => {
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.type(screen.getByTestId('provider-name'), 'Webhook')
    await user.type(screen.getByTestId('provider-setting-webhook_url'), 'https://example.com/webhook')
    await user.click(screen.getByTestId('provider-save-btn'))

    await waitFor(() => {
      expect(notificationsApi.createProvider).toHaveBeenCalled()
    })

    const payload = vi.mocked(notificationsApi.createProvider).mock.calls[0][0]
    expect(payload.settings).toEqual({ webhook_url: 'https://example.com/webhook' })
    expect(payload.type).toBe('discord')
  })

  it('accepts a valid http URL', async () => {
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.type(screen.getByTestId('provider-name'), 'Webhook')
    await user.type(screen.getByTestId('provider-setting-webhook_url'), 'http://example.com/webhook')
    await user.click(screen.getByTestId('provider-save-btn'))

    await waitFor(() => {
      expect(notificationsApi.createProvider).toHaveBeenCalled()
    })

    const payload = vi.mocked(notificationsApi.createProvider).mock.calls[0][0]
    expect(payload.settings).toEqual({ webhook_url: 'http://example.com/webhook' })
    expect(payload.type).toBe('discord')
  })

  it('offers the switched-on types in the order of the server, without Web Push', async () => {
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))

    const typeSelect = screen.getByTestId('provider-type') as HTMLSelectElement
    const options = Array.from(typeSelect.options)

    expect(options.map((option) => option.value)).toEqual(['apprise', 'discord', 'email', 'gotify', 'ntfy', 'pinglet', 'pushover', 'slack', 'telegram', 'webhook'])
    expect(typeSelect.disabled).toBe(false)
  })

  it('associates provider type label with select control', async () => {
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))

    const typeSelect = screen.getByTestId('provider-type')
    expect(typeSelect).toHaveAttribute('id', 'provider-type')
    expect(screen.getByLabelText('common.type')).toBe(typeSelect)
  })

  it('submits selected provider type without forcing discord', async () => {
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.selectOptions(screen.getByTestId('provider-type'), 'webhook')
    await user.type(screen.getByTestId('provider-name'), 'Normalized Provider')
    await user.type(screen.getByTestId('provider-setting-url'), 'https://example.com/webhook')

    const typeSelect = screen.getByTestId('provider-type') as HTMLSelectElement
    expect(typeSelect.value).toBe('webhook')

    await user.click(screen.getByTestId('provider-save-btn'))

    await waitFor(() => {
      expect(notificationsApi.createProvider).toHaveBeenCalled()
    })

    const payload = vi.mocked(notificationsApi.createProvider).mock.calls[0][0]
    expect(payload.type).toBe('webhook')
  })

  it('shows and hides the update indicator after save', async () => {
    setupMocks([baseProvider])

    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    const row = await screen.findByTestId(`provider-row-${baseProvider.id}`)
    const buttons = within(row).getAllByRole('button')
    await user.click(buttons[1])

    await user.click(screen.getByTestId('provider-save-btn'))

    expect(notificationsApi.updateProvider).toHaveBeenCalled()

    expect(screen.getByTestId(`provider-update-indicator-${baseProvider.id}`)).toBeInTheDocument()
    expect(toast.success).toHaveBeenCalledWith('common.saved')

    await waitFor(
      () => {
        expect(screen.queryByTestId(`provider-update-indicator-${baseProvider.id}`)).toBeNull()
      },
      { timeout: 4000 },
    )
  })

  it('cleans up the update indicator timer on unmount', async () => {
    setupMocks([baseProvider])

    const clearTimeoutSpy = vi.spyOn(window, 'clearTimeout')
    const user = userEvent.setup({ delay: null })
    const { unmount } = renderWithQueryClient(<Notifications />)

    const row = await screen.findByTestId(`provider-row-${baseProvider.id}`)
    const buttons = within(row).getAllByRole('button')
    await user.click(buttons[1])

    await user.click(screen.getByTestId('provider-save-btn'))

    expect(notificationsApi.updateProvider).toHaveBeenCalled()
    expect(screen.getByTestId(`provider-update-indicator-${baseProvider.id}`)).toBeInTheDocument()
    unmount()

    expect(clearTimeoutSpy).toHaveBeenCalled()
  })

  it('resets event checkboxes when switching from edit to add', async () => {
    const providerWithDisabledEvents: NotificationProvider = {
      ...baseProvider,
      notify_proxy_hosts: false,
      notify_remote_servers: false,
    }

    setupMocks([providerWithDisabledEvents])
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    const row = await screen.findByTestId(`provider-row-${providerWithDisabledEvents.id}`)
    const buttons = within(row).getAllByRole('button')
    await user.click(buttons[1])

    const notifyProxyHosts = screen.getByTestId('notify-proxy-hosts') as HTMLInputElement
    expect(notifyProxyHosts.checked).toBe(false)

    await user.click(screen.getByRole('button', { name: 'common.cancel' }))
    await user.click(await screen.findByTestId('add-provider-btn'))

    const resetNotifyProxyHosts = screen.getByTestId('notify-proxy-hosts') as HTMLInputElement
    expect(resetNotifyProxyHosts.checked).toBe(true)
  })

  it('renders external template loading and rows when templates are present', async () => {
    const template = {
      id: 'template-1',
      name: 'Ops Payload',
      description: 'Template for ops alerts',
      template: 'custom' as const,
      config: '{"text":"{{.Message}}"}',
      created_at: '2024-01-01T00:00:00Z',
      updated_at: '2024-01-01T00:00:00Z',
    }

    vi.mocked(notificationsApi.getExternalTemplates).mockReturnValue(new Promise(() => {}))
    const { unmount } = renderWithQueryClient(<Notifications />)
    await userEvent.click(await screen.findByRole('button', { name: 'notificationProviders.manageTemplates' }))
    expect(screen.getByTestId('external-templates-loading')).toBeInTheDocument()
    unmount()

    vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([template])
    renderWithQueryClient(<Notifications />)
    await userEvent.click(await screen.findByRole('button', { name: 'notificationProviders.manageTemplates' }))

    expect(await screen.findByTestId('external-template-row-template-1')).toBeInTheDocument()
    expect(screen.getByText('Ops Payload')).toBeInTheDocument()
  })

  it('opens external template editor and deletes template on confirm', async () => {
    const template = {
      id: 'template-2',
      name: 'Security Payload',
      description: 'Template for security alerts',
      template: 'custom' as const,
      config: '{"text":"{{.Message}}"}',
      created_at: '2024-01-01T00:00:00Z',
      updated_at: '2024-01-01T00:00:00Z',
    }

    vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([template])
    vi.mocked(notificationsApi.deleteExternalTemplate).mockResolvedValue()
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true)

    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)
    await user.click(await screen.findByRole('button', { name: 'notificationProviders.manageTemplates' }))

    const row = await screen.findByTestId('external-template-row-template-2')
    expect(row).toBeInTheDocument()

    await user.click(screen.getByTestId('external-template-edit-template-2'))
    await waitFor(() => {
      expect((screen.getByTestId('template-name') as HTMLInputElement).value).toBe('Security Payload')
    })

    await user.click(screen.getByTestId('external-template-delete-template-2'))
    await waitFor(() => {
      expect(confirmSpy).toHaveBeenCalled()
      expect(notificationsApi.deleteExternalTemplate).toHaveBeenCalledWith('template-2')
    })

    confirmSpy.mockRestore()
  })

  it('loads template B text after editing template A (N5)', async () => {
    const templateA = {
      id: 'template-a',
      name: 'Template A',
      description: '',
      template: 'custom' as const,
      config: '{"text":"a"}',
      created_at: '2024-01-01T00:00:00Z',
      updated_at: '2024-01-01T00:00:00Z',
    }
    const templateB = { ...templateA, id: 'template-b', name: 'Template B', config: '{"text":"b"}' }

    vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([templateA, templateB])
    renderWithQueryClient(<Notifications />)
    await user.click(await screen.findByRole('button', { name: 'notificationProviders.manageTemplates' }))

    await user.click(await screen.findByTestId('external-template-edit-template-a'))
    await waitFor(() => {
      expect((screen.getByTestId('template-name') as HTMLInputElement).value).toBe('Template A')
    })

    await user.click(screen.getByTestId('external-template-edit-template-b'))
    await waitFor(() => {
      expect((screen.getByTestId('template-name') as HTMLInputElement).value).toBe('Template B')
      expect((screen.getByTestId('template-config') as HTMLTextAreaElement).value).toBe('{"text":"b"}')
    })
  })

  it('does not reopen the create form after saving an edited template (N5)', async () => {
    const templateA = {
      id: 'template-a',
      name: 'Template A',
      description: '',
      template: 'custom' as const,
      config: '{"text":"a"}',
      created_at: '2024-01-01T00:00:00Z',
      updated_at: '2024-01-01T00:00:00Z',
    }

    vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([templateA])
    vi.mocked(notificationsApi.updateExternalTemplate).mockResolvedValue(templateA)
    renderWithQueryClient(<Notifications />)
    await user.click(await screen.findByRole('button', { name: 'notificationProviders.manageTemplates' }))

    await user.click(await screen.findByTestId('external-template-edit-template-a'))
    await user.click(await screen.findByTestId('template-save-btn'))

    await waitFor(() => {
      expect(notificationsApi.updateExternalTemplate).toHaveBeenCalledWith('template-a', expect.any(Object))
      expect(screen.queryByTestId('template-name')).not.toBeInTheDocument()
    })
    expect(screen.queryByText('notificationProviders.createTemplate')).not.toBeInTheDocument()
  })

  it('opens an empty create form after editing a saved template (N5)', async () => {
    const templateA = {
      id: 'template-a',
      name: 'Template A',
      description: '',
      template: 'custom' as const,
      config: '{"text":"a"}',
      created_at: '2024-01-01T00:00:00Z',
      updated_at: '2024-01-01T00:00:00Z',
    }

    vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([templateA])
    renderWithQueryClient(<Notifications />)
    await user.click(await screen.findByRole('button', { name: 'notificationProviders.manageTemplates' }))

    await user.click(await screen.findByTestId('external-template-edit-template-a'))
    await waitFor(() => {
      expect((screen.getByTestId('template-name') as HTMLInputElement).value).toBe('Template A')
    })

    await user.click(screen.getByRole('button', { name: 'notificationProviders.newTemplate' }))
    await waitFor(() => {
      expect((screen.getByTestId('template-name') as HTMLInputElement).value).toBe('')
      expect((screen.getByTestId('template-config') as HTMLTextAreaElement).value).toBe('')
    })
  })

  it('closes the new template form after a successful save', async () => {
    vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([])
    vi.mocked(notificationsApi.createExternalTemplate).mockResolvedValue({ id: 'tpl-new' } as never)

    renderWithQueryClient(<Notifications />)
    await user.click(await screen.findByRole('button', { name: 'notificationProviders.manageTemplates' }))
    await user.type(screen.getByTestId('template-name'), 'Fresh Template')
    await user.click(screen.getByTestId('template-save-btn'))

    await waitFor(() => {
      expect(notificationsApi.createExternalTemplate).toHaveBeenCalled()
      expect(screen.queryByTestId('template-name')).not.toBeInTheDocument()
    })
    // Only the form closes: the template list stays on screen so the saved template can be seen.
    expect(screen.getByTestId('external-templates-list')).toBeInTheDocument()
  })

  it('shows the server message as an error toast when creating a template fails and keeps the form open', async () => {
    vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([])
    vi.mocked(notificationsApi.createExternalTemplate).mockRejectedValue(new Error('Use toJSON for every inserted value'))

    renderWithQueryClient(<Notifications />)
    await user.click(await screen.findByRole('button', { name: 'notificationProviders.manageTemplates' }))
    await user.type(screen.getByTestId('template-name'), 'Bad Template')
    await user.click(screen.getByTestId('template-save-btn'))

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith('Use toJSON for every inserted value')
    })
    expect(screen.getByTestId('template-name')).toBeInTheDocument()
  })

  it('shows an error toast when updating a template fails', async () => {
    const template = {
      id: 'template-upd',
      name: 'Update Me',
      description: '',
      template: 'custom' as const,
      config: '{"a":1}',
      created_at: '2024-01-01T00:00:00Z',
      updated_at: '2024-01-01T00:00:00Z',
    }
    vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([template])
    vi.mocked(notificationsApi.updateExternalTemplate).mockRejectedValue(new Error('template not found'))

    renderWithQueryClient(<Notifications />)
    await user.click(await screen.findByRole('button', { name: 'notificationProviders.manageTemplates' }))
    await user.click(await screen.findByTestId('external-template-edit-template-upd'))
    await user.click(await screen.findByTestId('template-save-btn'))

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith('template not found')
    })
  })

  it('shows an error toast when deleting a template fails', async () => {
    const template = {
      id: 'template-del',
      name: 'Delete Me',
      description: '',
      template: 'custom' as const,
      config: '{"a":1}',
      created_at: '2024-01-01T00:00:00Z',
      updated_at: '2024-01-01T00:00:00Z',
    }
    vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([template])
    vi.mocked(notificationsApi.deleteExternalTemplate).mockRejectedValue(new Error('template is in use'))
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true)

    renderWithQueryClient(<Notifications />)
    await user.click(await screen.findByRole('button', { name: 'notificationProviders.manageTemplates' }))
    await user.click(await screen.findByTestId('external-template-delete-template-del'))

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith('template is in use')
    })
    confirmSpy.mockRestore()
  })

  it('does not render a standalone security notifications section', async () => {
    renderWithQueryClient(<Notifications />)
    await screen.findByTestId('add-provider-btn')
    expect(screen.queryByTestId('security-notifications-section')).toBeNull()
    expect(screen.queryByTestId('security-compatibility-banner')).toBeNull()
  })

  it('shows security event subscription controls in provider form', async () => {
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))

    expect(screen.getByTestId('notify-security-waf-blocks')).toBeInTheDocument()
    expect(screen.getByTestId('notify-security-acl-denies')).toBeInTheDocument()
    expect(screen.getByTestId('notify-security-rate-limit-hits')).toBeInTheDocument()
  })

  it('offers a CrowdSec decisions box that is off by default', async () => {
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)
    await user.click(await screen.findByTestId('add-provider-btn'))

    const crowdsecBox = screen.getByRole('checkbox', { name: 'notificationProviders.crowdsecDecisions' })
    expect(crowdsecBox).toBe(screen.getByTestId('notify-security-crowdsec-decisions'))
    expect(crowdsecBox).not.toBeChecked()
  })

  it('sends the CrowdSec flag when the box is ticked on create', async () => {
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)
    await user.click(await screen.findByTestId('add-provider-btn'))

    await user.type(screen.getByTestId('provider-name'), 'CrowdSec Alerts')
    await user.type(screen.getByTestId('provider-setting-webhook_url'), 'https://discord.com/api/webhooks/123/abc')
    await user.click(screen.getByTestId('notify-security-crowdsec-decisions'))
    await user.click(screen.getByTestId('provider-save-btn'))

    await waitFor(() => {
      expect(notificationsApi.createProvider).toHaveBeenCalled()
    })
    expect(vi.mocked(notificationsApi.createProvider).mock.calls[0][0]).toEqual(
      expect.objectContaining({ notify_security_crowdsec_decisions: true }),
    )
  })

  it('keeps add-provider guidance aligned with Discord webhook UX', async () => {
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)
    await user.click(await screen.findByTestId('add-provider-btn'))

    const typeSelect = screen.getByTestId('provider-type') as HTMLSelectElement
    expect(typeSelect.value).toBe('discord')
    expect(screen.getByTestId('provider-setting-webhook_url')).toHaveAttribute('placeholder', 'https://discord.com/api/webhooks/000/not-a-real-token')
    expect(within(screen.getByTestId('provider-form')).queryByRole('link')).toBeNull()
  })

  it('fills the generic starter texts with toJSON values and shows a placeholder that escapes them', async () => {
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.selectOptions(screen.getByTestId('provider-type'), 'webhook')
    expect(screen.getByTestId('provider-config')).toHaveAttribute('placeholder', '{"text": {{toJSON .Message}}}')

    await user.click(screen.getByRole('button', { name: 'notificationProviders.detailedTemplate' }))
    expect(screen.getByTestId('provider-config')).toHaveValue(GENERIC_TEMPLATE_PRESETS.detailed)
  })

  it('submits gotify token on create for gotify provider mode', async () => {
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.selectOptions(screen.getByTestId('provider-type'), 'gotify')
    await user.type(screen.getByTestId('provider-name'), 'Gotify Alerts')
    await user.type(screen.getByTestId('provider-setting-base_url'), 'https://gotify.example.com')
    await user.type(screen.getByTestId('provider-setting-token'), 'super-secret-token')
    await user.click(screen.getByTestId('provider-save-btn'))

    await waitFor(() => {
      expect(notificationsApi.createProvider).toHaveBeenCalled()
    })

    const payload = vi.mocked(notificationsApi.createProvider).mock.calls[0][0]
    expect(payload.type).toBe('gotify')
    expect(payload.settings).toEqual({ base_url: 'https://gotify.example.com', token: 'super-secret-token' })
    expect(payload).not.toHaveProperty('token')
  })

  it('uses masked gotify token input and never pre-fills token on edit', async () => {
    const gotifyProvider: NotificationProvider = {
      ...baseProvider,
      id: 'provider-gotify',
      type: 'gotify',
      settings: { base_url: 'https://gotify.example.com' },
      stored_secrets: ['token'],
    }

    setupMocks([gotifyProvider])

    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    const row = await screen.findByTestId('provider-row-provider-gotify')
    const buttons = within(row).getAllByRole('button')
    await user.click(buttons[1])

    const tokenInput = screen.getByTestId('provider-setting-token') as HTMLInputElement
    expect(tokenInput.type).toBe('password')
    expect(tokenInput.value).toBe('')
  })

  it('renders external template action buttons and skips delete when confirm is cancelled', async () => {
    const template = {
      id: 'template-cancel',
      name: 'Cancel Delete Template',
      description: 'Template used for cancel delete branch',
      template: 'custom' as const,
      config: '{"text":"{{.Message}}"}',
      created_at: '2024-01-01T00:00:00Z',
      updated_at: '2024-01-01T00:00:00Z',
    }

    vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([template])
    vi.mocked(notificationsApi.deleteExternalTemplate).mockResolvedValue()
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(false)

    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)
    await user.click(await screen.findByRole('button', { name: 'notificationProviders.manageTemplates' }))

    expect(await screen.findByTestId('external-template-row-template-cancel')).toBeInTheDocument()

    const editButton = screen.getByTestId('external-template-edit-template-cancel')
    const deleteButton = screen.getByTestId('external-template-delete-template-cancel')

    await user.click(editButton)
    await waitFor(() => {
      expect((screen.getByTestId('template-name') as HTMLInputElement).value).toBe('Cancel Delete Template')
    })

    await user.click(deleteButton)

    expect(confirmSpy).toHaveBeenCalled()
    expect(notificationsApi.deleteExternalTemplate).not.toHaveBeenCalled()

    confirmSpy.mockRestore()
  })

  it('renders non-discord providers with explicit deprecated and non-dispatch messaging', async () => {
    const legacyProvider: NotificationProvider = {
      ...baseProvider,
      id: 'legacy-provider',
      name: 'Legacy SMS',
      type: 'legacy_sms',
      enabled: false,
    }

    setupMocks([legacyProvider])

    renderWithQueryClient(<Notifications />)

    const legacyRow = await screen.findByTestId('provider-row-legacy-provider')
    expect(within(legacyRow).getAllByRole('button')).toHaveLength(1)
    expect(screen.getByTestId('provider-deprecated-status-legacy-provider')).toHaveTextContent('notificationProviders.deprecatedReadOnly')
    expect(screen.getByTestId('provider-nondispatch-status-legacy-provider')).toHaveTextContent('notificationProviders.nonDispatch')
    expect(screen.getByTestId('provider-deprecated-message-legacy-provider')).toHaveTextContent('notificationProviders.deprecatedProviderMessage')
  })

  it('submits provider test action from form using normalized discord type', async () => {
    vi.mocked(notificationsApi.testProvider).mockResolvedValue()
    setupMocks([baseProvider])

    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    const row = await screen.findByTestId(`provider-row-${baseProvider.id}`)
    await user.click(within(row).getByRole('button', { name: /edit/i }))

    await user.click(screen.getByTestId('provider-test-btn'))

    await waitFor(() => {
      expect(notificationsApi.testProvider).toHaveBeenCalled()
    })

    const payload = vi.mocked(notificationsApi.testProvider).mock.calls[0][0]
    expect(payload.type).toBe('discord')
  })

  it('hides Preview for an email provider, which has no JSON body', async () => {
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.selectOptions(screen.getByTestId('provider-type'), 'email')

    expect(screen.queryByTestId('provider-preview-btn')).not.toBeInTheDocument()
  })

  it('uses previewProvider for non-uuid template selections', async () => {
    vi.mocked(notificationsApi.previewProvider).mockResolvedValue({
      rendered: '{"message":"preview"}',
      parsed: undefined,
    })

    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.type(screen.getByTestId('provider-name'), 'Preview Provider')
    await user.type(screen.getByTestId('provider-setting-webhook_url'), 'https://example.com/webhook')
    await user.click(screen.getByTestId('provider-preview-btn'))

    await waitFor(() => {
      expect(notificationsApi.previewProvider).toHaveBeenCalled()
    })
  })

  it('shows the parsed JSON preview for a provider when the server returns one', async () => {
    vi.mocked(notificationsApi.previewProvider).mockResolvedValue({
      rendered: 'raw-provider-output',
      parsed: { text: 'parsed-provider-output' },
    })

    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.type(screen.getByTestId('provider-name'), 'Parsed Provider')
    await user.type(screen.getByTestId('provider-setting-webhook_url'), 'https://example.com/webhook')
    await user.click(screen.getByTestId('provider-preview-btn'))

    expect(await screen.findByText(/parsed-provider-output/)).toBeInTheDocument()
    expect(screen.queryByText('raw-provider-output')).not.toBeInTheDocument()
  })

  it.each([
    ['parsed', { rendered: 'raw-saved-output', parsed: { text: 'parsed-saved-output' } }, 'parsed-saved-output'],
    ['rendered-only', { rendered: 'rendered-saved-output', parsed: undefined }, 'rendered-saved-output'],
  ])('previews a saved external template chosen in the provider form with a %s response', async (_label, response, expectedText) => {
    const savedTemplateId = '0123abcd-0123-4abc-8def-0123456789ab'
    vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([
      {
        id: savedTemplateId,
        name: 'Saved Payload',
        description: 'Saved template',
        template: 'custom' as const,
        config: '{"text":"{{.Message}}"}',
        created_at: '2024-01-01T00:00:00Z',
      },
    ])
    vi.mocked(notificationsApi.previewProvider).mockResolvedValue(response)

    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.type(screen.getByTestId('provider-name'), 'Saved Template Provider')
    let templateSelect: HTMLElement | undefined
    await waitFor(() => {
      templateSelect = screen
        .getAllByRole('combobox')
        .find((select) => within(select).queryByRole('option', { name: 'Saved Payload' }) !== null)
      expect(templateSelect).toBeDefined()
    })
    await user.selectOptions(templateSelect!, savedTemplateId)
    // The editor is replaced by the source note while a saved template is selected.
    expect(screen.queryByTestId('provider-config')).not.toBeInTheDocument()
    expect(screen.getByTestId('provider-saved-template-source')).toBeInTheDocument()
    await user.click(screen.getByTestId('provider-preview-btn'))

    // The preview renders as the provider type, with the saved template selected.
    await waitFor(() => {
      expect(notificationsApi.previewProvider).toHaveBeenCalledWith(expect.objectContaining({ template: savedTemplateId }))
    })
    expect(notificationsApi.previewExternalTemplate).not.toHaveBeenCalled()
    expect(await screen.findByText(expectedText, { exact: false })).toBeInTheDocument()
  })

  it.each([
    ['parsed', { rendered: 'raw-template-output', parsed: { text: 'parsed-template-output' } }, 'parsed-template-output'],
    ['rendered-only', { rendered: 'rendered-template-output', parsed: undefined }, 'rendered-template-output'],
  ])('previews an external template with a %s response', async (_label, response, expectedText) => {
    const template = {
      id: 'template-preview',
      name: 'Preview Payload',
      description: 'Template used for preview',
      template: 'custom' as const,
      config: '{"text":"{{.Message}}"}',
      created_at: '2024-01-01T00:00:00Z',
      updated_at: '2024-01-01T00:00:00Z',
    }
    vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([template])
    vi.mocked(notificationsApi.previewExternalTemplate).mockResolvedValue(response)

    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)
    await user.click(await screen.findByRole('button', { name: 'notificationProviders.manageTemplates' }))
    await user.click(await screen.findByTestId('external-template-edit-template-preview'))
    await user.click(screen.getByTestId('template-preview-btn'))

    expect(notificationsApi.previewExternalTemplate).toHaveBeenCalledWith(
      undefined,
      template.config,
      expect.objectContaining({ EventType: 'preview' })
    )
    expect(await screen.findByText(expectedText, { exact: false })).toBeInTheDocument()
  })

  it('treats empty legacy type as unsupported and keeps row read-only', async () => {
    const emptyTypeProvider: NotificationProvider = {
      ...baseProvider,
      id: 'provider-empty-type',
      type: '',
    }

    setupMocks([emptyTypeProvider])

    renderWithQueryClient(<Notifications />)

    const row = await screen.findByTestId('provider-row-provider-empty-type')
    const buttons = within(row).getAllByRole('button')
    expect(buttons).toHaveLength(1)
    expect(screen.getByTestId('provider-deprecated-status-provider-empty-type')).toHaveTextContent('notificationProviders.deprecatedReadOnly')
  })

  it('triggers row-level send test action with discord payload', async () => {
    setupMocks([baseProvider])
    vi.mocked(notificationsApi.testProvider).mockResolvedValue()

    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    const row = await screen.findByTestId(`provider-row-${baseProvider.id}`)
    const buttons = within(row).getAllByRole('button')

    await user.click(buttons[0])

    await waitFor(() => {
      expect(notificationsApi.testProvider).toHaveBeenCalled()
    })

    const payload = vi.mocked(notificationsApi.testProvider).mock.calls[0][0]
    expect(payload.type).toBe('discord')
  })

  it('clears a previous preview when the edited provider is refreshed from the server', async () => {
    vi.mocked(notificationsApi.previewProvider).mockResolvedValue({ rendered: 'stale-preview-output' })
    setupMocks([baseProvider])

    const user = userEvent.setup({ delay: null })
    const { queryClient } = renderWithQueryClient(<Notifications />)

    const row = await screen.findByTestId(`provider-row-${baseProvider.id}`)
    await user.click(within(row).getByRole('button', { name: /edit/i }))
    await user.click(screen.getByTestId('provider-preview-btn'))
    expect(await screen.findByText(/stale-preview-output/)).toBeInTheDocument()

    // A refetch with changed data hands the edit form a new provider object
    vi.mocked(notificationsApi.getProviders).mockResolvedValue([{ ...baseProvider, name: 'Renamed Provider' }])
    await act(async () => { await queryClient.invalidateQueries({ queryKey: ['notificationProviders'] }) })

    await waitFor(() => expect(screen.queryByText(/stale-preview-output/)).not.toBeInTheDocument())
  })

  it('shows token-stored indicator when editing provider with has_token=true', async () => {
    const gotifyProviderWithToken: NotificationProvider = {
      ...baseProvider,
      id: 'provider-gotify-has-token',
      type: 'gotify',
      settings: { base_url: 'https://gotify.example.com' },
      stored_secrets: ['token'],
      has_token: true,
    }

    setupMocks([gotifyProviderWithToken])

    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    const row = await screen.findByTestId('provider-row-provider-gotify-has-token')
    const buttons = within(row).getAllByRole('button')
    await user.click(buttons[1])

    expect(screen.getByTestId('provider-setting-token-stored')).toHaveTextContent('notificationProviders.settingStored')
    const tokenInput = screen.getByTestId('provider-setting-token') as HTMLInputElement
    expect(tokenInput.placeholder).toBe('')
  })

  it('hides token-stored indicator when has_token is false', async () => {
    const gotifyProviderNoToken: NotificationProvider = {
      ...baseProvider,
      id: 'provider-gotify-no-token',
      type: 'gotify',
      settings: { base_url: 'https://gotify.example.com' },
      stored_secrets: undefined,
      has_token: false,
    }

    setupMocks([gotifyProviderNoToken])

    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    const row = await screen.findByTestId('provider-row-provider-gotify-no-token')
    const buttons = within(row).getAllByRole('button')
    await user.click(buttons[1])

    expect(screen.queryByTestId('provider-setting-token-stored')).toBeNull()
    const tokenInput = screen.getByTestId('provider-setting-token') as HTMLInputElement
    expect(tokenInput.placeholder).toBe('not-a-real-token')
  })

  it('shows error toast when test mutation fails', async () => {
    vi.mocked(notificationsApi.testProvider).mockRejectedValue(new Error('Connection refused'))
    setupMocks([baseProvider])

    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    const row = await screen.findByTestId(`provider-row-${baseProvider.id}`)
    await user.click(within(row).getByRole('button', { name: /edit/i }))

    await user.click(screen.getByTestId('provider-test-btn'))

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith('Connection refused')
    })
  })

  it('disables test button when provider is new (unsaved) and not email type', async () => {
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    const testBtn = screen.getByTestId('provider-test-btn')
    expect(testBtn).toBeDisabled()
  })

  it('shows JSON template selector for gotify provider', async () => {
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.selectOptions(screen.getByTestId('provider-type'), 'gotify')

    expect(screen.getByTestId('provider-config')).toBeInTheDocument()
  })

  it('shows JSON template selector for webhook provider', async () => {
    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.selectOptions(screen.getByTestId('provider-type'), 'webhook')

    expect(screen.getByTestId('provider-config')).toBeInTheDocument()
  })

  it('drops what was typed for one type when switching to another and back', async () => {
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.selectOptions(await screen.findByTestId('provider-type'), 'ntfy')
    await user.type(screen.getByTestId('provider-setting-url'), 'https://ntfy.example.com/secret-topic')
    await user.type(screen.getByTestId('provider-setting-token'), 'ntfy-secret')

    // Gotify also has a token, and the webhook also has a url.
    await user.selectOptions(screen.getByTestId('provider-type'), 'gotify')
    expect(screen.getByTestId('provider-setting-token')).toHaveValue('')
    await user.selectOptions(screen.getByTestId('provider-type'), 'webhook')
    expect(screen.getByTestId('provider-setting-url')).toHaveValue('')
    await user.selectOptions(screen.getByTestId('provider-type'), 'ntfy')
    expect(screen.getByTestId('provider-setting-url')).toHaveValue('')
    expect(screen.getByTestId('provider-setting-token')).toHaveValue('')
  })

  it('sends only the settings of the selected type', async () => {
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.type(await screen.findByTestId('provider-name'), 'Slack Alerts')
    await user.type(screen.getByTestId('provider-setting-webhook_url'), 'https://discord.com/api/webhooks/1/leak')
    await user.selectOptions(screen.getByTestId('provider-type'), 'slack')
    await user.type(screen.getByTestId('provider-setting-webhook_url'), 'https://hooks.slack.com/services/T00/B00/xxx')
    await user.click(screen.getByTestId('provider-save-btn'))

    await waitFor(() => expect(notificationsApi.createProvider).toHaveBeenCalled())
    const payload = vi.mocked(notificationsApi.createProvider).mock.calls[0][0]
    expect(payload.type).toBe('slack')
    expect(payload.settings).toEqual({ webhook_url: 'https://hooks.slack.com/services/T00/B00/xxx' })
    expect(payload).not.toHaveProperty('url')
    expect(payload).not.toHaveProperty('token')
  })

  it('refuses a Slack provider without its webhook URL before sending anything', async () => {
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.selectOptions(await screen.findByTestId('provider-type'), 'slack')
    await user.type(screen.getByTestId('provider-name'), 'Slack No URL')
    await user.click(screen.getByTestId('provider-save-btn'))

    expect(await screen.findByTestId('provider-setting-webhook_url-error')).toHaveTextContent('notificationProviders.urlRequired')
    expect(notificationsApi.createProvider).not.toHaveBeenCalled()
  })

  it('keeps the translated labels of the types that had their own fields before', async () => {
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.selectOptions(await screen.findByTestId('provider-type'), 'pushover')

    expect(screen.getByLabelText(/notificationProviders\.pushoverUserKey/)).toBe(screen.getByTestId('provider-setting-user_key'))
    expect(screen.getByLabelText(/notificationProviders\.pushoverApiToken/)).toBe(screen.getByTestId('provider-setting-api_token'))
  })

  describe('provider types from the server', () => {
    const matrixProvider: NotificationProvider = {
      ...baseProvider,
      id: 'provider-matrix',
      name: 'Matrix Home',
      type: 'matrix',
      settings: { base_url: 'https://matrix.example.com', room_id: '!room:example.com' },
      stored_secrets: ['access_token'],
    }

    const openEdit = async (id: string) => {
      const row = await screen.findByTestId(`provider-row-${id}`)
      await user.click(within(row).getByRole('button', { name: 'common.edit' }))
    }

    it('starts on the first switched-on type when Discord is off', async () => {
      vi.mocked(getProviderTypes).mockResolvedValue(providerTypesWith({ discord: false, apprise: false, email: false }))
      renderWithQueryClient(<Notifications />)

      await user.click(await screen.findByTestId('add-provider-btn'))
      expect(await screen.findByTestId('provider-type')).toHaveValue('gotify')
    })

    it('always links an administrator to the provider types screen', async () => {
      renderWithQueryClient(<Notifications />)

      expect(await screen.findByRole('link', { name: 'notificationProviders.manageProviderTypes' })).toHaveAttribute(
        'href',
        '/settings/notifications/provider-types',
      )
    })

    it('does not link a standard user to the administrator-only screen', async () => {
      mockUseAuth.mockReturnValue({ user: { id: 'u2', username: 'user', role: 'user' } })
      renderWithQueryClient(<Notifications />)

      await screen.findByRole('heading', { name: 'notificationProviders.title' })
      expect(screen.queryByTestId('manage-provider-types-link')).not.toBeInTheDocument()
    })

    it('links to the provider types screen when only Web Push is on', async () => {
      vi.mocked(getProviderTypes).mockResolvedValue(
        providerTypesFixture.map((type) => ({ ...type, enabled: type.type === 'webpush' })),
      )
      renderWithQueryClient(<Notifications />)

      await user.click(await screen.findByTestId('add-provider-btn'))
      const notice = await screen.findByTestId('provider-types-none')
      expect(within(notice).getByRole('link', { name: 'notificationProviders.manageProviderTypes' })).toHaveAttribute(
        'href',
        '/settings/notifications/provider-types',
      )
      expect(screen.queryByTestId('provider-form')).not.toBeInTheDocument()

      await user.click(screen.getByRole('button', { name: 'common.cancel' }))
      expect(screen.queryByTestId('provider-types-none')).not.toBeInTheDocument()
    })

    it('says nothing about a type while the types load, then shows its name', async () => {
      let resolveTypes: (types: typeof providerTypesFixture) => void = () => {}
      setupMocks([baseProvider, { ...baseProvider, id: 'legacy', type: 'legacy_sms' }])
      vi.mocked(getProviderTypes).mockReturnValue(new Promise((resolve) => { resolveTypes = resolve }))
      renderWithQueryClient(<Notifications />)

      const row = await screen.findByTestId('provider-row-legacy')
      expect(within(row).queryByText('notificationProviders.unknownType')).not.toBeInTheDocument()
      expect(screen.queryByTestId('provider-deprecated-status-legacy')).not.toBeInTheDocument()
      await user.click(screen.getByTestId('add-provider-btn'))
      expect(screen.getByTestId('provider-types-loading')).toBeInTheDocument()

      await act(async () => { resolveTypes(providerTypesFixture) })
      expect(await within(row).findByText('notificationProviders.unknownType')).toBeInTheDocument()
      expect(within(screen.getByTestId('provider-row-provider-1')).getByText('Discord')).toBeInTheDocument()
      expect(screen.getByTestId('provider-form')).toBeInTheDocument()
    })

    it('labels no type as unknown when the types cannot be loaded, and says so in the form', async () => {
      setupMocks([baseProvider])
      vi.mocked(getProviderTypes).mockRejectedValue(new Error('offline'))
      renderWithQueryClient(<Notifications />)

      await openEdit(baseProvider.id)
      expect(await screen.findByTestId('provider-types-error')).toHaveTextContent('notificationProviders.typesLoadFailed')
      expect(screen.queryByText('notificationProviders.unknownType')).not.toBeInTheDocument()
    })

    it('shows the destination of a row, or that its address is saved, or that its type is off', async () => {
      setupMocks([baseProvider, matrixProvider, {
        ...baseProvider,
        id: 'provider-telegram',
        type: 'telegram',
        settings: { chat_id: '987654321' },
        stored_secrets: ['bot_token'],
      }])
      renderWithQueryClient(<Notifications />)

      const telegramRow = await screen.findByTestId('provider-row-provider-telegram')
      expect(await within(telegramRow).findByText('987654321')).toBeInTheDocument()
      expect(within(screen.getByTestId('provider-row-provider-1')).getByText('notificationProviders.addressSaved')).toBeInTheDocument()
      const matrixRow = screen.getByTestId('provider-row-provider-matrix')
      expect(within(matrixRow).getByText('notificationProviders.typeSwitchedOff')).toBeInTheDocument()
      expect(within(matrixRow).queryByText('https://matrix.example.com')).not.toBeInTheDocument()
    })

    it('edits a provider of a switched-off type, without letting the type change', async () => {
      setupMocks([matrixProvider])
      renderWithQueryClient(<Notifications />)

      await openEdit(matrixProvider.id)
      const typeSelect = await screen.findByTestId('provider-type')
      expect(typeSelect).toBeDisabled()
      expect(typeSelect).toHaveValue('matrix')
      expect(screen.getByTestId('provider-setting-room_id')).toHaveValue('!room:example.com')

      await user.selectOptions(screen.getByTestId('provider-setting-msg_type'), 'm.notice')
      await user.click(screen.getByTestId('provider-save-btn'))
      await waitFor(() => expect(notificationsApi.updateProvider).toHaveBeenCalledTimes(1))
      expect(vi.mocked(notificationsApi.updateProvider).mock.calls[0][1]).toMatchObject({
        type: 'matrix',
        settings: { base_url: 'https://matrix.example.com', room_id: '!room:example.com', msg_type: 'm.notice' },
        clear_settings: [],
      })
    })

    it('leaves the custom text alone for a type that does not accept the flat starter texts', async () => {
      vi.mocked(getProviderTypes).mockResolvedValue(providerTypesWith({ matrix: true }))
      renderWithQueryClient(<Notifications />)

      await user.click(await screen.findByTestId('add-provider-btn'))
      await user.click(await screen.findByRole('button', { name: 'notificationProviders.detailedTemplate' }))
      expect(screen.getByTestId('provider-config')).toHaveValue(GENERIC_TEMPLATE_PRESETS.detailed)

      // The starter text of Discord does not follow to Matrix, and Matrix has none of its own.
      await user.selectOptions(screen.getByTestId('provider-type'), 'matrix')
      expect(screen.getByTestId('provider-config')).toHaveValue('')
      await user.click(screen.getByRole('button', { name: 'notificationProviders.minimalTemplate' }))
      expect(screen.getByTestId('provider-config')).toHaveValue('')
    })
  })

  describe('a save the server refuses', () => {
    const refusal = (field: string | undefined, message: string) =>
      Object.assign(new Error(message), { isAxiosError: true, response: { status: 400, data: { field } } })

    const saveMatrix = async () => {
      vi.mocked(getProviderTypes).mockResolvedValue(providerTypesWith({ matrix: true }))
      renderWithQueryClient(<Notifications />)
      await user.click(await screen.findByTestId('add-provider-btn'))
      await user.selectOptions(await screen.findByTestId('provider-type'), 'matrix')
      await user.type(screen.getByTestId('provider-name'), 'Matrix')
      await user.type(screen.getByTestId('provider-setting-base_url'), 'https://matrix.example.com')
      await user.type(screen.getByTestId('provider-setting-room_id'), 'bad-room')
      await user.type(screen.getByTestId('provider-setting-access_token'), 'tok')
      await user.click(screen.getByTestId('provider-save-btn'))
      await waitFor(() => expect(notificationsApi.createProvider).toHaveBeenCalledTimes(1))
    }

    it('shows the message on the setting it names, focuses it and shows no toast', async () => {
      vi.mocked(notificationsApi.createProvider).mockRejectedValue(refusal('settings.room_id', 'Room ID is wrong'))
      await saveMatrix()

      const field = screen.getByTestId('provider-setting-room_id')
      expect(await screen.findByTestId('provider-setting-room_id-error')).toHaveTextContent('Room ID is wrong')
      expect(field).toHaveAttribute('aria-invalid', 'true')
      expect(field).toHaveFocus()
      expect(toast.error).not.toHaveBeenCalled()

      // Changing the value and saving again sends a new request.
      await user.type(field, '!room')
      await user.click(screen.getByTestId('provider-save-btn'))
      await waitFor(() => expect(notificationsApi.createProvider).toHaveBeenCalledTimes(2))
    })

    it('opens Advanced to show an error on a setting inside it', async () => {
      vi.mocked(notificationsApi.createProvider).mockRejectedValue(refusal('settings.msg_type', 'Not a message type'))
      await saveMatrix()

      expect(await screen.findByTestId('provider-setting-msg_type-error')).toHaveTextContent('Not a message type')
      expect(screen.getByTestId('provider-matrix-advanced')).toHaveAttribute('open')
      expect(screen.getByTestId('provider-setting-msg_type')).toHaveFocus()
    })

    it.each([
      ['another field', 'config'],
      ['a setting that is not on the form', 'settings.transport'],
      ['no field', undefined],
    ])('shows a toast when the error names %s', async (_label, field) => {
      vi.mocked(notificationsApi.createProvider).mockRejectedValue(refusal(field, 'Refused'))
      await saveMatrix()
      await waitFor(() => expect(toast.error).toHaveBeenCalledWith('Refused'))
    })
  })

  describe('preview of a generated type', () => {
    it('sends the plain settings and a typed address, but no credential', async () => {
      vi.mocked(notificationsApi.previewProvider).mockResolvedValue({ rendered: 'out' })
      renderWithQueryClient(<Notifications />)

      await user.click(await screen.findByTestId('add-provider-btn'))
      await user.selectOptions(await screen.findByTestId('provider-type'), 'ntfy')
      await user.type(screen.getByTestId('provider-setting-url'), 'https://ntfy.example.com/topic')
      await user.type(screen.getByTestId('provider-setting-token'), 'secret')
      await user.click(screen.getByTestId('provider-preview-btn'))

      expect(await screen.findByText('out')).toBeInTheDocument()
      expect(vi.mocked(notificationsApi.previewProvider).mock.calls[0][0].settings).toEqual({ url: 'https://ntfy.example.com/topic' })
      expect(screen.queryByTestId('provider-preview-examples-note')).not.toBeInTheDocument()
    })

    it('says that saved secrets are not used', async () => {
      vi.mocked(notificationsApi.previewProvider).mockResolvedValue({ rendered: 'out' })
      setupMocks([baseProvider])
      renderWithQueryClient(<Notifications />)

      const row = await screen.findByTestId('provider-row-provider-1')
      await user.click(within(row).getByRole('button', { name: 'common.edit' }))
      await user.click(await screen.findByTestId('provider-preview-btn'))
      expect(await screen.findByTestId('provider-preview-examples-note')).toBeInTheDocument()
    })
  })

  it('hides the URL field and shows the Web Push guidance note when editing a webpush provider', async () => {
    const webpushProvider: NotificationProvider = {
      ...baseProvider,
      id: 'provider-webpush',
      name: 'Browser Push',
      type: 'webpush',
      url: '',
    }

    setupMocks([webpushProvider])

    const user = userEvent.setup({ delay: null })
    renderWithQueryClient(<Notifications />)

    const row = await screen.findByTestId('provider-row-provider-webpush')
    const buttons = within(row).getAllByRole('button')
    await user.click(buttons[1])

    // The generic URL/Webhook field (and its type-dependent label ternary)
    // is suppressed for webpush — device management lives in the Web Push
    // panel above, not this form.
    expect(screen.queryByTestId('provider-url')).not.toBeInTheDocument()
    expect(screen.getByTestId('webpush-provider-form-note')).toBeInTheDocument()

    // The Type select must still show "Web Push" as a selectable/selected
    // option for an already-provisioned row (it's otherwise hidden from
    // the options list for new providers).
    const typeSelect = screen.getByTestId('provider-type') as HTMLSelectElement
    expect(typeSelect.value).toBe('webpush')
    expect(within(typeSelect).getByRole('option', { name: 'Web Push' })).toBeInTheDocument()
  })

  describe('provider template select with late-arriving options', () => {
    const builtinTemplates = [
      { id: 'minimal', name: 'Minimal' },
      { id: 'detailed', name: 'Detailed' },
    ]
    const savedTemplateId = '6f1c2b7e-8d4a-4c1e-9a55-2d3b4e5f6a7b'

    const deferred = <T,>() => {
      let resolve!: (value: T) => void
      const promise = new Promise<T>((res) => { resolve = res })
      return { promise, resolve }
    }

    it('keeps the saved built-in template selected when options load after the edit form is filled', async () => {
      const builtins = deferred<typeof builtinTemplates>()
      setupMocks([{ ...baseProvider, type: 'webhook', template: 'detailed' }])
      vi.mocked(notificationsApi.getTemplates).mockReturnValue(builtins.promise)

      renderWithQueryClient(<Notifications />)

      const row = await screen.findByTestId(`provider-row-${baseProvider.id}`)
      await user.click(within(row).getByRole('button', { name: /edit/i }))

      // Options have not arrived yet, so the select has nothing to show.
      const select = screen.getByLabelText('notificationProviders.template') as HTMLSelectElement
      expect(select.options).toHaveLength(0)

      await act(async () => { builtins.resolve(builtinTemplates) })

      await waitFor(() => expect(select.options).toHaveLength(2))
      expect(select.value).toBe('detailed')
    })

    it('keeps a saved external template selected when its option arrives after the edit form is filled', async () => {
      const external = deferred<ExternalTemplate[]>()
      setupMocks([{ ...baseProvider, type: 'webhook', template: savedTemplateId }])
      vi.mocked(notificationsApi.getTemplates).mockResolvedValue(builtinTemplates)
      vi.mocked(notificationsApi.getExternalTemplates).mockReturnValue(external.promise)

      renderWithQueryClient(<Notifications />)

      const row = await screen.findByTestId(`provider-row-${baseProvider.id}`)
      await user.click(within(row).getByRole('button', { name: /edit/i }))

      const select = screen.getByLabelText('notificationProviders.template') as HTMLSelectElement
      await waitFor(() => expect(select.options).toHaveLength(2))

      await act(async () => {
        external.resolve([{ id: savedTemplateId, name: 'Saved Payload', config: '{"text":"saved"}', template: 'custom', created_at: '2024-01-01T00:00:00Z' }])
      })

      await waitFor(() => expect(select.options).toHaveLength(3))
      expect(select.value).toBe(savedTemplateId)
      expect(await screen.findByTestId('provider-saved-template-source')).toBeInTheDocument()
    })

    it('keeps the user-chosen template when the built-in options load later', async () => {
      const builtins = deferred<typeof builtinTemplates>()
      setupMocks([{ ...baseProvider, type: 'webhook', template: 'detailed' }])
      vi.mocked(notificationsApi.getTemplates).mockReturnValue(builtins.promise)

      renderWithQueryClient(<Notifications />)

      const row = await screen.findByTestId(`provider-row-${baseProvider.id}`)
      await user.click(within(row).getByRole('button', { name: /edit/i }))

      await act(async () => { builtins.resolve(builtinTemplates) })
      const select = screen.getByLabelText('notificationProviders.template') as HTMLSelectElement
      await waitFor(() => expect(select.options).toHaveLength(2))

      await user.selectOptions(select, 'minimal')
      expect(select.value).toBe('minimal')
    })
  })
})
