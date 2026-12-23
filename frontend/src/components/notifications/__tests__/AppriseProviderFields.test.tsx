import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useForm } from 'react-hook-form'
import { beforeEach, describe, it, expect, vi } from 'vitest'

import { AppriseProviderFields, type AppriseProviderFormValues } from '../AppriseProviderFields'
import { BLANK_APPRISE_AUTH, EMPTY_APPRISE_SETTINGS } from '../appriseSettings'

import type { NotificationProvider } from '../../../api/notifications'

const networkSettingsMock = vi.hoisted(() => vi.fn<() => { data: { allow_private_destinations: boolean } | undefined }>())

vi.mock('../../../hooks/useNotificationNetworkSettings', () => ({
  useNotificationNetworkSettings: () => networkSettingsMock(),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => key,
  }),
}))

const onSubmitSpy = vi.fn<(values: AppriseProviderFormValues) => void>()

const Harness = ({ initialData }: { initialData?: Partial<NotificationProvider> }) => {
  const { register, control, handleSubmit, formState: { errors } } = useForm<AppriseProviderFormValues>({
    defaultValues: {
      apprise: { ...EMPTY_APPRISE_SETTINGS, ...initialData?.apprise },
      apprise_auth: { ...BLANK_APPRISE_AUTH },
    },
  })
  return (
    <form onSubmit={handleSubmit((values) => onSubmitSpy(values))}>
      <AppriseProviderFields
        register={register}
        control={control}
        errors={errors}
        initialData={initialData}
      />
      <button type="submit">submit</button>
    </form>
  )
}

const storedProvider: Partial<NotificationProvider> = {
  id: 'provider-apprise',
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

const mountFields = (initialData?: Partial<NotificationProvider>) => {
  render(<Harness initialData={initialData} />)
  return userEvent.setup({ delay: null })
}

/** Fills the two required fields with values that pass validation, so tests can isolate one rule. */
const fillRequired = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.type(screen.getByTestId('provider-apprise-base-url'), 'https://apprise.example.com')
  await user.type(screen.getByTestId('provider-apprise-config-key'), 'team')
}

