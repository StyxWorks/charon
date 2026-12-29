import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, it, expect, vi } from 'vitest'

import { getMatrixEncryption } from '../../api/matrixEncryption'
import { getProviderTypes } from '../../api/notificationProviderTypes'
import * as notificationsApi from '../../api/notifications'
import { providerTypesFixture } from '../../test-utils/notificationProviderTypes'
import { renderWithQueryClient } from '../../test-utils/renderWithQueryClient'
import { toast } from '../../utils/toast'
import Notifications from '../Notifications'

import type * as MatrixEncryptionApi from '../../api/matrixEncryption'
import type { NotificationProvider } from '../../api/notifications'

vi.mock('../../api/notificationProviderTypes', () => ({ getProviderTypes: vi.fn() }))
vi.mock('../../api/matrixEncryption', async (importOriginal) => ({
  ...(await importOriginal<typeof MatrixEncryptionApi>()),
  getMatrixEncryption: vi.fn(),
}))
vi.mock('../../api/notifications', () => ({
  getProviders: vi.fn(),
  createProvider: vi.fn(),
  updateProvider: vi.fn(),
  deleteProvider: vi.fn(),
  testProvider: vi.fn(),
  getNotificationNetworkSettings: vi.fn().mockResolvedValue({ allow_private_destinations: false }),
  getTemplates: vi.fn().mockResolvedValue([]),
  getExternalTemplates: vi.fn().mockResolvedValue([]),
  getWebPushVapidPublicKey: vi.fn(),
  provisionWebPush: vi.fn(),
  subscribeWebPush: vi.fn(),
  unsubscribeWebPush: vi.fn(),
  updateNotificationNetworkSettings: vi.fn(),
  previewProvider: vi.fn(),
  previewExternalTemplate: vi.fn(),
  createExternalTemplate: vi.fn(),
  updateExternalTemplate: vi.fn(),
  deleteExternalTemplate: vi.fn(),
  listWebPushSubscriptions: vi.fn(),
}))
vi.mock('../../utils/toast', () => ({ toast: { success: vi.fn(), error: vi.fn() } }))
vi.mock('../../hooks/useAuth', () => ({ useAuth: () => ({ user: { role: 'admin' } }) }))

const created = {
  id: 'p1',
  name: 'Room',
  type: 'matrix',
  enabled: true,
  template: 'minimal',
  settings: { base_url: 'https://example.com', room_id: '!r:example.com' },
  stored_secrets: ['access_token'],
  encryption: { enabled: true, allowed_users: ['@alice:example.org'], on_failure: 'notice' },
} as unknown as NotificationProvider

describe('Notifications with an encrypted Matrix provider', () => {
  it('keeps the form open on the saved provider and asks for setup', async () => {
    const user = userEvent.setup()
    vi.mocked(getProviderTypes).mockResolvedValue(
      providerTypesFixture.map((type) => (type.type === 'matrix' ? { ...type, enabled: true } : type)),
    )
    vi.mocked(notificationsApi.getProviders).mockResolvedValueOnce([]).mockResolvedValue([created])
    vi.mocked(notificationsApi.createProvider).mockResolvedValue(created)
    vi.mocked(getMatrixEncryption).mockResolvedValue({
      enabled: true, status: 'not_set_up', setup_at: null, last_error: null, skipped: [], skipped_total: 0,
    })
    renderWithQueryClient(<Notifications />)

    await user.click(await screen.findByTestId('add-provider-btn'))
    await user.selectOptions(await screen.findByTestId('provider-type'), 'matrix')
    await user.type(screen.getByTestId('provider-name'), 'Room')
    await user.type(screen.getByTestId('provider-setting-base_url'), 'https://example.com')
    await user.type(screen.getByTestId('provider-setting-room_id'), '!r:example.com')
    await user.type(screen.getByTestId('provider-setting-access_token'), 'token')
    await user.click(screen.getByRole('checkbox', { name: /encrypt messages/i }))
    await user.type(screen.getByRole('textbox', { name: /who may read/i }), '@alice:example.org')
    await user.click(screen.getByTestId('provider-save-btn'))

    const row = await screen.findByTestId('provider-row-p1')
    expect(await within(row).findByText('Now set up encryption below.')).toBeInTheDocument()
    expect(await within(row).findByText('Status: Not set up yet')).toBeInTheDocument()

    // Closing and reopening no longer asks.
    await user.click(within(row).getByRole('button', { name: 'Cancel' }))
    await user.click(within(row).getByRole('button', { name: 'Edit' }))
    expect(await within(row).findByText('Status: Not set up yet')).toBeInTheDocument()
    expect(within(row).queryByText('Now set up encryption below.')).not.toBeInTheDocument()
  })
})

