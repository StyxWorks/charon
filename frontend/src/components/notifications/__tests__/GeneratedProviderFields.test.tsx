import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useForm } from 'react-hook-form'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { makeProviderType, makeSetting } from '../../../test-utils/notificationProviderTypes'
import { GeneratedProviderFields } from '../GeneratedProviderFields'
import { buildSettingsRequest, initialGroupChoices, initialSettingValues, type ProviderFormValues } from '../generatedSettings'

import type { NotificationProviderType, ProviderSetting } from '../../../api/notificationProviderTypes'
import type { NotificationProvider } from '../../../api/notifications'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: { value?: string }) => (options?.value === undefined ? key : `${key}:${options.value}`),
  }),
}))

const onSubmit = vi.fn()

const Harness = ({ type, provider }: { type: NotificationProviderType; provider?: Partial<NotificationProvider> }) => {
  const { register, control, handleSubmit, formState: { errors } } = useForm<ProviderFormValues>({
    defaultValues: {
      settings: initialSettingValues(type, provider),
      setting_groups: initialGroupChoices(type, provider),
      cleared_settings: {},
    },
  })
  return (
    <form onSubmit={handleSubmit((data) => onSubmit(buildSettingsRequest(type, data, provider?.stored_secrets ?? [])))}>
      <GeneratedProviderFields type={type} register={register} control={control} errors={errors} initialData={provider} />
      <button type="submit">save</button>
    </form>
  )
}

const renderSettings = (settings: ProviderSetting[], provider?: Partial<NotificationProvider>, exactlyOne: string[][] = []) =>
  render(<Harness type={makeProviderType({ type: 'invented', settings, exactly_one: exactlyOne })} provider={provider} />)

const field = (key: string) => screen.getByTestId(`provider-setting-${key}`)
const queryNote = (key: string, note: string) => screen.queryByTestId(`provider-setting-${key}-${note}`)