describe('AppriseProviderFields', () => {
  beforeEach(() => {
    onSubmitSpy.mockReset()
    networkSettingsMock.mockReturnValue({ data: { allow_private_destinations: false } })
  })

  it('renders the intro, server URL and config key, with the shared test ids', () => {
    mountFields()

    expect(screen.getByTestId('provider-apprise-intro')).toBeInTheDocument()
    expect(screen.getByTestId('provider-apprise-base-url')).toBeInTheDocument()
    expect(screen.getByTestId('provider-apprise-config-key')).toBeInTheDocument()
    expect(screen.queryByTestId('provider-apprise-auth-clear')).not.toBeInTheDocument()
  })

  it('keeps the Advanced section closed by default and renders its controls inside it', () => {
    mountFields()

    const advanced = screen.getByTestId('provider-apprise-advanced')
    expect(advanced).not.toHaveAttribute('open')
    expect(within(advanced).getByTestId('provider-apprise-tag')).toBeInTheDocument()
    expect(within(advanced).getByTestId('provider-apprise-notify-type')).toBeInTheDocument()
    expect(within(advanced).getByTestId('provider-apprise-format')).toBeInTheDocument()
    expect(within(advanced).getByTestId('provider-apprise-auth-username')).toHaveAttribute('autocomplete', 'off')
    expect(within(advanced).getByTestId('provider-apprise-auth-password')).toHaveAttribute('type', 'password')
    expect(within(advanced).getByTestId('provider-apprise-auth-password')).toHaveAttribute('autocomplete', 'new-password')
  })

  it('offers the message type and format options', () => {
    mountFields()

    const notifyType = screen.getByTestId('provider-apprise-notify-type') as HTMLSelectElement
    const format = screen.getByTestId('provider-apprise-format') as HTMLSelectElement
    expect(Array.from(notifyType.options).map((option) => option.value)).toEqual(['', 'info', 'success', 'warning', 'failure'])
    expect(Array.from(format.options).map((option) => option.value)).toEqual(['', 'text', 'markdown', 'html'])
  })

  it('requires the server URL and the config key', async () => {
    const user = mountFields()

    await user.click(screen.getByRole('button', { name: 'submit' }))

    expect(screen.getByTestId('provider-apprise-base-url-error')).toHaveTextContent('errors.required')
    expect(screen.getByTestId('provider-apprise-config-key-error')).toHaveTextContent('errors.required')
    expect(screen.getByTestId('provider-apprise-base-url')).toHaveAttribute('aria-invalid', 'true')
    expect(onSubmitSpy).not.toHaveBeenCalled()
  })

  it('refuses a non-http server URL with the generic invalid message', async () => {
    const user = mountFields()
    await user.type(screen.getByTestId('provider-apprise-base-url'), 'ftp://apprise.example.com')
    await user.type(screen.getByTestId('provider-apprise-config-key'), 'team')

    await user.click(screen.getByRole('button', { name: 'submit' }))

    expect(screen.getByTestId('provider-apprise-base-url-error')).toHaveTextContent('notificationProviders.appriseBaseUrlInvalid')
  })

  it('shows the private-network message for plain http while the setting is off', async () => {
    const user = mountFields()
    await user.type(screen.getByTestId('provider-apprise-base-url'), 'http://192.168.1.20:8000')
    await user.type(screen.getByTestId('provider-apprise-config-key'), 'team')

    await user.click(screen.getByRole('button', { name: 'submit' }))

    expect(screen.getByTestId('provider-apprise-base-url-error')).toHaveTextContent('notificationProviders.providerBaseUrlPrivateNetworkOff')
    expect(onSubmitSpy).not.toHaveBeenCalled()
  })

  it('accepts plain http once the private-network setting is on', async () => {
    networkSettingsMock.mockReturnValue({ data: { allow_private_destinations: true } })
    const user = mountFields()
    await user.type(screen.getByTestId('provider-apprise-base-url'), 'http://192.168.1.20:8000')
    await user.type(screen.getByTestId('provider-apprise-config-key'), 'team')

    await user.click(screen.getByRole('button', { name: 'submit' }))

    await waitFor(() => expect(onSubmitSpy).toHaveBeenCalledTimes(1))
    expect(screen.queryByTestId('provider-apprise-base-url-error')).not.toBeInTheDocument()
  })

  it('refuses an invalid config key with its own message', async () => {
    const user = mountFields()
    await fillRequired(user)
    await user.clear(screen.getByTestId('provider-apprise-config-key'))
    await user.type(screen.getByTestId('provider-apprise-config-key'), 'bad key')

    await user.click(screen.getByRole('button', { name: 'submit' }))

    expect(screen.getByTestId('provider-apprise-config-key-error')).toHaveTextContent('notificationProviders.appriseConfigKeyInvalid')
  })

  it('refuses a tag longer than 256 characters', async () => {
    const user = mountFields()
    await fillRequired(user)
    await user.click(screen.getByText('notificationProviders.appriseAdvanced'))
    await user.type(screen.getByTestId('provider-apprise-tag'), 'a'.repeat(257))

    await user.click(screen.getByRole('button', { name: 'submit' }))

    expect(screen.getByTestId('provider-apprise-tag-error')).toHaveTextContent('notificationProviders.appriseTagInvalid')
  })

  it('reports one half of the Basic Auth pair as a pair error', async () => {
    const user = mountFields()
    await fillRequired(user)
    await user.type(screen.getByTestId('provider-apprise-auth-username'), 'alice')

    await user.click(screen.getByRole('button', { name: 'submit' }))

    expect(screen.getByTestId('provider-apprise-auth-error')).toHaveTextContent('notificationProviders.appriseBasicAuthPairError')
    expect(onSubmitSpy).not.toHaveBeenCalled()
  })

  it('submits a valid Basic Auth pair in the form-only fields', async () => {
    const user = mountFields()
    await fillRequired(user)
    await user.type(screen.getByTestId('provider-apprise-auth-username'), 'alice')
    await user.type(screen.getByTestId('provider-apprise-auth-password'), 'p:q')

    await user.click(screen.getByRole('button', { name: 'submit' }))

    await waitFor(() => expect(onSubmitSpy).toHaveBeenCalledTimes(1))
    const values = onSubmitSpy.mock.calls[0][0]
    expect(values.apprise_auth).toEqual({ username: 'alice', password: 'p:q' })
    expect(values.apprise).toMatchObject({ base_url: 'https://apprise.example.com', config_key: 'team' })
  })

  it('shows the stored-credentials hint and keeps the password blank when the origin is unchanged', () => {
    mountFields(storedProvider)

    expect(screen.getByTestId('provider-apprise-base-url')).toHaveValue('https://apprise.example.com')
    expect(screen.getByTestId('provider-apprise-auth-stored')).toBeInTheDocument()
    expect(screen.getByTestId('provider-apprise-auth-clear')).not.toBeChecked()
    expect(screen.queryByTestId('provider-apprise-auth-reenter-hint')).not.toBeInTheDocument()
    expect(screen.getByTestId('provider-apprise-advanced')).not.toHaveAttribute('open')
  })

  it('disables both Basic Auth inputs when removing the stored credentials, and does not require them', async () => {
    const user = mountFields(storedProvider)

    await user.click(screen.getByTestId('provider-apprise-auth-clear'))

    expect(screen.getByTestId('provider-apprise-auth-clear')).toBeChecked()
    expect(screen.getByTestId('provider-apprise-auth-username')).toBeDisabled()
    expect(screen.getByTestId('provider-apprise-auth-password')).toBeDisabled()

    await user.click(screen.getByRole('button', { name: 'submit' }))

    await waitFor(() => expect(onSubmitSpy).toHaveBeenCalledTimes(1))
    expect(onSubmitSpy.mock.calls[0][0].clear_token).toBe(true)
    expect(onSubmitSpy.mock.calls[0][0].apprise).not.toHaveProperty('clear_basic_auth')
  })

  it('asks for the credentials again when the scheme changes on the same host', async () => {
    networkSettingsMock.mockReturnValue({ data: { allow_private_destinations: true } })
    const user = mountFields(storedProvider)

    await user.clear(screen.getByTestId('provider-apprise-base-url'))
    await user.type(screen.getByTestId('provider-apprise-base-url'), 'http://apprise.example.com')

    expect(screen.getByTestId('provider-apprise-auth-reenter-hint')).toBeInTheDocument()
    expect(screen.queryByTestId('provider-apprise-auth-stored')).not.toBeInTheDocument()
    expect(screen.getByTestId('provider-apprise-advanced')).toHaveAttribute('open')

    await user.click(screen.getByRole('button', { name: 'submit' }))

    expect(screen.getByTestId('provider-apprise-auth-error')).toHaveTextContent('notificationProviders.appriseBasicAuthReenterError')
    expect(onSubmitSpy).not.toHaveBeenCalled()
  })

  it('asks for the credentials again when the host changes', async () => {
    const user = mountFields(storedProvider)

    await user.clear(screen.getByTestId('provider-apprise-base-url'))
    await user.type(screen.getByTestId('provider-apprise-base-url'), 'https://other.example.com')

    expect(screen.getByTestId('provider-apprise-auth-reenter-hint')).toBeInTheDocument()
  })

  it('does not ask for the credentials again when only the default port is added', () => {
    mountFields(storedProvider)

    // One change event, so intermediate partial ports (which are a different origin) are not seen.
    fireEvent.change(screen.getByTestId('provider-apprise-base-url'), { target: { value: 'https://apprise.example.com:443' } })

    expect(screen.queryByTestId('provider-apprise-auth-reenter-hint')).not.toBeInTheDocument()
    expect(screen.getByTestId('provider-apprise-auth-stored')).toBeInTheDocument()
    expect(screen.getByTestId('provider-apprise-advanced')).not.toHaveAttribute('open')
  })
})
