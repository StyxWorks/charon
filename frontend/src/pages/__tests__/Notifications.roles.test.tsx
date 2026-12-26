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
    t: (key: string) => (key === 'permissions.hiddenForRole' ? 'Hidden for your role.' : key),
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
  toast: { success: vi.fn(), error: vi.fn() },
}))

const roleState = vi.hoisted(() => ({ role: 'admin' as 'admin' | 'user' }))
vi.mock('../../hooks/useAuth', () => ({
  useAuth: () => ({ user: { user_id: 1, role: roleState.role } }),
}))

// As returned to a standard user: url and config are redacted and has_url says whether a URL is set.
const redactedProvider: NotificationProvider = {
  id: 'provider-1',
  name: 'Discord Alerts',
  type: 'discord',
  has_url: true,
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

const setupProviders = (providers: NotificationProvider[]) => {
  vi.mocked(getProviderTypes).mockResolvedValue(providerTypesFixture)
  vi.mocked(notificationsApi.getProviders).mockResolvedValue(providers)
  vi.mocked(notificationsApi.getTemplates).mockResolvedValue([])
  vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([])
  vi.mocked(notificationsApi.updateProvider).mockResolvedValue(redactedProvider)
  vi.mocked(notificationsApi.listWebPushSubscriptions).mockResolvedValue([])
}

const openEditFor = async (user: ReturnType<typeof userEvent.setup>, providerId: string) => {
  const row = await screen.findByTestId(`provider-row-${providerId}`)
  await user.click(within(row).getByRole('button', { name: 'common.edit' }))
}

describe('Notifications page roles', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    roleState.role = 'user'
  })

  describe('as a standard user', () => {
    it('shows a hidden-for-role note instead of the URL on each provider row', async () => {
      setupProviders([redactedProvider])
      renderWithQueryClient(<Notifications />)

      const row = await screen.findByTestId('provider-row-provider-1')
      expect(within(row).getByText('Hidden for your role.')).toBeInTheDocument()
    })

    it('shows the hidden-for-role note on a Pinglet row and no Pinglet settings', async () => {
      setupProviders([{ ...redactedProvider, id: 'provider-pinglet', name: 'Pinglet Alerts', type: 'pinglet' }])
      renderWithQueryClient(<Notifications />)

      const row = await screen.findByTestId('provider-row-provider-pinglet')
      expect(within(row).getByText('Hidden for your role.')).toBeInTheDocument()
      expect(within(row).queryByText(/acme/)).not.toBeInTheDocument()
    })

    it('shows the hidden-for-role note on an Apprise row and no Apprise settings', async () => {
      setupProviders([{ ...redactedProvider, id: 'provider-apprise', name: 'Apprise Alerts', type: 'apprise' }])
      renderWithQueryClient(<Notifications />)

      const row = await screen.findByTestId('provider-row-provider-apprise')
      expect(within(row).getByText('Hidden for your role.')).toBeInTheDocument()
      expect(within(row).queryByText(/apprise\.example/)).not.toBeInTheDocument()
    })

    it('hides the send-test button on provider rows', async () => {
      setupProviders([redactedProvider])
      renderWithQueryClient(<Notifications />)

      const row = await screen.findByTestId('provider-row-provider-1')
      expect(within(row).queryByRole('button', { name: 'notificationProviders.sendTest' })).not.toBeInTheDocument()
    })

    it('hides the add, edit and delete provider controls', async () => {
      setupProviders([redactedProvider])
      renderWithQueryClient(<Notifications />)

      const row = await screen.findByTestId('provider-row-provider-1')
      expect(screen.queryByTestId('add-provider-btn')).not.toBeInTheDocument()
      expect(within(row).queryByRole('button', { name: 'common.edit' })).not.toBeInTheDocument()
      expect(within(row).queryByRole('button', { name: 'common.delete' })).not.toBeInTheDocument()
    })

    it('hides the template create, manage and edit/delete controls but keeps the template list readable', async () => {
      setupProviders([redactedProvider])
      vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([
        { id: 'tpl-1', name: 'Team Template', description: 'Shared layout', config: '{"message":"hi"}' },
      ])
      renderWithQueryClient(<Notifications />)

      const list = await screen.findByTestId('external-templates-list')
      expect(within(list).getByText('Team Template')).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'notificationProviders.newTemplate' })).not.toBeInTheDocument()
      expect(screen.queryByRole('button', { name: 'notificationProviders.manageTemplates' })).not.toBeInTheDocument()
      expect(screen.queryByTestId('external-template-edit-tpl-1')).not.toBeInTheDocument()
      expect(screen.queryByTestId('external-template-delete-tpl-1')).not.toBeInTheDocument()
      expect(screen.queryByText('notificationProviders.createTemplate')).not.toBeInTheDocument()
    })

    it('omits the config block for a template that has no config text', async () => {
      setupProviders([redactedProvider])
      vi.mocked(notificationsApi.getExternalTemplates).mockResolvedValue([
        { id: 'tpl-2', name: 'Redacted Template', description: 'Config withheld' },
      ])
      renderWithQueryClient(<Notifications />)

      const row = await screen.findByTestId('external-template-row-tpl-2')
      expect(within(row).getByText('Redacted Template')).toBeInTheDocument()
      expect(row).toHaveTextContent(/^Redacted TemplateConfig withheld$/)
    })
  })

  describe('as an administrator', () => {
    beforeEach(() => {
      roleState.role = 'admin'
    })

    it('says the address is saved and keeps the test and preview buttons', async () => {
      const user = userEvent.setup({ delay: null })
      setupProviders([{ ...redactedProvider, settings: {}, stored_secrets: ['webhook_url'], has_url: undefined }])
      renderWithQueryClient(<Notifications />)

      const row = await screen.findByTestId('provider-row-provider-1')
      expect(await within(row).findByText('notificationProviders.addressSaved')).toBeInTheDocument()
      expect(within(row).getByRole('button', { name: 'notificationProviders.sendTest' })).toBeInTheDocument()

      await openEditFor(user, 'provider-1')
      expect(screen.getByTestId('provider-setting-webhook_url')).not.toBeDisabled()
      expect(screen.getByTestId('provider-test-btn')).toBeInTheDocument()
      expect(screen.getByTestId('provider-preview-btn')).toBeInTheDocument()
    })

    it('opens the template form from the new template button', async () => {
      const user = userEvent.setup({ delay: null })
      setupProviders([redactedProvider])
      renderWithQueryClient(<Notifications />)

      await user.click(await screen.findByRole('button', { name: 'notificationProviders.newTemplate' }))

      expect(await screen.findByText('notificationProviders.createTemplate')).toBeInTheDocument()
    })

    it('deletes a provider after the confirmation', async () => {
      const user = userEvent.setup({ delay: null })
      setupProviders([redactedProvider])
      vi.mocked(notificationsApi.deleteProvider).mockResolvedValue(undefined)
      const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true)
      renderWithQueryClient(<Notifications />)

      const row = await screen.findByTestId('provider-row-provider-1')
      await user.click(within(row).getByRole('button', { name: 'common.delete' }))

      await waitFor(() => expect(notificationsApi.deleteProvider).toHaveBeenCalled())
      expect(vi.mocked(notificationsApi.deleteProvider).mock.calls[0][0]).toBe('provider-1')
      confirmSpy.mockRestore()
    })
  })
})