describe('GeneratedProviderFields', () => {
  let user: ReturnType<typeof userEvent.setup>
  const save = () => user.click(screen.getByRole('button', { name: 'save' }))

  beforeEach(() => {
    vi.clearAllMocks()
    user = userEvent.setup({ delay: null })
  })

  it('draws a control for every setting type and submits typed values', async () => {
    renderSettings([
      makeSetting({ key: 'text', label: 'Text' }),
      makeSetting({ key: 'address', label: 'Address', type: 'url' }),
      makeSetting({ key: 'note', label: 'Note', type: 'multiline' }),
      makeSetting({ key: 'level', label: 'Level', type: 'select', choices: [{ value: 'hi', label: 'High' }] }),
      makeSetting({ key: 'items', label: 'Items', type: 'list' }),
      makeSetting({ key: 'count', label: 'Count', type: 'number' }),
      makeSetting({ key: 'flag', label: 'Flag', type: 'bool' }),
    ])

    for (const [label, key] of [['Text', 'text'], ['Address', 'address'], ['Note', 'note'], ['Level', 'level'], ['Items', 'items'], ['Count', 'count'], ['Flag', 'flag']]) {
      expect(screen.getByLabelText(label)).toBe(field(key))
    }
    expect(field('address')).toHaveAttribute('inputmode', 'url')
    expect(field('note').tagName).toBe('TEXTAREA')
    expect(field('count')).toHaveAttribute('type', 'number')
    expect(field('count')).toHaveAttribute('step', '1')
    expect(within(field('level')).getAllByRole('option').map((option) => option.textContent)).toEqual([
      'notificationProviders.pingletDefaultOption',
      'High',
    ])
    expect(queryNote('items', 'list-help')).toBeInTheDocument()

    await user.type(field('text'), 'hello')
    await user.type(field('address'), 'https://a.example.com')
    await user.type(field('note'), 'one{enter}two ')
    await user.selectOptions(field('level'), 'hi')
    await user.type(field('items'), 'a{enter}b')
    await user.type(field('count'), '7')
    await user.click(field('flag'))
    await save()

    expect(onSubmit).toHaveBeenCalledWith({
      settings: { text: 'hello', address: 'https://a.example.com', note: 'one\ntwo ', level: 'hi', items: ['a', 'b'], count: 7, flag: true },
      clear_settings: [],
    })
  })

  it('offers no blank option for a required select', () => {
    renderSettings([makeSetting({ key: 'level', type: 'select', required: true, choices: [{ value: 'hi', label: 'High' }] })])
    expect(within(field('level')).getAllByRole('option')).toHaveLength(1)
    expect(field('level')).toHaveValue('hi')
  })

  it('shows help, example and default, and links them to the control', async () => {
    renderSettings([
      makeSetting({ key: 'name', help: 'Some help', example: 'Backup server', default: 'Charon' }),
      makeSetting({ key: 'level', type: 'select', default: 'hi', choices: [{ value: 'hi', label: 'High' }] }),
      makeSetting({ key: 'bare' }),
    ])

    expect(field('name')).toHaveAttribute('placeholder', 'Backup server')
    expect(field('name')).toHaveAccessibleDescription('Some help notificationProviders.settingDefault:Charon')
    expect(queryNote('level', 'default')).toHaveTextContent('notificationProviders.settingDefault:High')
    expect(field('bare')).not.toHaveAttribute('aria-describedby')

    await user.type(field('name'), 'x')
    expect(queryNote('name', 'default')).not.toBeInTheDocument()
  })

  it('refuses a missing required value, a bad address and a fraction, each on its field', async () => {
    renderSettings([
      makeSetting({ key: 'name', label: 'Name', required: true }),
      makeSetting({ key: 'address', type: 'url', required: true }),
      makeSetting({ key: 'other', type: 'url' }),
      makeSetting({ key: 'secret_number', type: 'number', secret: true }),
    ])
    expect(screen.getByLabelText('Name *')).toBe(field('name'))

    await user.type(field('other'), 'ftp://a.example.com')
    await user.type(field('secret_number'), '1.5')
    await save()

    expect(await screen.findByTestId('provider-setting-name-error')).toHaveTextContent('errors.required')
    expect(field('name')).toHaveAccessibleDescription('errors.required')
    expect(field('name')).toHaveAttribute('aria-invalid', 'true')
    expect(queryNote('address', 'error')).toHaveTextContent('notificationProviders.urlRequired')
    expect(queryNote('other', 'error')).toHaveTextContent('notificationProviders.invalidUrl')
    expect(queryNote('secret_number', 'error')).toHaveTextContent('notificationProviders.settingWholeNumber')
    expect(onSubmit).not.toHaveBeenCalled()
  })

  it('takes the schemes the server names for an address, and no others', async () => {
    renderSettings([makeSetting({ key: 'broker', type: 'url', required: true, schemes: ['mqtts', 'mqtt'] })])

    await user.type(field('broker'), 'https://broker.example.com')
    await save()
    expect(await screen.findByTestId('provider-setting-broker-error')).toHaveTextContent(
      'notificationProviders.settingAddressSchemes:mqtts://, mqtt://',
    )
    expect(onSubmit).not.toHaveBeenCalled()

    await user.clear(field('broker'))
    await user.type(field('broker'), 'mqtts://broker.example.com')
    await save()
    expect(onSubmit).toHaveBeenCalledWith({ settings: { broker: 'mqtts://broker.example.com' }, clear_settings: [] })
  })

  describe('secrets', () => {
    it('masks a new secret, can show it, and does not mention a saved value', async () => {
      renderSettings([makeSetting({ key: 'token', secret: true, required: true, example: 'fake' })])

      expect(field('token')).toHaveAttribute('type', 'password')
      expect(field('token')).toHaveAttribute('autocomplete', 'new-password')
      expect(field('token')).toHaveAttribute('placeholder', 'fake')
      expect(queryNote('token', 'stored')).not.toBeInTheDocument()

      await user.click(screen.getByRole('button', { name: 'Show password' }))
      expect(field('token')).toHaveAttribute('type', 'text')
    })

    it('accepts a blank required secret that is saved, and does not offer to remove it', async () => {
      renderSettings([makeSetting({ key: 'token', secret: true, required: true })], { stored_secrets: ['token'] })

      expect(field('token')).toHaveValue('')
      expect(queryNote('token', 'stored')).toHaveTextContent('notificationProviders.settingStored')
      expect(queryNote('token', 'clear')).not.toBeInTheDocument()

      await save()
      expect(onSubmit).toHaveBeenCalledWith({ settings: {}, clear_settings: [] })
    })

    it('removes an optional saved secret', async () => {
      renderSettings([makeSetting({ key: 'token', label: 'Token', secret: true })], { stored_secrets: ['token'] })

      const remove = screen.getByRole('checkbox', { name: 'notificationProviders.settingClear' })
      expect(remove).toHaveAccessibleDescription('Token')
      await user.click(remove)
      expect(field('token')).toBeDisabled()
      expect(queryNote('token', 'stored')).not.toBeInTheDocument()

      await save()
      expect(onSubmit).toHaveBeenCalledWith({ settings: {}, clear_settings: ['token'] })
    })

    it.each(['multiline', 'list'] as const)('draws a secret %s as a text area that stays blank', (type) => {
      renderSettings([makeSetting({ key: 'keys', type, secret: true })], { stored_secrets: ['keys'] })
      expect(field('keys').tagName).toBe('TEXTAREA')
      expect(field('keys')).toHaveValue('')
      expect(queryNote('keys', 'stored')).toBeInTheDocument()
    })

    it('says that a saved secret is needed again once the address points to another server', async () => {
      const settings = [
        makeSetting({ key: 'address', type: 'url', destination: true, required: true }),
        makeSetting({ key: 'token', secret: true }),
        makeSetting({ key: 'unsaved', secret: true }),
      ]
      renderSettings(settings, { settings: { address: 'https://a.example.com' }, stored_secrets: ['token'] })
      expect(queryNote('token', 'reenter-hint')).not.toBeInTheDocument()

      await user.clear(field('address'))
      await user.type(field('address'), 'https://b.example.com')
      expect(queryNote('token', 'reenter-hint')).toHaveTextContent('notificationProviders.settingReenterHint')
      expect(queryNote('token', 'stored')).not.toBeInTheDocument()
      expect(queryNote('unsaved', 'reenter-hint')).not.toBeInTheDocument()

      // Removing the secret answers the question too.
      await user.click(screen.getByTestId('provider-setting-token-clear'))
      expect(queryNote('token', 'reenter-hint')).not.toBeInTheDocument()
    })
  })

  describe('Advanced section', () => {
    it('is left out when no setting is advanced', () => {
      renderSettings([makeSetting({ key: 'name' })])
      expect(screen.queryByTestId('provider-invented-advanced')).not.toBeInTheDocument()
    })

    it('is closed until a field in it has an error, and can then be closed again', async () => {
      renderSettings([makeSetting({ key: 'name' }), makeSetting({ key: 'hook', type: 'url', advanced: true, required: true })])
      const advanced = screen.getByTestId('provider-invented-advanced')
      expect(advanced).not.toHaveAttribute('open')
      expect(within(advanced).queryByTestId('provider-setting-name')).not.toBeInTheDocument()

      await save()
      expect(await within(advanced).findByTestId('provider-setting-hook-error')).toBeInTheDocument()
      expect(advanced).toHaveAttribute('open')

      await user.click(within(advanced).getByText('notificationProviders.pingletAdvanced'))
      expect(advanced).not.toHaveAttribute('open')
    })
  })

  describe('groups of alternatives', () => {
    const settings = [
      makeSetting({ key: 'name' }),
      makeSetting({ key: 'token', label: 'Token', secret: true }),
      makeSetting({ key: 'webhook', label: 'Webhook', type: 'url', secret: true, destination: true, advanced: true }),
    ]
    const group = [['token', 'webhook', 'not_offered']]

    it('shows and requires only the chosen one', async () => {
      renderSettings(settings, undefined, group)
      expect(screen.getByRole('group', { name: 'notificationProviders.settingChooseOne' })).toBeInTheDocument()
      expect(screen.getAllByRole('radio')).toHaveLength(2)
      expect(screen.getByRole('radio', { name: 'Token' })).toBeChecked()
      expect(field('token')).toBeInTheDocument()
      expect(screen.queryByTestId('provider-setting-webhook')).not.toBeInTheDocument()

      await save()
      expect(await screen.findByTestId('provider-setting-token-error')).toBeInTheDocument()

      // The error of the field that is gone does not block the save.
      await user.click(screen.getByRole('radio', { name: 'Webhook' }))
      expect(screen.queryByTestId('provider-setting-token')).not.toBeInTheDocument()
      await user.type(field('webhook'), 'https://a.example.com')
      await save()
      expect(onSubmit).toHaveBeenCalledWith({ settings: { webhook: 'https://a.example.com' }, clear_settings: [] })
    })

    it('starts on the saved one, and removes it when another one is filled in', async () => {
      renderSettings(settings, { stored_secrets: ['webhook'] }, group)
      expect(screen.getByRole('radio', { name: 'Webhook' })).toBeChecked()
      expect(queryNote('webhook', 'clear')).not.toBeInTheDocument()

      await user.click(screen.getByRole('radio', { name: 'Token' }))
      await user.type(field('token'), 'abc')
      await save()
      expect(onSubmit).toHaveBeenCalledWith({ settings: { token: 'abc' }, clear_settings: ['webhook'] })
    })

    it('goes into Advanced only when every alternative is advanced', () => {
      renderSettings(settings.map((setting) => ({ ...setting, advanced: true })), undefined, [['token', 'webhook']])
      expect(within(screen.getByTestId('provider-invented-advanced')).getAllByRole('radio')).toHaveLength(2)
    })
  })
})
