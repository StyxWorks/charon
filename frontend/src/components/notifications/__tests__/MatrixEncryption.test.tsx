import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AxiosError, AxiosHeaders } from 'axios'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import * as encryptionApi from '../../../api/matrixEncryption'
import { getProviderTypes } from '../../../api/notificationProviderTypes'
import { providerTypesFixture } from '../../../test-utils/notificationProviderTypes'
import { renderWithQueryClient } from '../../../test-utils/renderWithQueryClient'
import { ProviderForm } from '../ProviderForm'

import type * as MatrixEncryptionApi from '../../../api/matrixEncryption'
import type { MatrixEncryptionView } from '../../../api/matrixEncryption'
import type { NotificationProvider } from '../../../api/notifications'

vi.mock('../../../api/notificationProviderTypes', () => ({ getProviderTypes: vi.fn() }))
vi.mock('../../../api/notifications', () => ({
  getTemplates: vi.fn().mockResolvedValue([]),
  getExternalTemplates: vi.fn().mockResolvedValue([]),
  previewProvider: vi.fn(),
  testProvider: vi.fn(),
}))
vi.mock('../../../api/matrixEncryption', async (importOriginal) => ({
  ...(await importOriginal<typeof MatrixEncryptionApi>()),
  getMatrixEncryption: vi.fn(),
  setUpMatrixEncryption: vi.fn(),
  resetMatrixEncryptionUser: vi.fn(),
}))

const KEY = 'EsTc secret recovery key'
const notSetUp: MatrixEncryptionView = { enabled: true, status: 'not_set_up', setup_at: null, last_error: null, skipped: [], skipped_total: 0 }
const ready: MatrixEncryptionView = { ...notSetUp, status: 'ready', setup_at: '2026-01-01T00:00:00Z' }

const saved: Partial<NotificationProvider> = {
  id: 'p1',
  name: 'Room',
  type: 'matrix',
  enabled: true,
  template: 'minimal',
  settings: { base_url: 'https://example.com', room_id: '!r:example.com' },
  stored_secrets: ['access_token'],
  encryption: { enabled: true, allowed_users: ['@alice:example.org'], on_failure: 'notice' },
}

const refusal = (status: number, code: string, message: string, field?: string) => {
  const config = { headers: new AxiosHeaders() }
  return new AxiosError(message, String(status), config, null, {
    data: { error: message, code, field }, status, statusText: '', headers: {}, config,
  })
}

const onSubmit = vi.fn()

const renderForm = (initialData?: Partial<NotificationProvider>, setupPrompt?: 'enabled') =>
  renderWithQueryClient(
    <ProviderForm isAdmin initialData={initialData} setupPrompt={setupPrompt} onClose={vi.fn()} onSubmit={onSubmit} />,
  )

const chooseMatrix = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.selectOptions(await screen.findByTestId('provider-type'), 'matrix')
  await user.type(screen.getByTestId('provider-name'), 'Room')
  await user.type(screen.getByTestId('provider-setting-base_url'), 'https://example.com')
  await user.type(screen.getByTestId('provider-setting-room_id'), '!r:example.com')
  await user.type(screen.getByTestId('provider-setting-access_token'), 'token')
}

const save = (user: ReturnType<typeof userEvent.setup>) => user.click(screen.getByTestId('provider-save-btn'))
const encrypt = () => screen.getByRole('checkbox', { name: /encrypt messages \(experimental\)/i })
const users = () => screen.getByRole('textbox', { name: /who may read the alerts/i })
const keyField = () => screen.getByLabelText(/^recovery key/i)
const setUp = () => screen.getByRole('button', { name: 'Set up' })

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(getProviderTypes).mockResolvedValue(
    providerTypesFixture.map((type) => (type.type === 'matrix' ? { ...type, enabled: true } : type)),
  )
  vi.mocked(encryptionApi.getMatrixEncryption).mockResolvedValue(notSetUp)
  onSubmit.mockResolvedValue(undefined)
})

