import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AxiosError, type AxiosResponse } from 'axios'
import { MemoryRouter } from 'react-router'
import { vi, describe, it, expect, beforeEach } from 'vitest'

import client from '../../api/client'
import * as featureFlagsApi from '../../api/featureFlags'
import * as settingsApi from '../../api/settings'
import { LanguageProvider } from '../../context/LanguageContext'
import { toast } from '../../utils/toast'
import SystemSettings from '../SystemSettings'

// Note: react-i18next mock is provided globally by src/test/setup.ts

// Mock API modules
vi.mock('../../api/settings', () => ({
  getSettings: vi.fn(),
  updateSetting: vi.fn(),
  patchConfig: vi.fn(),
  validatePublicURL: vi.fn(),
  testPublicURL: vi.fn(),
}))

vi.mock('../../utils/toast', () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

// Mutable auth state so tests can exercise the admin-only Database link.
let mockUser: { role: string } | undefined

vi.mock('../../hooks/useAuth', () => ({
  useAuth: () => ({ user: mockUser }),
}))

vi.mock('../../api/featureFlags', () => ({
  getFeatureFlags: vi.fn(),
  updateFeatureFlags: vi.fn(),
}))

vi.mock('../../api/client', () => ({
  default: {
    get: vi.fn(),
    post: vi.fn(),
  },
}))

const createQueryClient = () =>
  new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })

const renderWithProviders = (ui: React.ReactNode) => {
  const queryClient = createQueryClient()
  return render(
    <QueryClientProvider client={queryClient}>
      <LanguageProvider>
        <MemoryRouter>{ui}</MemoryRouter>
      </LanguageProvider>
    </QueryClientProvider>
  )
}

