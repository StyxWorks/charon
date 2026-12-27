import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import '../../i18n'
import {
  getProviderTypes,
  setProviderTypeEnabled,
  type NotificationProviderType,
  type ProviderTypeSwitch,
} from '../../api/notificationProviderTypes'
import { makeProviderType } from '../../test-utils/notificationProviderTypes'
import { renderWithQueryClient } from '../../test-utils/renderWithQueryClient'
import { toast } from '../../utils/toast'
import NotificationProviderTypes from '../NotificationProviderTypes'

// The real translations, so the tests cover the plural forms.
vi.unmock('react-i18next')
vi.mock('../../api/notificationProviderTypes', () => ({ getProviderTypes: vi.fn(), setProviderTypeEnabled: vi.fn() }))
vi.mock('../../utils/toast', () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

/** The server's state: a switch changes it, and the next read returns it. */
let serverTypes: NotificationProviderType[]

const applySwitch = ({ type, enabled }: ProviderTypeSwitch): ProviderTypeSwitch => {
  serverTypes = serverTypes.map((candidate) => (candidate.type === type ? { ...candidate, enabled } : candidate))
  return { type, enabled }
}

const openPage = async () => {
  const user = userEvent.setup({ delay: null })
  renderWithQueryClient(<NotificationProviderTypes />)
  await screen.findByRole('list', { name: 'Provider types' })
  return user
}

const row = (type: string) => within(screen.getByTestId(`provider-type-row-${type}`))
const search = () => screen.getByRole('searchbox', { name: 'Search provider types' })
const ROW_PREFIX = 'provider-type-row-'
const shownTypes = () =>
  screen.getAllByTestId(new RegExp(`^${ROW_PREFIX}`)).map((element) => element.dataset.testid?.slice(ROW_PREFIX.length))

describe('NotificationProviderTypes', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    serverTypes = [
      makeProviderType({ type: 'custom', display_name: 'Custom', categories: [] }),
      makeProviderType({ type: 'discord', display_name: 'Discord', categories: ['chat'], saved_count: 1 }),
      makeProviderType({ type: 'gotify', display_name: 'Gotify', categories: ['push'], saved_count: 2 }),
      makeProviderType({ type: 'matrix', display_name: 'Matrix', categories: ['chat'], enabled: false }),
      makeProviderType({ type: 'notifiarr', display_name: 'Media Bot', categories: ['media', 'chat'], enabled: false }),
      makeProviderType({ type: 'zulu', display_name: 'Zulu', categories: ['zebra'] }),
    ]
    vi.mocked(getProviderTypes).mockImplementation(async () => serverTypes)
    vi.mocked(setProviderTypeEnabled).mockImplementation(async (type, enabled) => applySwitch({ type, enabled }))
  })

  it('groups the types by first category, with "other" last', async () => {
    await openPage()

    expect(screen.getAllByRole('heading', { level: 2 }).map((heading) => heading.textContent)).toEqual([
      'Chat', 'Media', 'Push', 'zebra', 'Other',
    ])
    expect(shownTypes()).toEqual(['discord', 'matrix', 'notifiarr', 'gotify', 'zulu', 'custom'])
  })

  it('shows the saved count and the state of each type', async () => {
    await openPage()

    expect(row('discord').getByText('1 saved provider')).toBeInTheDocument()
    expect(row('gotify').getByText('2 saved providers')).toBeInTheDocument()
    expect(row('matrix').getByText('0 saved providers')).toBeInTheDocument()
    expect(row('gotify').getByRole('switch', { name: 'Gotify' })).toBeChecked()
    expect(row('matrix').getByRole('switch', { name: 'Matrix' })).not.toBeChecked()
  })

  it.each([
    ['display name, ignoring case', ' MEDIA B', ['notifiarr'], '1 type'],
    ['type', 'notifiarr', ['notifiarr'], '1 type'],
    ['any category', 'chat', ['discord', 'matrix', 'notifiarr'], '3 types'],
    ['the fallback category', 'other', ['custom'], '1 type'],
  ])('filters by %s and announces the count', async (_case, query, expected, count) => {
    const user = await openPage()
    expect(screen.getByRole('status')).toHaveTextContent('6 types')

    await user.type(search(), query)

    expect(shownTypes()).toEqual(expected)
    expect(screen.getByRole('status')).toHaveTextContent(count)
  })

  it('shows an empty state when nothing matches', async () => {
    const user = await openPage()
    await user.type(search(), 'not-a-real-provider')

    expect(screen.getByText('No provider types match')).toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent('0 types')
    expect(screen.queryByRole('list')).not.toBeInTheDocument()

    await user.clear(search())
    expect(screen.getByRole('status')).toHaveTextContent('6 types')
  })

  it.each([
    ['on', 'matrix', true],
    ['off without saved providers', 'custom', false],
  ])('switches a type %s without asking', async (_case, type, enabled) => {
    const user = await openPage()
    await user.click(row(type).getByRole('switch'))

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(setProviderTypeEnabled).toHaveBeenCalledExactlyOnceWith(type, enabled)
    await waitFor(() => expect(getProviderTypes).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(row(type).getByRole('switch')).toHaveAttribute('aria-busy', 'false'))
    expect((row(type).getByRole('switch') as HTMLInputElement).checked).toBe(enabled)
  })

  it('switches a type with saved providers on without asking', async () => {
    applySwitch({ type: 'gotify', enabled: false })
    const user = await openPage()
    await user.click(row('gotify').getByRole('switch'))

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(setProviderTypeEnabled).toHaveBeenCalledExactlyOnceWith('gotify', true)
  })

  it('asks before switching off a type with saved providers, then switches it off', async () => {
    const user = await openPage()
    await user.click(row('gotify').getByRole('switch'))

    const dialog = screen.getByRole('dialog', { name: 'Switch off Gotify?' })
    expect(dialog).toHaveAccessibleDescription(
      '2 saved providers will stop sending. They are kept and can send again when you switch this back on.',
    )
    expect(setProviderTypeEnabled).not.toHaveBeenCalled()

    await user.click(within(dialog).getByRole('button', { name: 'Switch off' }))

    expect(setProviderTypeEnabled).toHaveBeenCalledExactlyOnceWith('gotify', false)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    await waitFor(() => expect(row('gotify').getByRole('switch')).toHaveAttribute('aria-busy', 'false'))
    expect(row('gotify').getByRole('switch')).not.toBeChecked()
  })

  it('leaves the type on, sends nothing and returns focus to the switch when cancelled', async () => {
    const user = await openPage()
    await user.click(row('discord').getByRole('switch'))

    const dialog = screen.getByRole('dialog', { name: 'Switch off Discord?' })
    expect(dialog).toHaveTextContent('1 saved provider will stop sending.')
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(row('discord').getByRole('switch')).toBeChecked()
    await waitFor(() => expect(row('discord').getByRole('switch')).toHaveFocus())
    expect(setProviderTypeEnabled).not.toHaveBeenCalled()
  })

  it('shows the new state while saving and ignores another click until it is saved', async () => {
    let finish: () => void = () => {}
    vi.mocked(setProviderTypeEnabled).mockImplementation((type, enabled) =>
      new Promise((resolve) => { finish = () => resolve(applySwitch({ type, enabled })) }))
    const user = await openPage()

    await user.click(row('matrix').getByRole('switch'))
    await waitFor(() => expect(row('matrix').getByRole('switch')).toBeChecked())
    await user.click(row('matrix').getByRole('switch'))
    expect(setProviderTypeEnabled).toHaveBeenCalledTimes(1)

    finish()
    await waitFor(() => expect(row('matrix').getByRole('switch')).toHaveAttribute('aria-busy', 'false'))
    expect(row('matrix').getByRole('switch')).toBeChecked()
  })

  it('shows the error of a failed switch and puts the switch back', async () => {
    vi.mocked(setProviderTypeEnabled).mockRejectedValue(new Error('Unsupported provider type'))
    const user = await openPage()
    await user.click(row('matrix').getByRole('switch'))

    await waitFor(() => expect(toast.error).toHaveBeenCalledWith('Unsupported provider type'))
    await waitFor(() => expect(row('matrix').getByRole('switch')).not.toBeChecked())
  })

  it('says it is loading, then that the types could not be loaded', async () => {
    vi.mocked(getProviderTypes).mockRejectedValue(new Error('offline'))
    renderWithQueryClient(<NotificationProviderTypes />)

    expect(screen.getByText('Loading...')).toBeInTheDocument()
    expect(await screen.findByRole('alert')).toHaveTextContent('Could not load the provider types. Try again later.')
    expect(screen.queryByRole('searchbox')).not.toBeInTheDocument()
  })
})