describe('encryption fields', () => {
  it('leaves an unencrypted Matrix provider request without encryption', async () => {
    const user = userEvent.setup()
    renderForm()
    await chooseMatrix(user)
    expect(screen.queryByRole('textbox', { name: /who may read/i })).not.toBeInTheDocument()
    await save(user)

    await waitFor(() => expect(onSubmit).toHaveBeenCalled())
    expect(onSubmit.mock.calls[0][0]).not.toHaveProperty('encryption')
    expect(onSubmit.mock.calls[0][0]).not.toHaveProperty('encryption_form')
  })

  it('shows the fields when ticked and sends the choices', async () => {
    const user = userEvent.setup()
    renderForm()
    await chooseMatrix(user)
    await user.click(encrypt())

    expect(screen.getByRole('link', { name: /how to prepare/i })).toBeInTheDocument()
    const group = screen.getByRole('group', { name: /if a message can.t be encrypted/i })
    expect(within(group).getByRole('radio', { name: 'Send a short notice without details' })).toBeChecked()
    expect(screen.queryByRole('button', { name: 'Set up' })).not.toBeInTheDocument()

    await user.type(users(), '@alice:example.org{Enter}@bob:example.org')
    await save(user)

    await waitFor(() => expect(onSubmit).toHaveBeenCalled())
    expect(onSubmit.mock.calls[0][0].encryption).toEqual({
      enabled: true,
      allowed_users: ['@alice:example.org', '@bob:example.org'],
      on_failure: 'notice',
    })
  })

  it('refuses a missing or malformed reader list', async () => {
    const user = userEvent.setup()
    renderForm()
    await chooseMatrix(user)
    await user.click(encrypt())
    await save(user)
    expect(await screen.findByRole('alert')).toHaveTextContent(/at least one person/i)

    await user.type(users(), 'alice')
    await save(user)
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('This is not a Matrix user ID: alice'))
    expect(onSubmit).not.toHaveBeenCalled()
  })

  it('needs the confirmation before sending without encryption', async () => {
    const user = userEvent.setup()
    renderForm()
    await chooseMatrix(user)
    await user.click(encrypt())
    await user.type(users(), '@alice:example.org')
    await user.click(screen.getByRole('radio', { name: /send the whole alert without encryption/i }))
    expect(screen.getByText(/your matrix server could cause this on purpose/i)).toBeInTheDocument()

    await save(user)
    expect(await screen.findByRole('alert')).toHaveTextContent(/confirm/i)
    expect(onSubmit).not.toHaveBeenCalled()

    await user.click(screen.getByRole('checkbox', { name: /i understand/i }))
    await save(user)
    await waitFor(() => expect(onSubmit).toHaveBeenCalled())
    expect(onSubmit.mock.calls[0][0].encryption).toMatchObject({ on_failure: 'plain', acknowledge_plaintext: true })
  })

  it('shows a refused reader list on its field', async () => {
    const user = userEvent.setup()
    onSubmit.mockRejectedValue(refusal(400, 'VALIDATION', 'Bad reader list', 'encryption.allowed_users'))
    renderForm(saved)
    await screen.findByTestId('provider-name')
    await save(user)

    expect(await screen.findByRole('alert')).toHaveTextContent('Bad reader list')
  })

  it('asks before turning encryption off', async () => {
    const user = userEvent.setup()
    renderForm(saved)
    await user.click(await screen.findByRole('checkbox', { name: /encrypt messages/i }))
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: /cancel/i }))
    expect(encrypt()).toBeChecked()

    await user.click(encrypt())
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: /turn off encryption/i }))
    expect(encrypt()).not.toBeChecked()
    await save(user)

    await waitFor(() => expect(onSubmit).toHaveBeenCalled())
    expect(onSubmit.mock.calls[0][0].encryption).toEqual({ enabled: false })
  })

  it('offers no encryption controls to a non-admin', async () => {
    renderWithQueryClient(<ProviderForm isAdmin={false} initialData={saved} onClose={vi.fn()} onSubmit={onSubmit} />)
    await screen.findByTestId('provider-name')
    expect(screen.queryByRole('checkbox', { name: /encrypt messages/i })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Set up' })).not.toBeInTheDocument()
  })
})

