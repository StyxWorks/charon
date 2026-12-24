import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { PrivateNetworkCard } from '../PrivateNetworkCard'

const hookState = vi.hoisted(() => ({
  query: { data: undefined as { allow_private_destinations: boolean } | undefined, isLoading: false, isError: false, isSuccess: true },
  mutation: { mutate: vi.fn(), isPending: false },
}))

vi.mock('../../../hooks/useNotificationNetworkSettings', () => ({
  useNotificationNetworkSettings: () => hookState.query,
  useUpdateNotificationNetworkSettings: () => hookState.mutation,
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

const SWITCH_NAME = 'notificationProviders.privateNetwork.switchLabel'

describe('PrivateNetworkCard', () => {
  beforeEach(() => {
    hookState.query = { data: { allow_private_destinations: false }, isLoading: false, isError: false, isSuccess: true }
    hookState.mutation = { mutate: vi.fn(), isPending: false }
  })

  it('renders the title, description and an off switch for admins', () => {
    render(<PrivateNetworkCard isAdmin />)

    expect(screen.getByTestId('private-network-card')).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 3, name: 'notificationProviders.privateNetwork.title' })).toBeInTheDocument()
    expect(screen.getByText('notificationProviders.privateNetwork.description')).toBeInTheDocument()
    const toggle = screen.getByRole('switch', { name: SWITCH_NAME })
    expect(toggle).not.toBeChecked()
    expect(toggle).toBeEnabled()
    expect(screen.queryByTestId('private-network-admin-only')).not.toBeInTheDocument()
  })

  it('calls the mutation with the new value when an admin toggles the switch', async () => {
    const user = userEvent.setup()
    render(<PrivateNetworkCard isAdmin />)

    await user.click(screen.getByRole('switch', { name: SWITCH_NAME }))

    expect(hookState.mutation.mutate).toHaveBeenCalledWith({ allow_private_destinations: true })
  })

  it('reflects an on value', () => {
    hookState.query = { data: { allow_private_destinations: true }, isLoading: false, isError: false, isSuccess: true }
    render(<PrivateNetworkCard isAdmin />)

    expect(screen.getByRole('switch', { name: SWITCH_NAME })).toBeChecked()
  })

  it('disables the switch while the update is pending', () => {
    hookState.mutation = { mutate: vi.fn(), isPending: true }
    render(<PrivateNetworkCard isAdmin />)

    expect(screen.getByRole('switch', { name: SWITCH_NAME })).toBeDisabled()
  })

  it('shows a read-only switch with the current value and the admin-only note for standard users', async () => {
    const user = userEvent.setup()
    hookState.query = { data: { allow_private_destinations: true }, isLoading: false, isError: false, isSuccess: true }
    render(<PrivateNetworkCard isAdmin={false} />)

    const toggle = screen.getByRole('switch', { name: SWITCH_NAME })
    expect(toggle).toBeChecked()
    expect(toggle).toBeDisabled()
    expect(screen.getByText('notificationProviders.privateNetwork.adminOnly')).toBeInTheDocument()

    await user.click(toggle)
    expect(hookState.mutation.mutate).not.toHaveBeenCalled()
  })

  it('shows a skeleton instead of the switch while loading', () => {
    hookState.query = { data: undefined, isLoading: true, isError: false, isSuccess: false }
    render(<PrivateNetworkCard isAdmin />)

    expect(screen.getByTestId('private-network-loading')).toBeInTheDocument()
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
  })

  it('shows an inline message and hides the switch when the query fails', async () => {
    hookState.query = { data: undefined, isLoading: false, isError: true, isSuccess: false }
    render(<PrivateNetworkCard isAdmin />)

    expect(await screen.findByTestId('private-network-error')).toBeInTheDocument()
    expect(screen.getByText('notificationProviders.privateNetwork.loadFailed')).toBeInTheDocument()
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
  })
})