const plainProvider: NotificationProvider = { ...created, encryption: undefined }
const readyView = {
  enabled: true, status: 'ready' as const, setup_at: '2026-01-01T00:00:00Z', last_error: null, skipped: [], skipped_total: 0,
}
const notSetUpView = { ...readyView, status: 'not_set_up' as const, setup_at: null }

const NOW_SET_UP = 'Now set up encryption below.'
const CHECK_AGAIN = /setup must be checked again.*recovery key empty/i

describe('saving an existing Matrix provider', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(getProviderTypes).mockResolvedValue(
      providerTypesFixture.map((type) => (type.type === 'matrix' ? { ...type, enabled: true } : type)),
    )
    vi.mocked(getMatrixEncryption).mockResolvedValue(readyView)
  })

  /** Opens the edit form of `before`; every save is answered with `after`. */
  const openEdit = async (before: NotificationProvider, after: NotificationProvider = before) => {
    const user = userEvent.setup()
    vi.mocked(notificationsApi.getProviders).mockResolvedValueOnce([before]).mockResolvedValue([after])
    vi.mocked(notificationsApi.updateProvider).mockResolvedValue(after)
    renderWithQueryClient(<Notifications />)
    const row = await screen.findByTestId('provider-row-p1')
    await user.click(within(row).getByRole('button', { name: 'Edit' }))
    await within(row).findByTestId('provider-name')
    return { user, row }
  }

  const save = (user: ReturnType<typeof userEvent.setup>) => user.click(screen.getByTestId('provider-save-btn'))
  const expectClosed = () => waitFor(() => expect(screen.queryByTestId('provider-form')).not.toBeInTheDocument())
  const encrypt = () => screen.getByRole('checkbox', { name: /encrypt messages/i })
  const tokenField = () => screen.getByTestId('provider-setting-access_token')

  it('stays open when encryption is newly turned on', async () => {
    vi.mocked(getMatrixEncryption).mockResolvedValue(notSetUpView)
    const { user, row } = await openEdit(plainProvider, created)
    await user.click(encrypt())
    await user.type(screen.getByRole('textbox', { name: /who may read/i }), '@alice:example.org')
    await save(user)

    expect(await within(row).findByText(NOW_SET_UP)).toHaveFocus()
    expect(await within(row).findByText('Status: Not set up yet')).toBeInTheDocument()
    expect(within(row).getByRole('button', { name: 'Set up' })).toBeEnabled()
    expect(toast.success).toHaveBeenCalled()

    // Encryption now counts as stored.
    await user.click(encrypt())
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })

  it('stays open after a new access token, with a clean form and a fresh status', async () => {
    const { user, row } = await openEdit(created)
    expect(await within(row).findByText('Status: Ready')).toBeInTheDocument()
    let answer: (view: typeof notSetUpView) => void = () => {}
    vi.mocked(getMatrixEncryption).mockReturnValue(new Promise((resolve) => { answer = resolve }))

    await user.type(tokenField(), 'new-token')
    await save(user)

    expect(await within(row).findByText(CHECK_AGAIN)).toBeInTheDocument()
    expect(within(row).queryByText(NOW_SET_UP)).not.toBeInTheDocument()
    // The old status is not shown from the cache while the new one is read.
    expect(within(row).queryByText('Status: Ready')).not.toBeInTheDocument()
    answer(notSetUpView)
    expect(await within(row).findByText('Status: Not set up yet')).toBeInTheDocument()
    expect(tokenField()).toHaveValue('')
    expect(screen.getByTestId('provider-setting-access_token-stored')).toBeInTheDocument()
    expect(within(row).getByRole('button', { name: 'Set up' })).toBeEnabled()
    expect(toast.success).toHaveBeenCalled()
  })

  it('stays open after a new homeserver address', async () => {
    const moved = { ...created, settings: { ...created.settings, base_url: 'https://other.example.com' } }
    const { user, row } = await openEdit(created, moved)
    await user.clear(screen.getByTestId('provider-setting-base_url'))
    await user.type(screen.getByTestId('provider-setting-base_url'), 'https://other.example.com')
    await user.type(tokenField(), 'new-token')
    await save(user)

    expect(await within(row).findByText(CHECK_AGAIN)).toBeInTheDocument()
    expect(screen.getByTestId('provider-setting-base_url')).toHaveValue('https://other.example.com')
    expect(within(row).getByRole('button', { name: 'Set up' })).toBeEnabled()
  })

  it.each(['/matrix', '/'])('lets setup run again once "%s" added to the homeserver address is saved', async (suffix) => {
    const address = `https://example.com${suffix}`
    const { user, row } = await openEdit(created, { ...created, settings: { ...created.settings, base_url: address } })
    await user.type(screen.getByTestId('provider-setting-base_url'), suffix)
    expect(within(row).getByRole('button', { name: 'Set up' })).toBeDisabled()
    await save(user)

    expect(await within(row).findByText(CHECK_AGAIN)).toBeInTheDocument()
    expect(vi.mocked(notificationsApi.updateProvider).mock.calls[0][1].settings).toMatchObject({ base_url: address })
    expect(within(row).getByRole('button', { name: 'Set up' })).toBeEnabled()
  })

  it('closes on the second save straight after one that kept it open', async () => {
    const { user, row } = await openEdit(created)
    await user.type(tokenField(), 'new-token')
    await save(user)
    await within(row).findByText(CHECK_AGAIN)

    await save(user)

    await expectClosed()
    expect(notificationsApi.updateProvider).toHaveBeenCalledTimes(2)
    expect(vi.mocked(notificationsApi.updateProvider).mock.calls[1][1].settings).not.toHaveProperty('access_token')
  })

  it.each([
    ['the room', async (user: ReturnType<typeof userEvent.setup>) => { await user.type(screen.getByTestId('provider-setting-room_id'), 'x') }],
    ['the name', async (user: ReturnType<typeof userEvent.setup>) => { await user.type(screen.getByTestId('provider-name'), 'x') }],
    ['the readers', async (user: ReturnType<typeof userEvent.setup>) => { await user.type(screen.getByRole('textbox', { name: /who may read/i }), '{Enter}@bob:example.org') }],
    ['the failure choice', async (user: ReturnType<typeof userEvent.setup>) => { await user.click(screen.getByRole('radio', { name: /don.t send/i })) }],
    ['encryption, turning it off', async (user: ReturnType<typeof userEvent.setup>) => {
      await user.click(encrypt())
      await user.click(screen.getByRole('button', { name: 'Turn off encryption' }))
    }],
  ])('closes after changing %s', async (_what, change) => {
    const { user } = await openEdit(created)
    await change(user)
    await save(user)

    await expectClosed()
    expect(toast.success).toHaveBeenCalled()
  })

  it('closes after a new token on an unencrypted provider', async () => {
    const { user } = await openEdit(plainProvider)
    await user.type(tokenField(), 'new-token')
    await save(user)

    await expectClosed()
    expect(notificationsApi.updateProvider).toHaveBeenCalledTimes(1)
  })

  it('keeps the typed values when the save fails', async () => {
    const { user } = await openEdit(created)
    vi.mocked(notificationsApi.updateProvider).mockRejectedValue(new Error('nope'))
    await user.type(tokenField(), 'new-token')
    await save(user)

    await waitFor(() => expect(toast.error).toHaveBeenCalledWith('nope'))
    expect(tokenField()).toHaveValue('new-token')
    expect(screen.queryByText(CHECK_AGAIN)).not.toBeInTheDocument()
  })
})