describe('setup panel', () => {
  it('asks a just created provider to set up, and waits for unsaved changes', async () => {
    const user = userEvent.setup()
    renderForm(saved, 'enabled')

    expect(await screen.findByText('Now set up encryption below.')).toHaveFocus()
    expect(await screen.findByText('Status: Not set up yet')).toHaveAttribute('role', 'status')
    expect(keyField()).toHaveAttribute('type', 'password')
    expect(keyField()).toHaveAttribute('autocomplete', 'off')
    expect(setUp()).toBeEnabled()

    await user.type(users(), '{Enter}@bob:example.org')
    expect(setUp()).toBeDisabled()
  })

  it('waits until a new access token or server address is saved', async () => {
    const user = userEvent.setup()
    renderForm(saved)
    const token = await screen.findByTestId('provider-setting-access_token')
    const address = screen.getByTestId('provider-setting-base_url')
    const hint = 'Save your changes before setting up.'

    await user.type(token, 'new-token')
    expect(setUp()).toBeDisabled()
    expect(setUp()).toHaveAccessibleDescription(hint)
    await user.type(keyField(), '{Enter}')
    expect(encryptionApi.setUpMatrixEncryption).not.toHaveBeenCalled()

    await user.clear(token)
    expect(setUp()).toBeEnabled()
    expect(screen.queryByText(hint)).not.toBeInTheDocument()

    await user.type(screen.getByTestId('provider-setting-room_id'), 'x')
    await user.type(screen.getByTestId('provider-name'), 'x')
    expect(setUp()).toBeEnabled()

    await user.type(address, '/matrix')
    expect(setUp()).toBeDisabled()
    await user.clear(address)
    expect(setUp()).toBeDisabled()
    await user.type(address, 'https://example.com')
    expect(setUp()).toBeEnabled()
  })

  it('also holds back Start over and Trust again while the access token is not saved', async () => {
    const user = userEvent.setup()
    vi.mocked(encryptionApi.getMatrixEncryption).mockResolvedValue({
      ...notSetUp,
      status: 'needs_attention',
      last_error: { code: 'E2EE_DEVICE_MISMATCH', message: 'A different device.', at: '' },
      skipped: [{ user_id: '@carol:example.org', device_id: 'C', reason: 'identity changed', can_reset: true }],
      skipped_total: 1,
    })
    renderForm(saved)
    const actions = [
      await screen.findByRole('button', { name: 'Start over' }),
      screen.getByRole('button', { name: /trust again/i }),
    ]
    actions.forEach((action) => expect(action).toBeEnabled())

    await user.type(screen.getByTestId('provider-setting-access_token'), 'new-token')

    actions.forEach((action) => {
      expect(action).toBeDisabled()
      expect(action).toHaveAccessibleDescription(/save your changes before setting up/i)
    })
  })

  it('sends the key once and keeps it neither in the field nor in the cache', async () => {
    const user = userEvent.setup()
    vi.mocked(encryptionApi.setUpMatrixEncryption).mockResolvedValue(ready)
    const { queryClient } = renderForm(saved)

    await user.type(await screen.findByLabelText(/^recovery key/i), KEY)
    await user.click(setUp())

    expect(await screen.findByText('Status: Ready')).toBeInTheDocument()
    expect(encryptionApi.setUpMatrixEncryption).toHaveBeenCalledWith('p1', { recovery_key: KEY, start_over: false })
    expect(keyField()).toHaveValue('')
    await waitFor(() => expect(queryClient.getMutationCache().getAll()).toHaveLength(0))
    expect(onSubmit).not.toHaveBeenCalled()
  })

  it('sets up on Enter without saving the provider, omitting an empty key', async () => {
    const user = userEvent.setup()
    vi.mocked(encryptionApi.setUpMatrixEncryption).mockResolvedValue(ready)
    renderForm(saved)

    await user.type(await screen.findByLabelText(/^recovery key/i), '{Enter}')

    await waitFor(() => expect(encryptionApi.setUpMatrixEncryption).toHaveBeenCalledWith('p1', { start_over: false }))
    expect(onSubmit).not.toHaveBeenCalled()
  })

  it('announces an error, clears the key and drops it from the cache', async () => {
    const user = userEvent.setup()
    vi.mocked(encryptionApi.setUpMatrixEncryption).mockRejectedValue(
      refusal(400, 'E2EE_RECOVERY_KEY_MISMATCH', 'That recovery key does not belong to this account.'),
    )
    const { queryClient } = renderForm(saved)

    await user.type(await screen.findByLabelText(/^recovery key/i), KEY)
    await user.click(setUp())

    expect(await screen.findByRole('alert')).toHaveTextContent('does not belong')
    expect(keyField()).toHaveValue('')
    expect(screen.queryByRole('button', { name: 'Start over' })).not.toBeInTheDocument()
    await waitFor(() => expect(queryClient.getMutationCache().getAll()).toHaveLength(0))
  })

  it('offers Start over after a device mismatch and confirms it first', async () => {
    const user = userEvent.setup()
    vi.mocked(encryptionApi.setUpMatrixEncryption)
      .mockRejectedValueOnce(refusal(409, 'E2EE_DEVICE_MISMATCH', 'A different device.'))
      .mockResolvedValueOnce(ready)
    renderForm(saved)

    await user.type(await screen.findByLabelText(/^recovery key/i), KEY)
    await user.click(setUp())
    const startOver = await screen.findByRole('button', { name: 'Start over' })

    await user.click(startOver)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.getByRole('alert')).toHaveTextContent('Enter the recovery key.')

    await user.type(keyField(), KEY)
    await user.click(startOver)
    expect(screen.getByRole('dialog')).toHaveTextContent('Charon will trust whatever identity each person shows next.')
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: /cancel/i }))
    expect(encryptionApi.setUpMatrixEncryption).toHaveBeenCalledTimes(1)

    await user.click(startOver)
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Start over' }))

    expect(await screen.findByText('Status: Ready')).toBeInTheDocument()
    expect(encryptionApi.setUpMatrixEncryption).toHaveBeenLastCalledWith('p1', { recovery_key: KEY, start_over: true })
    expect(keyField()).toHaveValue('')
  })

  it('offers Start over when the stored data cannot be read', async () => {
    vi.mocked(encryptionApi.getMatrixEncryption).mockResolvedValue({
      ...notSetUp,
      status: 'needs_attention',
      last_error: { code: 'E2EE_STATE_UNREADABLE', message: 'The stored encryption data cannot be opened.', at: '' },
      skipped: null,
    })
    renderForm(saved)

    expect(await screen.findByRole('button', { name: 'Start over' })).toBeInTheDocument()
    expect(screen.getByText('Status: Needs attention')).toBeInTheDocument()
    expect(screen.getByText('The stored encryption data cannot be opened.')).toBeInTheDocument()
  })

  it('announces a status that cannot be loaded', async () => {
    vi.mocked(encryptionApi.getMatrixEncryption).mockRejectedValue(new Error('offline'))
    renderForm(saved)
    expect(await screen.findByRole('alert')).toHaveTextContent('offline')
  })

  it('lists skipped people in plain words and trusts one again', async () => {
    const user = userEvent.setup()
    vi.mocked(encryptionApi.getMatrixEncryption).mockResolvedValue({
      ...ready,
      status: 'needs_attention',
      skipped: [
        { user_id: '@bob:example.org', device_id: 'B', reason: 'unverified', can_reset: false },
        { user_id: '@carol:example.org', device_id: 'C', reason: 'identity changed', can_reset: true },
        { user_id: '@dan:example.org', device_id: 'D', reason: 'something new', can_reset: false },
        { user_id: '@bot:example.org', device_id: 'E', reason: 'device key changed', can_reset: false },
      ],
      skipped_total: 6,
    })
    vi.mocked(encryptionApi.resetMatrixEncryptionUser)
      .mockRejectedValueOnce(refusal(409, 'E2EE_CONFLICT', 'Try again.'))
      .mockResolvedValueOnce(ready)
    renderForm(saved)

    const list = await screen.findByRole('list', { name: /people who did not get the last message/i })
    const [bob, carol, dan, bot] = within(list).getAllByRole('listitem')
    expect(bob).toHaveTextContent('@bob:example.org - device not verified')
    expect(carol).toHaveTextContent('identity changed')
    expect(dan).toHaveTextContent('could not get the key')
    expect(screen.getByText('And 2 more.')).toBeInTheDocument()
    expect(within(bob).queryByRole('button')).not.toBeInTheDocument()
    // The server decides who can be trusted again, whatever the reason.
    expect(within(bot).queryByRole('button')).not.toBeInTheDocument()

    const trust = async () => {
      await user.click(within(carol).getByRole('button', { name: /trust again/i }))
      await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: /trust again/i }))
    }
    await trust()
    expect(await screen.findByRole('alert')).toHaveTextContent('Try again.')
    await trust()

    await waitFor(() => expect(list).not.toBeInTheDocument())
    expect(encryptionApi.resetMatrixEncryptionUser).toHaveBeenLastCalledWith('p1', '@carol:example.org')
  })
})