describe('SystemSettings', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockUser = { role: 'admin' }

    // Default mock responses
    vi.mocked(settingsApi.getSettings).mockResolvedValue({
      'caddy.ssl_provider': 'auto',
      'caddy.keepalive_idle': '',
      'caddy.keepalive_count': '',
      'ui.domain_link_behavior': 'new_tab',
      'security.cerberus.enabled': 'false',
    })

    vi.mocked(featureFlagsApi.getFeatureFlags).mockResolvedValue({
      'feature.cerberus.enabled': false,
      'feature.crowdsec.console_enrollment': false,
      'feature.uptime.enabled': false,
    })

    vi.mocked(client.get).mockResolvedValue({
      data: {
        status: 'ok',
        service: 'charon',
        version: '0.1.0',
        git_commit: 'abc123',
        build_time: '2025-01-01T00:00:00Z',
      },
    })
  })

  describe('SSL Provider Selection', () => {
    it('renders SSL Provider label', async () => {
      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('SSL Provider')).toBeTruthy()
      })
    })

    it('displays the correct help text for SSL provider', async () => {
      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText(/Choose the Certificate Authority/i)).toBeTruthy()
      })
    })

    it('renders the SSL provider select trigger', async () => {
      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('SSL Provider')).toBeTruthy()
      })

      // Radix UI Select uses a button as the trigger
      const selectTrigger = screen.getByRole('combobox', { name: /ssl provider/i })
      expect(selectTrigger).toBeTruthy()
    })

    it('displays Auto as default selection', async () => {
      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('Auto (Recommended)')).toBeTruthy()
      })
    })
  })

  describe('General Settings', () => {
    it('renders the page title', async () => {
      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('System Settings')).toBeTruthy()
      })
    })

    it('loads keepalive settings when present', async () => {
      vi.mocked(settingsApi.getSettings).mockResolvedValue({
        'caddy.ssl_provider': 'auto',
        'caddy.keepalive_idle': '2m',
        'caddy.keepalive_count': '5',
        'ui.domain_link_behavior': 'new_tab',
      })

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        const keepaliveIdleInput = screen.getByLabelText('Keepalive Idle (Optional)') as HTMLInputElement
        const keepaliveCountInput = screen.getByLabelText('Keepalive Count (Optional)') as HTMLInputElement
        expect(keepaliveIdleInput.value).toBe('2m')
        expect(keepaliveCountInput.value).toBe('5')
      })
    })

    it('renders keepalive controls in General settings', async () => {
      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByLabelText('Keepalive Idle (Optional)')).toBeInTheDocument()
        expect(screen.getByLabelText('Keepalive Count (Optional)')).toBeInTheDocument()
      })
    })

    it('disables save when keepalive values are invalid', async () => {
      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByLabelText('Keepalive Idle (Optional)')).toBeInTheDocument()
      })

      const user = userEvent.setup()
      const keepaliveIdleInput = screen.getByLabelText('Keepalive Idle (Optional)')
      await user.clear(keepaliveIdleInput)
      await user.type(keepaliveIdleInput, 'invalid-duration')

      await waitFor(() => {
        expect(screen.getByText('Enter a valid duration (for example: 30s, 2m, 1h).')).toBeInTheDocument()
      })

      const saveButtons = screen.getAllByRole('button', { name: /Save Settings/i })
      expect(saveButtons[0]).toBeDisabled()
    })
  })

  describe('Saving changed settings', () => {
    const URL_PLACEHOLDER = 'https://charon.example.com'
    let stored: settingsApi.SettingsMap

    /** Serves `initial` as the stored settings; an accepted save updates them like the server does. */
    const seedStored = (initial: settingsApi.SettingsMap) => {
      stored = initial
      vi.mocked(settingsApi.getSettings).mockImplementation(async () => ({ ...stored }))
      vi.mocked(settingsApi.patchConfig).mockImplementation(async (changes) => {
        stored = { ...stored, ...changes }
        return { ...stored }
      })
    }

    const saveButtons = () => screen.getAllByRole('button', { name: 'Save Settings' })
    const idleInput = () => screen.findByLabelText('Keepalive Idle (Optional)')
    const providerSelect = () => screen.getByRole('combobox', { name: /ssl provider/i })

    const selectOption = async (user: ReturnType<typeof userEvent.setup>, trigger: HTMLElement, name: string) => {
      await user.click(trigger)
      await user.click(await screen.findByRole('option', { name }))
    }

    beforeEach(() => {
      vi.mocked(client.post).mockResolvedValue({ data: { valid: true } })
      seedStored({
        'caddy.ssl_provider': 'letsencrypt-staging',
        'caddy.keepalive_idle': '2m',
        'caddy.keepalive_count': '5',
        'ui.domain_link_behavior': 'same_tab',
        'app.public_url': 'https://old.example.com',
      })
    })

    it('sends one request with only the changed fields', async () => {
      const user = userEvent.setup()
      renderWithProviders(<SystemSettings />)

      const idle = await idleInput()
      await waitFor(() => expect(idle).toHaveValue('2m'))
      await user.clear(idle)
      await user.type(idle, ' 30s ')
      await selectOption(user, providerSelect(), "Let's Encrypt (Prod)")
      await user.click(saveButtons()[0])

      await waitFor(() => expect(toast.success).toHaveBeenCalledWith('System settings saved'))
      expect(settingsApi.patchConfig).toHaveBeenCalledTimes(1)
      expect(vi.mocked(settingsApi.patchConfig).mock.calls[0][0]).toEqual({
        'caddy.keepalive_idle': '30s',
        'caddy.ssl_provider': 'letsencrypt-prod',
      })
      expect(settingsApi.updateSetting).not.toHaveBeenCalled()
      expect(idle).toHaveValue('30s')
      expect(saveButtons()[0]).toBeDisabled()
    })

    it('sends every field when all of them changed, from the Application URL card too', async () => {
      const user = userEvent.setup()
      renderWithProviders(<SystemSettings />)

      const idle = await idleInput()
      await waitFor(() => expect(idle).toHaveValue('2m'))
      const count = screen.getByLabelText('Keepalive Count (Optional)')
      const url = screen.getByPlaceholderText(URL_PLACEHOLDER)
      await user.clear(idle)
      await user.clear(count)
      await user.type(count, '7')
      await user.clear(url)
      await user.type(url, 'https://new.example.com')
      await selectOption(user, providerSelect(), 'Auto (Recommended)')
      await selectOption(user, screen.getByRole('combobox', { name: /domain link/i }), 'New Tab (Default)')
      await user.click(saveButtons()[1])

      await waitFor(() => expect(settingsApi.patchConfig).toHaveBeenCalledTimes(1))
      expect(vi.mocked(settingsApi.patchConfig).mock.calls[0][0]).toEqual({
        'caddy.ssl_provider': 'auto',
        'caddy.keepalive_idle': '',
        'caddy.keepalive_count': '7',
        'ui.domain_link_behavior': 'new_tab',
        'app.public_url': 'https://new.example.com',
      })
    })

    it.each([
      ['no saved authority', {}],
      ['a saved authority the form does not know', { 'caddy.ssl_provider': 'unknown' }],
    ])('does not send the shown defaults with %s', async (_name, initial) => {
      seedStored(initial)
      const user = userEvent.setup()
      renderWithProviders(<SystemSettings />)

      const idle = await idleInput()
      expect(providerSelect()).toHaveTextContent('Auto (Recommended)')
      await user.type(idle, '45s')
      await waitFor(() => expect(saveButtons()[0]).toBeEnabled())
      await user.click(saveButtons()[0])

      await waitFor(() => expect(settingsApi.patchConfig).toHaveBeenCalledTimes(1))
      expect(vi.mocked(settingsApi.patchConfig).mock.calls[0][0]).toEqual({ 'caddy.keepalive_idle': '45s' })
    })

    it('sends no request without changes, also after a change is undone', async () => {
      const user = userEvent.setup()
      renderWithProviders(<SystemSettings />)

      const idle = await idleInput()
      await waitFor(() => expect(idle).toHaveValue('2m'))
      for (const button of saveButtons()) expect(button).toBeDisabled()

      await user.type(idle, 's')
      await user.clear(idle)
      await user.type(idle, '2m')

      for (const button of saveButtons()) {
        expect(button).toBeDisabled()
        await user.click(button)
      }
      expect(settingsApi.patchConfig).not.toHaveBeenCalled()
    })

    it('cannot save before the stored settings are known', async () => {
      vi.mocked(settingsApi.getSettings).mockRejectedValue(new Error('unavailable'))
      const user = userEvent.setup()
      renderWithProviders(<SystemSettings />)

      await user.type(await idleInput(), '45s')

      for (const button of saveButtons()) expect(button).toBeDisabled()
    })

    it('refuses to save an invalid keepalive value from the Application URL card', async () => {
      const user = userEvent.setup()
      renderWithProviders(<SystemSettings />)

      const idle = await idleInput()
      await waitFor(() => expect(idle).toHaveValue('2m'))
      await user.type(idle, 'x')
      await user.click(saveButtons()[1])

      await waitFor(() => expect(toast.error).toHaveBeenCalledTimes(1))
      expect(settingsApi.patchConfig).not.toHaveBeenCalled()
    })

    it('shows the reason of a refused save, reads the settings again and keeps the edit', async () => {
      const reason = 'Failed to apply configuration (previous settings kept): boom'
      vi.mocked(settingsApi.patchConfig).mockRejectedValue(new Error(reason))
      const user = userEvent.setup()
      renderWithProviders(<SystemSettings />)

      const idle = await idleInput()
      await waitFor(() => expect(idle).toHaveValue('2m'))
      const readsBefore = vi.mocked(settingsApi.getSettings).mock.calls.length
      await user.clear(idle)
      await user.type(idle, '30s')
      await user.click(saveButtons()[0])

      await waitFor(() =>
        expect(toast.error).toHaveBeenCalledWith(`Failed to save settings: ${reason}`)
      )
      await waitFor(() =>
        expect(vi.mocked(settingsApi.getSettings).mock.calls.length).toBeGreaterThan(readsBefore)
      )
      expect(toast.success).not.toHaveBeenCalled()
      expect(idle).toHaveValue('30s')
      await waitFor(() => expect(saveButtons()[0]).toBeEnabled())
    })

    it('keeps an edit made while the save is running', async () => {
      let finish: (saved: settingsApi.SettingsMap) => void = () => {}
      vi.mocked(settingsApi.patchConfig).mockImplementation(
        () => new Promise((resolve) => { finish = resolve })
      )
      const user = userEvent.setup()
      renderWithProviders(<SystemSettings />)

      const idle = await idleInput()
      await waitFor(() => expect(idle).toHaveValue('2m'))
      const count = screen.getByLabelText('Keepalive Count (Optional)')
      await user.clear(idle)
      await user.type(idle, '30s')
      await user.click(saveButtons()[0])
      await user.clear(count)
      await user.type(count, '9')
      stored = { ...stored, 'caddy.keepalive_idle': '30s' }
      finish(stored)

      await waitFor(() => expect(toast.success).toHaveBeenCalled())
      expect(idle).toHaveValue('30s')
      expect(count).toHaveValue(9)
      expect(saveButtons()[0]).toBeEnabled()
    })

    describe('certificate settings', () => {
      const EMAIL = 'caddy.acme_email'
      const emailField = () => screen.findByRole('textbox', { name: 'ACME Email' })
      const needsEmail = /ZeroSSL needs an email address/
      const freePlan = /free ZeroSSL account holds 3 certificates and no wildcard/
      const untrusted = /Browsers do not trust them/

      it('sends a trimmed ACME email and shows the saved one', async () => {
        seedStored({ [EMAIL]: 'old@example.com' })
        const user = userEvent.setup()
        renderWithProviders(<SystemSettings />)

        const email = await emailField()
        await waitFor(() => expect(email).toHaveValue('old@example.com'))
        expect(email).toHaveAccessibleDescription(/not remove it/)
        await user.clear(email)
        await user.type(email, 'new@example.com ')
        await user.click(saveButtons()[0])

        await waitFor(() => expect(toast.success).toHaveBeenCalled())
        expect(vi.mocked(settingsApi.patchConfig).mock.calls[0][0]).toEqual({ [EMAIL]: 'new@example.com' })
        expect(email).toHaveValue('new@example.com')
      })

      it.each([
        ['acme_email_required', '', 'The ACME email can be changed but not removed.'],
        ['invalid_acme_email', 'a{b@example.com', 'Enter one valid email address, without a name or braces.'],
      ])('translates the refusal %s', async (error_code, typed, text) => {
        seedStored({ [EMAIL]: 'old@example.com' })
        const response = { status: 400, statusText: 'Bad Request', headers: {}, config: {}, data: { error_code } } as AxiosResponse
        vi.mocked(settingsApi.patchConfig).mockRejectedValue(
          new AxiosError('server text', 'ERR_BAD_REQUEST', undefined, undefined, response)
        )
        const user = userEvent.setup()
        renderWithProviders(<SystemSettings />)

        const email = await emailField()
        await waitFor(() => expect(email).toHaveValue('old@example.com'))
        await user.clear(email)
        if (typed) {
          await user.click(email)
          await user.paste(typed)
        }
        await user.click(saveButtons()[0])

        await waitFor(() => expect(toast.error).toHaveBeenCalledWith(`Failed to save settings: ${text}`))
        expect(email).toHaveValue(typed)
      })

      it('shows each warning only for the authority it is about', async () => {
        seedStored({ 'caddy.ssl_provider': 'letsencrypt-staging' })
        const user = userEvent.setup()
        renderWithProviders(<SystemSettings />)

        expect(await screen.findByText(untrusted)).toBeInTheDocument()
        expect(screen.queryByText(freePlan)).not.toBeInTheDocument()

        await selectOption(user, providerSelect(), 'ZeroSSL')
        expect(screen.getByText(freePlan)).toBeInTheDocument()
        expect(screen.getByText(needsEmail)).toBeInTheDocument()
        expect(screen.queryByText(untrusted)).not.toBeInTheDocument()

        await selectOption(user, providerSelect(), "Let's Encrypt (Prod)")
        for (const text of [untrusted, freePlan, needsEmail]) expect(screen.queryByText(text)).not.toBeInTheDocument()
      })

      it('removes the missing email warning when an address is typed', async () => {
        seedStored({ 'caddy.ssl_provider': 'zerossl' })
        const user = userEvent.setup()
        renderWithProviders(<SystemSettings />)

        expect(await screen.findByText(needsEmail)).toBeInTheDocument()
        await user.type(await emailField(), 'certs@example.com')
        expect(screen.queryByText(needsEmail)).not.toBeInTheDocument()
      })

      it('warns about a saved address that cannot be used', async () => {
        seedStored({ 'caddy.ssl_provider': 'zerossl', [EMAIL]: 'certs{x}@example.com' })
        renderWithProviders(<SystemSettings />)

        expect(await screen.findByText(needsEmail)).toBeInTheDocument()
      })

      it.each([
        ['no missing email warning when one is saved', true, 0],
        ['the missing email warning when none is saved', false, 1],
      ])('shows standard users %s, and no email field', async (_name, hasValue, warnings) => {
        mockUser = { role: 'user' }
        seedStored({ 'caddy.ssl_provider': 'zerossl', [`${EMAIL}.has_value`]: hasValue })
        renderWithProviders(<SystemSettings />)

        expect(await screen.findByText(freePlan)).toBeInTheDocument()
        expect(screen.queryAllByText(needsEmail)).toHaveLength(warnings)
        expect(screen.queryByRole('textbox', { name: 'ACME Email' })).not.toBeInTheDocument()
      })
    })
  })

  describe('System Status', () => {
    it('displays system health information', async () => {
      vi.mocked(client.get).mockResolvedValue({
        data: {
          status: 'ok',
          service: 'charon',
          version: '1.0.0',
          git_commit: 'abc123def',
          build_time: '2025-12-06T00:00:00Z',
        },
      })

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('charon')).toBeTruthy()
        expect(screen.getByText('1.0.0')).toBeTruthy()
        expect(screen.getByText('abc123def')).toBeTruthy()
      })
    })

    it('shows Healthy badge when API reports status ok', async () => {
      vi.mocked(client.get).mockResolvedValue({
        data: { status: 'ok', service: 'charon', version: '1.0.0', git_commit: 'abc', build_time: '' },
      })

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('Healthy')).toBeTruthy()
      })
      expect(screen.queryByText('Unhealthy')).toBeNull()
    })

    it('shows Unhealthy badge when API reports a status other than ok', async () => {
      vi.mocked(client.get).mockResolvedValue({
        data: { status: 'error', service: 'charon', version: '1.0.0', git_commit: 'abc', build_time: '' },
      })

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('Unhealthy')).toBeTruthy()
      })
      expect(screen.queryByText('Healthy')).toBeNull()
    })

    it('displays System Status section', async () => {
      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('System Status')).toBeTruthy()
      })
    })
  })

  describe('Features', () => {
    it('renders the Features section', async () => {
      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('Features')).toBeTruthy()
      })
    })

    it('displays all feature flag toggles', async () => {
      vi.mocked(featureFlagsApi.getFeatureFlags).mockResolvedValue({
        'feature.cerberus.enabled': false,
        'feature.crowdsec.console_enrollment': false,
        'feature.uptime.enabled': false,
      })

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('Cerberus Security Suite')).toBeTruthy()
        expect(screen.getByText('CrowdSec Console Enrollment')).toBeTruthy()
        expect(screen.getByText('Uptime Monitoring')).toBeTruthy()
      })
    })

    it('shows Cerberus toggle as checked when enabled', async () => {
      vi.mocked(featureFlagsApi.getFeatureFlags).mockResolvedValue({
        'feature.cerberus.enabled': true,
        'feature.crowdsec.console_enrollment': false,
        'feature.uptime.enabled': false,
      })

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('Cerberus Security Suite')).toBeTruthy()
      })

      const switchInput = screen.getByRole('checkbox', { name: /cerberus security suite toggle/i })
      expect(switchInput).toBeChecked()
    })

    it('shows Uptime toggle as checked when enabled', async () => {
      vi.mocked(featureFlagsApi.getFeatureFlags).mockResolvedValue({
        'feature.uptime.enabled': true,
        'feature.cerberus.enabled': false,
        'feature.crowdsec.console_enrollment': false,
      })

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('Uptime Monitoring')).toBeTruthy()
      })

      const switchInput = screen.getByRole('checkbox', { name: /uptime monitoring toggle/i })
      expect(switchInput).toBeChecked()
    })

    it('shows Cerberus toggle as unchecked when disabled', async () => {
      vi.mocked(featureFlagsApi.getFeatureFlags).mockResolvedValue({
        'feature.cerberus.enabled': false,
        'feature.crowdsec.console_enrollment': false,
        'feature.uptime.enabled': false,
      })

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('Cerberus Security Suite')).toBeTruthy()
      })

      const switchInput = screen.getByRole('checkbox', { name: /cerberus security suite toggle/i })
      expect(switchInput).not.toBeChecked()
    })

    it('toggles Cerberus feature flag when switch is clicked', async () => {
      vi.mocked(featureFlagsApi.getFeatureFlags).mockResolvedValue({
        'feature.cerberus.enabled': false,
        'feature.crowdsec.console_enrollment': false,
        'feature.uptime.enabled': false,
      })
      vi.mocked(featureFlagsApi.updateFeatureFlags).mockResolvedValue(undefined)

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('Cerberus Security Suite')).toBeTruthy()
      })

      const user = userEvent.setup()
      const switchInput = screen.getByRole('checkbox', { name: /cerberus security suite toggle/i })

      await user.click(switchInput)

      await waitFor(() => {
        expect(featureFlagsApi.updateFeatureFlags).toHaveBeenCalledWith({
          'feature.cerberus.enabled': true,
        })
      })
    })

    it('toggles CrowdSec Console Enrollment feature flag when switch is clicked', async () => {
      vi.mocked(featureFlagsApi.getFeatureFlags).mockResolvedValue({
        'feature.cerberus.enabled': false,
        'feature.crowdsec.console_enrollment': false,
        'feature.uptime.enabled': false,
      })
      vi.mocked(featureFlagsApi.updateFeatureFlags).mockResolvedValue(undefined)

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('CrowdSec Console Enrollment')).toBeTruthy()
      })

      const user = userEvent.setup()
      const switchInput = screen.getByRole('checkbox', { name: /crowdsec console enrollment toggle/i })

      await user.click(switchInput)

      await waitFor(() => {
        expect(featureFlagsApi.updateFeatureFlags).toHaveBeenCalledWith({
          'feature.crowdsec.console_enrollment': true,
        })
      })
    })

    it('toggles Uptime feature flag when switch is clicked', async () => {
      vi.mocked(featureFlagsApi.getFeatureFlags).mockResolvedValue({
        'feature.uptime.enabled': true,
        'feature.cerberus.enabled': false,
        'feature.crowdsec.console_enrollment': false,
      })
      vi.mocked(featureFlagsApi.updateFeatureFlags).mockResolvedValue(undefined)

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('Uptime Monitoring')).toBeTruthy()
      })

      const user = userEvent.setup()
      const switchInput = screen.getByRole('checkbox', { name: /uptime monitoring toggle/i })

      await user.click(switchInput)

      await waitFor(() => {
        expect(featureFlagsApi.updateFeatureFlags).toHaveBeenCalledWith({
          'feature.uptime.enabled': false,
        })
      })
    })

    it('shows loading skeleton when feature flags are not loaded', async () => {
      // Set settings to resolve but feature flags to never resolve (pending state)
      vi.mocked(settingsApi.getSettings).mockResolvedValue({
        'caddy.ssl_provider': 'auto',
        'ui.domain_link_behavior': 'new_tab',
      })
      vi.mocked(featureFlagsApi.getFeatureFlags).mockReturnValue(new Promise(() => {}))

      renderWithProviders(<SystemSettings />)

      // When featureFlags is undefined but settings is loaded, it shows skeleton in the Features card
      await waitFor(() => {
        expect(screen.getByText('Features')).toBeTruthy()
      })

      // Verify skeleton elements are rendered (Skeleton component uses animate-pulse class)
      const skeletons = document.querySelectorAll('.animate-pulse')
      expect(skeletons.length).toBeGreaterThan(0)
    })

    it('shows loading overlay while toggling a feature flag', async () => {
      vi.mocked(featureFlagsApi.getFeatureFlags).mockResolvedValue({
        'feature.cerberus.enabled': false,
        'feature.crowdsec.console_enrollment': false,
        'feature.uptime.enabled': false,
      })
      vi.mocked(featureFlagsApi.updateFeatureFlags).mockImplementation(
        () => new Promise(() => {})
      )

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByText('Cerberus Security Suite')).toBeTruthy()
      })

      const user = userEvent.setup()
      const switchInput = screen.getByRole('checkbox', { name: /cerberus security suite toggle/i })

      await user.click(switchInput)

      await waitFor(() => {
        expect(screen.getByText('Updating features...')).toBeInTheDocument()
      })
    })
  })

  describe('Application URL Card', () => {
    it('renders public URL input field', async () => {
      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByPlaceholderText('https://charon.example.com')).toBeTruthy()
      })
    })

    it('shows green border and checkmark when URL is valid', async () => {
      vi.mocked(client.get).mockResolvedValue({
        data: { status: 'ok', service: 'charon', version: '1.0.0' },
      })

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByPlaceholderText('https://charon.example.com')).toBeTruthy()
      })

      const user = userEvent.setup()
      const input = screen.getByPlaceholderText('https://charon.example.com')

      // Mock validation response for valid URL
      vi.mocked(client.post).mockResolvedValue({
        data: { valid: true, normalized: 'https://example.com' },
      })

      await user.clear(input)
      await user.type(input, 'https://example.com')

      // Wait for debounced validation
      await waitFor(() => {
        expect(client.post).toHaveBeenCalledWith('/settings/validate-url', {
          url: 'https://example.com',
        })
      }, { timeout: 1000 })

      await waitFor(() => {
        const checkIcon = document.querySelector('.text-green-500')
        expect(checkIcon).toBeTruthy()
      })

      await waitFor(() => {
        expect(input.className).toContain('border-green-500')
      })
    })

    it('shows red border and X icon when URL is invalid', async () => {
      vi.mocked(client.get).mockResolvedValue({
        data: { status: 'ok', service: 'charon', version: '1.0.0' },
      })

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByPlaceholderText('https://charon.example.com')).toBeTruthy()
      })

      const user = userEvent.setup()
      const input = screen.getByPlaceholderText('https://charon.example.com')

      // Mock validation response for invalid URL
      vi.mocked(client.post).mockResolvedValue({
        data: { valid: false, error: 'Invalid URL format' },
      })

      await user.clear(input)
      await user.type(input, 'invalid-url')

      await waitFor(() => {
        expect(client.post).toHaveBeenCalledWith('/settings/validate-url', {
          url: 'invalid-url',
        })
      }, { timeout: 1000 })

      await waitFor(() => {
        const xIcon = document.querySelector('.text-red-500')
        expect(xIcon).toBeTruthy()
      })

      await waitFor(() => {
        expect(input.className).toContain('border-red-500')
      })
    })

    it('shows invalid URL error message when validation fails', async () => {
      vi.mocked(client.get).mockResolvedValue({
        data: { status: 'ok', service: 'charon', version: '1.0.0' },
      })

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByPlaceholderText('https://charon.example.com')).toBeTruthy()
      })

      const user = userEvent.setup()
      const input = screen.getByPlaceholderText('https://charon.example.com')

      vi.mocked(client.post).mockResolvedValue({
        data: { valid: false, error: 'Invalid URL format' },
      })

      await user.clear(input)
      await user.type(input, 'bad-url')

      // Wait for debounce and validation
      await new Promise(resolve => setTimeout(resolve, 400))

      await waitFor(() => {
        // Check for red border class indicating invalid state
        const inputElement = screen.getByPlaceholderText('https://charon.example.com')
        expect(inputElement.className).toContain('border-red')
      }, { timeout: 1000 })
    })

    it('clears validation state when URL is cleared', async () => {
      vi.mocked(settingsApi.getSettings).mockResolvedValue({
        'app.public_url': 'https://example.com',
      })
      vi.mocked(client.get).mockResolvedValue({
        data: { status: 'ok', service: 'charon', version: '1.0.0' },
      })

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        const input = screen.getByPlaceholderText('https://charon.example.com') as HTMLInputElement
        expect(input.value).toBe('https://example.com')
      })

      const user = userEvent.setup()
      const input = screen.getByPlaceholderText('https://charon.example.com')

      await user.clear(input)

      await waitFor(() => {
        expect(input.className).not.toContain('border-green-500')
        expect(input.className).not.toContain('border-red-500')
      })
    })

    it('renders test button and verifies functionality', async () => {
      vi.mocked(settingsApi.getSettings).mockResolvedValue({
        'app.public_url': 'https://example.com',
      })
      vi.mocked(settingsApi.testPublicURL).mockResolvedValue({
        reachable: true,
        latency: 42,
      })

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByPlaceholderText('https://charon.example.com')).toBeTruthy()
      })

      // Find test button by looking for buttons with External Link icon
      const buttons = screen.getAllByRole('button')
      const testButton = buttons.find((btn) => btn.querySelector('.lucide-external-link'))
      expect(testButton).toBeTruthy()
      expect(testButton).not.toBeDisabled()

      const user = userEvent.setup()
      await user.click(testButton!)

      await waitFor(() => {
        expect(settingsApi.testPublicURL).toHaveBeenCalledWith('https://example.com')
      })
    })

    it('disables test button when URL is empty', async () => {
      vi.mocked(settingsApi.getSettings).mockResolvedValue({
        'app.public_url': '',
      })

      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        const input = screen.getByPlaceholderText('https://charon.example.com') as HTMLInputElement
        expect(input.value).toBe('')
      })

      const buttons = screen.getAllByRole('button')
      const testButton = buttons.find((btn) => btn.querySelector('.lucide-external-link'))
      expect(testButton).toBeDisabled()
    })

    it('handles validation API error gracefully', async () => {
      renderWithProviders(<SystemSettings />)

      await waitFor(() => {
        expect(screen.getByPlaceholderText('https://charon.example.com')).toBeTruthy()
      })

      const user = userEvent.setup()
      const input = screen.getByPlaceholderText('https://charon.example.com')

      vi.mocked(client.post).mockRejectedValue(new Error('Network error'))

      await user.clear(input)
      await user.type(input, 'https://example.com')

      await waitFor(() => {
        const xIcon = document.querySelector('.text-red-500')
        expect(xIcon).toBeTruthy()
      }, { timeout: 1000 })
    })
  })

  describe('Uptime Monitoring Engine card', () => {
    const seedUptime = (overrides: Record<string, string> = {}) => {
      vi.mocked(settingsApi.getSettings).mockResolvedValue({
        'caddy.ssl_provider': 'auto',
        'caddy.keepalive_idle': '',
        'caddy.keepalive_count': '',
        'ui.domain_link_behavior': 'new_tab',
        'uptime.default_interval_seconds': '60',
        'uptime.worker_pool_size': '30',
        'uptime.heartbeat_retention_days': '30',
        ...overrides,
      })
      vi.mocked(featureFlagsApi.getFeatureFlags).mockResolvedValue({
        'feature.cerberus.enabled': false,
        'feature.crowdsec.console_enrollment': false,
        'feature.uptime.enabled': true,
      })
    }

    it('renders the three uptime fields seeded from settings', async () => {
      seedUptime()
      renderWithProviders(<SystemSettings />)

      const interval = await screen.findByLabelText('Default check interval (seconds)')
      expect(interval).toHaveValue(60)
      expect(screen.getByLabelText('Worker pool size')).toHaveValue(30)
      expect(screen.getByLabelText('Heartbeat retention (days)')).toHaveValue(30)
    })

    it('shows the retention placeholder and helper copy', async () => {
      seedUptime()
      renderWithProviders(<SystemSettings />)

      const retention = await screen.findByLabelText('Heartbeat retention (days)')
      expect(retention).toHaveAttribute('placeholder', '30')
      expect(screen.getByText(/permanently deleted, checked hourly/i)).toBeInTheDocument()
      expect(screen.getByText(/Default 30 days \(range 1-3650\)/)).toBeInTheDocument()
      expect(screen.getByText(/approximately 15 MB per monitor per 30 days/i)).toBeInTheDocument()
      expect(
        screen.getByText(/Charon returns it to your disk automatically/i),
      ).toBeInTheDocument()
    })

    it.each(['0', '3651'])('rejects retention %s and disables Save', async (value) => {
      seedUptime()
      renderWithProviders(<SystemSettings />)

      const retention = await screen.findByLabelText('Heartbeat retention (days)')
      const user = userEvent.setup()
      await user.clear(retention)
      await user.type(retention, value)
      await user.tab()

      await waitFor(() => {
        expect(screen.getByText('Enter a whole number between 1 and 3650.')).toBeInTheDocument()
      })
      expect(screen.getByRole('button', { name: 'Save Uptime Settings' })).toBeDisabled()
      expect(settingsApi.updateSetting).not.toHaveBeenCalled()
    })

    it('surfaces a server 400 for retention as a per-field error', async () => {
      seedUptime()
      vi.mocked(settingsApi.updateSetting).mockRejectedValue(
        new Error('uptime.heartbeat_retention_days must be between 1 and 3650'),
      )
      renderWithProviders(<SystemSettings />)

      const retention = await screen.findByLabelText('Heartbeat retention (days)')
      const user = userEvent.setup()
      await user.clear(retention)
      await user.type(retention, '120')

      const save = screen.getByRole('button', { name: 'Save Uptime Settings' })
      await waitFor(() => expect(save).toBeEnabled())
      await user.click(save)

      await waitFor(() => {
        expect(
          screen.getByText('uptime.heartbeat_retention_days must be between 1 and 3650'),
        ).toBeInTheDocument()
      })
      expect(retention).toHaveAttribute('aria-invalid', 'true')
    })

    it('disables Save and shows an inline error for an out-of-bounds value', async () => {
      seedUptime()
      renderWithProviders(<SystemSettings />)

      const workers = await screen.findByLabelText('Worker pool size')
      const user = userEvent.setup()
      await user.clear(workers)
      await user.type(workers, '999')
      await user.tab()

      await waitFor(() => {
        expect(screen.getByText('Enter a whole number between 1 and 200.')).toBeInTheDocument()
      })
      expect(screen.getByRole('button', { name: 'Save Uptime Settings' })).toBeDisabled()
      expect(settingsApi.updateSetting).not.toHaveBeenCalled()
    })

    it('rejects a default interval below the 30s floor', async () => {
      seedUptime()
      renderWithProviders(<SystemSettings />)

      const interval = await screen.findByLabelText('Default check interval (seconds)')
      const user = userEvent.setup()
      await user.clear(interval)
      await user.type(interval, '5')
      await user.tab()

      await waitFor(() => {
        expect(screen.getByText('Interval must be at least 30 seconds.')).toBeInTheDocument()
      })
      expect(screen.getByRole('button', { name: 'Save Uptime Settings' })).toBeDisabled()
    })

    it('writes one setting per changed field on Save', async () => {
      seedUptime()
      vi.mocked(settingsApi.updateSetting).mockResolvedValue()
      renderWithProviders(<SystemSettings />)

      const interval = await screen.findByLabelText('Default check interval (seconds)')
      const retention = screen.getByLabelText('Heartbeat retention (days)')
      const user = userEvent.setup()
      await user.clear(interval)
      await user.type(interval, '45')
      await user.clear(retention)
      await user.type(retention, '120')

      const save = screen.getByRole('button', { name: 'Save Uptime Settings' })
      await waitFor(() => expect(save).toBeEnabled())
      await user.click(save)

      await waitFor(() => {
        expect(settingsApi.updateSetting).toHaveBeenCalledWith('uptime.default_interval_seconds', '45', 'uptime', 'int')
      })
      expect(settingsApi.updateSetting).toHaveBeenCalledWith('uptime.heartbeat_retention_days', '120', 'uptime', 'int')
      expect(settingsApi.updateSetting).not.toHaveBeenCalledWith('uptime.worker_pool_size', expect.anything(), 'uptime', 'int')
      expect(settingsApi.updateSetting).toHaveBeenCalledTimes(2)
    })

    it('surfaces a rejected write as a per-field error', async () => {
      seedUptime()
      vi.mocked(settingsApi.updateSetting).mockRejectedValue(new Error('interval must be at least 30 seconds'))
      renderWithProviders(<SystemSettings />)

      const interval = await screen.findByLabelText('Default check interval (seconds)')
      const user = userEvent.setup()
      await user.clear(interval)
      await user.type(interval, '45')

      const save = screen.getByRole('button', { name: 'Save Uptime Settings' })
      await waitFor(() => expect(save).toBeEnabled())
      await user.click(save)

      await waitFor(() => {
        expect(screen.getByText('interval must be at least 30 seconds')).toBeInTheDocument()
      })
    })
  })

  describe('Database page pointer', () => {
    it('no longer renders a Database card, banner or status request', async () => {
      renderWithProviders(<SystemSettings />)

      await screen.findByLabelText('Heartbeat retention (days)')
      expect(screen.queryByRole('region', { name: 'Database' })).toBeNull()
      expect(screen.queryByRole('button', { name: /reclaim space/i })).toBeNull()
      expect(vi.mocked(client.get).mock.calls.some(([url]) => String(url).includes('/system/database'))).toBe(false)
    })

    it('shows an admin the link to Tasks -> Database below the retention field', async () => {
      mockUser = { role: 'admin' }
      renderWithProviders(<SystemSettings />)

      const link = await screen.findByRole('link', { name: /database size and cleanup/i })
      expect(link).toHaveAttribute('href', '/tasks/database')
    })

    it('hides the link from non-admin users and when no user is loaded', async () => {
      mockUser = { role: 'user' }
      const { unmount } = renderWithProviders(<SystemSettings />)
      await screen.findByLabelText('Heartbeat retention (days)')
      expect(screen.queryByRole('link', { name: /database size and cleanup/i })).toBeNull()
      unmount()

      mockUser = undefined
      renderWithProviders(<SystemSettings />)
      await screen.findByLabelText('Heartbeat retention (days)')
      expect(screen.queryByRole('link', { name: /database size and cleanup/i })).toBeNull()
    })

    it('describes the retention helper without the old compaction claim', async () => {
      renderWithProviders(<SystemSettings />)

      await screen.findByLabelText('Heartbeat retention (days)')
      expect(screen.getByText(/Charon returns it to your disk automatically/)).toBeInTheDocument()
      expect(screen.queryByText(/until the database is compacted/i)).toBeNull()
    })
  })

  describe('Software Updates card', () => {
    const mockUpdatesResponse = (updates: {
      current_version: string
      latest_version: string
      available: boolean
      changelog_url: string
    }) => {
      vi.mocked(client.get).mockImplementation(async (url: string) => {
        if (url === '/system/updates') {
          return { data: updates }
        }
        return {
          data: { status: 'ok', service: 'charon', version: '0.1.0', git_commit: 'abc123', build_time: '' },
        }
      })
    }

    it('does not check for updates on mount (manual trigger only)', async () => {
      mockUpdatesResponse({
        current_version: '0.46.5',
        latest_version: '0.46.6',
        available: true,
        changelog_url: 'https://github.com/StyxWorks/charon/releases/tag/v0.46.6',
      })

      renderWithProviders(<SystemSettings />)

      await screen.findByText('Software Updates')
      expect(vi.mocked(client.get).mock.calls.some(([url]) => url === '/system/updates')).toBe(false)
      expect(screen.queryByText('Current Version')).toBeNull()
    })

    it('shows the running version, latest version and an update link after a manual check', async () => {
      mockUpdatesResponse({
        current_version: '0.46.5',
        latest_version: '0.46.6',
        available: true,
        changelog_url: 'https://github.com/StyxWorks/charon/releases/tag/v0.46.6',
      })
      const user = userEvent.setup()
      renderWithProviders(<SystemSettings />)

      await user.click(await screen.findByRole('button', { name: /check for updates/i }))

      await waitFor(() => {
        expect(screen.getByText('0.46.5')).toBeInTheDocument()
        expect(screen.getByText('0.46.6')).toBeInTheDocument()
      })
      expect(screen.getByText('Update Available')).toBeInTheDocument()
      const link = screen.getByRole('link', { name: /view release notes/i })
      expect(link).toHaveAttribute('href', 'https://github.com/StyxWorks/charon/releases/tag/v0.46.6')
      expect(link).toHaveAttribute('target', '_blank')
      expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    })

    it('hides the release notes link when changelog_url is empty', async () => {
      mockUpdatesResponse({
        current_version: '0.46.5',
        latest_version: '0.46.6',
        available: true,
        changelog_url: '',
      })
      const user = userEvent.setup()
      renderWithProviders(<SystemSettings />)

      await user.click(await screen.findByRole('button', { name: /check for updates/i }))

      await waitFor(() => {
        expect(screen.getByText('Update Available')).toBeInTheDocument()
      })
      expect(screen.queryByRole('link', { name: /view release notes/i })).toBeNull()
    })

    it('shows the up-to-date state when no update is available', async () => {
      mockUpdatesResponse({
        current_version: '0.46.6',
        latest_version: '0.46.6',
        available: false,
        changelog_url: '',
      })
      const user = userEvent.setup()
      renderWithProviders(<SystemSettings />)

      await user.click(await screen.findByRole('button', { name: /check for updates/i }))

      await waitFor(() => {
        expect(screen.getByText('Up to Date')).toBeInTheDocument()
      })
      expect(screen.queryByText('Update Available')).toBeNull()
      expect(screen.queryByRole('link', { name: /view release notes/i })).toBeNull()
    })
  })
})
