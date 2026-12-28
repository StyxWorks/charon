import { QueryClient, QueryClientProvider, type UseMutationResult } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, it, expect, vi, beforeEach } from 'vitest'

import { readLocaleKey } from '../../__tests__/utils/localeKeys'
import {
  useCredentials,
  useCreateCredential,
  useUpdateCredential,
  useDeleteCredential,
  useTestCredential,
} from '../../hooks/useCredentials'
import enTranslation from '../../locales/en/translation.json'
import CredentialManager from '../CredentialManager'

const roleState = vi.hoisted(() => ({ role: 'admin' as 'admin' | 'user' }))

vi.mock('../../hooks/useAuth', () => ({
  useAuth: () => ({ user: { user_id: 1, role: roleState.role } }),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    // The real English texts, so a key that is missing from the locale file fails here.
    t: (key: string, params: Record<string, string> = {}) =>
      String(readLocaleKey(enTranslation, key) ?? key).replace(/\{\{(\w+)\}\}/g, (_, name: string) => params[name]),
    i18n: {
      changeLanguage: () => new Promise(() => {}),
    },
  }),
}))
import type { CredentialRequest, CredentialTestResult, DNSProviderCredential } from '../../api/credentials'
import type { DNSProvider, DNSProviderTypeInfo } from '../../api/dnsProviders'

vi.mock('../../hooks/useCredentials')
vi.mock('../../utils/toast', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
    info: vi.fn(),
  },
}))

const mockProvider: DNSProvider = {
  uuid: 'uuid-1',
  name: 'Cloudflare Production',
  provider_type: 'cloudflare',
  enabled: true,
  is_default: false,
  has_credentials: true,
  propagation_timeout: 120,
  use_multi_credentials: true,
  zone_credential_count: 1,
  success_count: 10,
  failure_count: 0,
  created_at: '2025-01-01T00:00:00Z',
  updated_at: '2025-01-01T00:00:00Z',
}

const mockProviderTypeInfo: DNSProviderTypeInfo = {
  type: 'cloudflare',
  name: 'Cloudflare',
  supports_automatic_certificates: true,
  fields: [
    {
      name: 'api_token',
      label: 'API Token',
      type: 'password',
      required: true,
      hint: 'Cloudflare API Token with DNS edit permissions',
    },
    {
        name: 'email',
        label: 'Email Address',
        type: 'text',
        required: false,
    }
  ],
  documentation_url: 'https://developers.cloudflare.com',
}

const mockCredentials: DNSProviderCredential[] = [
  {
    uuid: 'cred-uuid-1',
    dns_provider_id: 1,
    label: 'Main Zone',
    zone_filter: 'example.com',
    enabled: true,
    propagation_timeout: 120,
    key_version: 1,
    success_count: 15,
    failure_count: 0,
    last_used_at: '2025-01-03T10:00:00Z',
    created_at: '2025-01-01T00:00:00Z',
    updated_at: '2025-01-01T00:00:00Z',
  },
]

const createCredentialsQueryResult = (
  overrides: Record<string, unknown> = {}
): ReturnType<typeof useCredentials> => ({
  data: mockCredentials,
  isLoading: false,
  refetch: vi.fn(),
  error: null,
  isError: false,
  isSuccess: true,
  ...overrides,
} as unknown as ReturnType<typeof useCredentials>)

const createMutationResult = <TData, TVariables>(
  mutateAsync: ReturnType<typeof vi.fn>,
  overrides: Partial<UseMutationResult<TData, Error, TVariables, unknown>> = {}
): UseMutationResult<TData, Error, TVariables, unknown> => ({
  mutate: vi.fn() as UseMutationResult<TData, Error, TVariables, unknown>['mutate'],
  mutateAsync: mutateAsync as UseMutationResult<TData, Error, TVariables, unknown>['mutateAsync'],
  isPending: false,
  ...overrides,
} as UseMutationResult<TData, Error, TVariables, unknown>)

const renderWithClient = (ui: React.ReactElement) => {
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })
  return render(<QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>)
}

describe('CredentialManager', () => {
  const mockOnOpenChange = vi.fn()
  const mockCreateMutate = vi.fn()
  const mockUpdateMutate = vi.fn()
  const mockDeleteMutate = vi.fn()
  const mockTestMutate = vi.fn()

  beforeEach(() => {
    vi.clearAllMocks()

    vi.mocked(useCredentials).mockReturnValue(createCredentialsQueryResult())

    vi.mocked(useCreateCredential).mockReturnValue(
      createMutationResult<DNSProviderCredential, { providerId: string; data: CredentialRequest }>(
        mockCreateMutate
      )
    )

    vi.mocked(useUpdateCredential).mockReturnValue(
      createMutationResult<
        DNSProviderCredential,
        { providerId: string; credentialId: string; data: CredentialRequest }
      >(mockUpdateMutate)
    )

    vi.mocked(useDeleteCredential).mockReturnValue(
      createMutationResult<void, { providerId: string; credentialId: string }>(
        mockDeleteMutate
      )
    )

    vi.mocked(useTestCredential).mockReturnValue(
      createMutationResult<CredentialTestResult, { providerId: string; credentialId: string }>(
        mockTestMutate
      )
    )
  })

  // 1. Rendering Checks
  it('renders credentials properly', async () => {
    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    expect(screen.getByText('Manage Credentials: Cloudflare Production')).toBeInTheDocument()
    expect(screen.getByText('Main Zone')).toBeInTheDocument()
    expect(screen.getByText('example.com')).toBeInTheDocument()
  })

  // 2. Add Operation
  it('allows adding a new credential', async () => {
    const user = userEvent.setup()
    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    // Click Add Credential
    await user.click(screen.getByText('Add Credential'))

    // Verify Form opens
    expect(screen.getByRole('dialog', { name: 'Add Credential' })).toBeInTheDocument()

    // Fill Form
    // Label requires *
    await user.type(screen.getByLabelText(/Label/i), 'New Staging')

    // Zone Filter
    await user.type(screen.getByLabelText(/Zone Filter/i), '*.staging.com')

    // Credentials fields from type info
    // API Token (required)
    await user.type(screen.getByLabelText(/API Token/i), 'my-secret-token')

    // Click Save
    await user.click(screen.getByRole('button', { name: 'Save' }))

    // Expect Create Mutation
    await waitFor(() => {
        expect(mockCreateMutate).toHaveBeenCalledWith({
            providerId: 'uuid-1',
            data: expect.objectContaining({
                label: 'New Staging',
                zone_filter: '*.staging.com',
                credentials: expect.objectContaining({
                    api_token: 'my-secret-token'
                }),
                enabled: true
            })
        })
    })
  })

  // 3. Edit Operation
  it('allows editing an existing credential', async () => {
    const user = userEvent.setup()
    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    // Locate the edit button for the first credential.
    const rows = screen.getAllByRole('row')
    const credRow = rows.find(r => r.innerHTML.includes('Main Zone'))
    const editBtn = credRow?.querySelectorAll('button')[1] // 0=Test, 1=Edit, 2=Delete

    expect(editBtn).toBeDefined()
    await user.click(editBtn!)

    // Verify Form opens with pre-filled values
    expect(screen.getByRole('dialog', { name: 'Edit Credential' })).toBeInTheDocument()
    expect(screen.getByDisplayValue('Main Zone')).toBeInTheDocument()
    expect(screen.getByDisplayValue('example.com')).toBeInTheDocument()

    // Change label
    const labelInput = screen.getByLabelText(/Label/i)
    await user.clear(labelInput)
    await user.type(labelInput, 'Updated Label')

    // Click Save
    await user.click(screen.getByRole('button', { name: 'Save' }))

    // Expect Update Mutation
    await waitFor(() => {
        expect(mockUpdateMutate).toHaveBeenCalledWith({
            providerId: 'uuid-1',
            credentialId: 'cred-uuid-1',
            data: expect.objectContaining({
                label: 'Updated Label',
                zone_filter: 'example.com'
            })
        })
    })
  })

  // 4. Delete Operation
  it('allows deleting a credential after confirmation', async () => {
    const user = userEvent.setup()
    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    const rows = screen.getAllByRole('row')
    const credRow = rows.find(r => r.innerHTML.includes('Main Zone'))
    const deleteBtn = credRow?.querySelectorAll('button')[2] // 0=Test, 1=Edit, 2=Delete

    expect(deleteBtn).toBeDefined()
    await user.click(deleteBtn!)

    // Confirmation Dialog
    expect(screen.getByText('Delete Credential?')).toBeInTheDocument()

    // Confirm
    await user.click(screen.getByRole('button', { name: 'Delete' }))

    // Expect Delete Mutation
    await waitFor(() => {
        expect(mockDeleteMutate).toHaveBeenCalledWith({
            providerId: 'uuid-1',
            credentialId: 'cred-uuid-1'
        })
    })
  })

  it('opens delete confirmation dialog when delete action is clicked', async () => {
    const user = userEvent.setup()

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    const credentialRow = screen.getByText('Main Zone').closest('tr')
    expect(credentialRow).not.toBeNull()

    const actionButtons = credentialRow?.querySelectorAll('button')
    expect(actionButtons?.[2]).toBeDefined()

    await user.click(actionButtons![2])

    expect(await screen.findByRole('dialog', { name: 'Delete Credential?' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Delete' })).toBeInTheDocument()
  })

  it('closes delete confirmation dialog via dialog close button', async () => {
    const user = userEvent.setup()

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    const credentialRow = screen.getByText('Main Zone').closest('tr')
    expect(credentialRow).not.toBeNull()

    const actionButtons = credentialRow?.querySelectorAll('button')
    expect(actionButtons?.[2]).toBeDefined()

    await user.click(actionButtons![2])

    const deleteDialog = await screen.findByRole('dialog', { name: 'Delete Credential?' })
    await user.click(within(deleteDialog).getByRole('button', { name: 'Close' }))

    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: 'Delete Credential?' })).not.toBeInTheDocument()
    })
  })

  // 5. Validation - Required Fields
  it('validates required fields on add', async () => {
    const user = userEvent.setup()
    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    await user.click(screen.getByText('Add Credential'))

    // Click Save without filling anything
    await user.click(screen.getByRole('button', { name: 'Save' }))

    // Mutation should NOT be called.
    expect(mockCreateMutate).not.toHaveBeenCalled()

    // Fill Label but not API Key (which is required by type info)
    await user.type(screen.getByLabelText(/Label/i), 'Incomplete')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    // Still no mutation
    expect(mockCreateMutate).not.toHaveBeenCalled()
  })

  // 6. Validation - Zone Filter Format
  it('validates zone filter format', async () => {
    const user = userEvent.setup()
    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    await user.click(screen.getByText('Add Credential'))

    await user.type(screen.getByLabelText(/Label/i), 'Bad Zone')
    await user.type(screen.getByLabelText(/API Token/i), 'token')

    // Invalid zone
    await user.type(screen.getByLabelText(/Zone Filter/i), 'invalid zone')

    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(mockCreateMutate).not.toHaveBeenCalled()

    // Fix zone
    const zoneInput = screen.getByLabelText(/Zone Filter/i)
    await user.clear(zoneInput)
    await user.type(zoneInput, 'valid.com')

    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => {
        expect(mockCreateMutate).toHaveBeenCalled()
    })
  })

  // ===== BRANCH COVERAGE EXPANSION TESTS =====

  // 7. Empty Credential List Rendering
  it('renders empty state when no credentials exist', () => {
    vi.mocked(useCredentials).mockReturnValue(
      createCredentialsQueryResult({ data: [] })
    )

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    expect(screen.getByText(/No credentials configured/i)).toBeInTheDocument()
    expect(screen.getByText(/Add credentials to enable/i)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Add First Credential/i })).toBeInTheDocument()
  })

  // 8. Loading State
  it('renders loading state while fetching credentials', () => {
    vi.mocked(useCredentials).mockReturnValue(
      createCredentialsQueryResult({
        data: [],
        isLoading: true,
        isSuccess: false,
        status: 'loading',
        fetchStatus: 'fetching',
      })
    )

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    expect(screen.getByText('Loading...')).toBeInTheDocument()
  })

  // 9. Delete Error Handling
  it('shows error toast when delete fails', async () => {
    const user = userEvent.setup()
    const { toast } = await import('../../utils/toast')

    mockDeleteMutate.mockRejectedValue({
      response: { data: { error: 'Credential in use' } }
    })

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    const rows = screen.getAllByRole('row')
    const credRow = rows.find(r => r.innerHTML.includes('Main Zone'))
    const deleteBtn = credRow?.querySelectorAll('button')[2]

    await user.click(deleteBtn!)
    await user.click(screen.getByRole('button', { name: 'Delete' }))

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith('Failed to delete credential: Credential in use')
    })
  })

  // 10. Test Credential - Success
  it('tests credential and shows success', async () => {
    const user = userEvent.setup()
    const { toast } = await import('../../utils/toast')

    mockTestMutate.mockResolvedValue({ success: true, message: 'Test passed' })

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    const rows = screen.getAllByRole('row')
    const credRow = rows.find(r => r.innerHTML.includes('Main Zone'))
    const testBtn = credRow?.querySelectorAll('button')[0]

    await user.click(testBtn!)

    await waitFor(() => {
      expect(mockTestMutate).toHaveBeenCalledWith({
        providerId: 'uuid-1',
        credentialId: 'cred-uuid-1',
      })
      expect(toast.success).toHaveBeenCalled()
    })
  })

  // 11. Test Credential - Failure
  it('tests credential and shows error on failure', async () => {
    const user = userEvent.setup()
    const { toast } = await import('../../utils/toast')

    mockTestMutate.mockResolvedValue({ success: false, error: 'Invalid token' })

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    const rows = screen.getAllByRole('row')
    const credRow = rows.find(r => r.innerHTML.includes('Main Zone'))
    const testBtn = credRow?.querySelectorAll('button')[0]

    await user.click(testBtn!)

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalled()
    })
  })

  // 12. Test Credential - Exception
  it('handles test credential exception', async () => {
    const user = userEvent.setup()
    const { toast } = await import('../../utils/toast')

    mockTestMutate.mockRejectedValue({ message: 'Network error' })

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    const rows = screen.getAllByRole('row')
    const credRow = rows.find(r => r.innerHTML.includes('Main Zone'))
    const testBtn = credRow?.querySelectorAll('button')[0]

    await user.click(testBtn!)

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith('Credential test failed')
    })
  })

  // 13. Multiple Credentials
  it('renders multiple credentials in table', () => {
    const multipleCreds = [
      ...mockCredentials,
      {
        uuid: 'cred-uuid-2',
        dns_provider_id: 1,
        label: 'Staging Zone',
        zone_filter: '*.staging.com',
        enabled: true,
        propagation_timeout: 120,
        key_version: 1,
        success_count: 5,
        failure_count: 2,
        last_used_at: undefined,
        last_error: undefined,
        created_at: '2025-01-02T00:00:00Z',
        updated_at: '2025-01-02T00:00:00Z',
      }
    ]

    vi.mocked(useCredentials).mockReturnValue(
      createCredentialsQueryResult({ data: multipleCreds })
    )

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    expect(screen.getByText('Main Zone')).toBeInTheDocument()
    expect(screen.getByText('Staging Zone')).toBeInTheDocument()
    expect(screen.getByText('*.staging.com')).toBeInTheDocument()
  })

  // 14. Disabled Credential
  it('displays disabled status for disabled credentials', () => {
    const disabledCred = {
      ...mockCredentials[0],
      enabled: false,
    }

    vi.mocked(useCredentials).mockReturnValue(
      createCredentialsQueryResult({ data: [disabledCred] })
    )

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    expect(screen.getByText('Disabled')).toBeInTheDocument()
  })

  // 15. Credential with Last Error
  it('displays last error when credential has failure', () => {
    const errorCred = {
      ...mockCredentials[0],
      failure_count: 3,
      last_error: 'API rate limit exceeded',
    }

    vi.mocked(useCredentials).mockReturnValue(
      createCredentialsQueryResult({ data: [errorCred] })
    )

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    expect(screen.getByText('API rate limit exceeded')).toBeInTheDocument()
  })

  it('shows a hidden-for-role note instead of the zone filter when the server omits it', () => {
    const redactedCred: DNSProviderCredential = { ...mockCredentials[0], zone_filter: undefined }

    vi.mocked(useCredentials).mockReturnValue(
      createCredentialsQueryResult({ data: [redactedCred] })
    )

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    expect(screen.getByTestId('credential-zone-hidden')).toBeInTheDocument()
    expect(screen.queryByText('example.com')).not.toBeInTheDocument()
    expect(screen.queryByText(/All zones/)).not.toBeInTheDocument()
  })

  // 16. Create Credential Error
  it('shows error toast when create fails', async () => {
    const user = userEvent.setup()
    const { toast } = await import('../../utils/toast')

    mockCreateMutate.mockRejectedValue({
      response: { data: { error: 'Invalid provider' } }
    })

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    await user.click(screen.getByText('Add Credential'))
    await user.type(screen.getByLabelText(/Label/i), 'Test')
    await user.type(screen.getByLabelText(/API Token/i), 'token')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith('Failed to save credential: Invalid provider')
    })
  })

  // 17. Update Credential Error
  it('shows error toast when update fails', async () => {
    const user = userEvent.setup()
    const { toast } = await import('../../utils/toast')

    mockUpdateMutate.mockRejectedValue({
      response: { data: { error: 'Zone filter conflict' } }
    })

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    const rows = screen.getAllByRole('row')
    const credRow = rows.find(r => r.innerHTML.includes('Main Zone'))
    const editBtn = credRow?.querySelectorAll('button')[1]

    await user.click(editBtn!)
    await user.type(screen.getByLabelText(/Label/i), ' Updated')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith('Failed to save credential: Zone filter conflict')
    })
  })

  // 18. Cancel Delete
  it('cancels delete operation', async () => {
    const user = userEvent.setup()

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    const rows = screen.getAllByRole('row')
    const credRow = rows.find(r => r.innerHTML.includes('Main Zone'))
    const deleteBtn = credRow?.querySelectorAll('button')[2]

    await user.click(deleteBtn!)
    await user.click(screen.getByRole('button', { name: 'Cancel' }))

    expect(mockDeleteMutate).not.toHaveBeenCalled()
  })

  // 19. Cancel Form Dialog
  it('closes form dialog without saving', async () => {
    const user = userEvent.setup()

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    await user.click(screen.getByText('Add Credential'))
    await user.type(screen.getByLabelText(/Label/i), 'Test')
    await user.click(screen.getByRole('button', { name: 'Cancel' }))

    expect(mockCreateMutate).not.toHaveBeenCalled()
  })

  // 20. Advanced Options - Propagation Timeout (GitHub #2490)
  it.each([
    { typed: '', sent: 0 },
    { typed: '300', sent: 300 },
  ])('sends the typed propagation timeout "$typed" as $sent and no polling interval', async ({ typed, sent }) => {
    const user = userEvent.setup()

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    await user.click(screen.getByText('Add Credential'))
    await user.type(screen.getByLabelText(/Label/i), 'Advanced Test')
    await user.type(screen.getByLabelText(/API Token/i), 'token')
    await user.click(screen.getByText('Advanced Options'))

    expect(screen.queryByLabelText(/polling/i)).not.toBeInTheDocument()
    expect(screen.getByText(/use the provider's value/)).toBeInTheDocument()
    const timeout = screen.getByLabelText(/propagation timeout/i)
    expect(timeout).toHaveValue(null)
    if (typed) await user.type(timeout, typed)

    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(mockCreateMutate).toHaveBeenCalled())
    const { data } = mockCreateMutate.mock.calls[0][0] as { data: CredentialRequest }
    expect(data.propagation_timeout).toBe(sent)
    expect(data).not.toHaveProperty('polling_interval')
  })

  // 22. Form Success Toast
  it('shows success toast after credential creation', async () => {
    const user = userEvent.setup()
    const { toast } = await import('../../utils/toast')

    mockCreateMutate.mockResolvedValue({ uuid: 'cred-uuid-2', label: 'New Cred' })

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    await user.click(screen.getByText('Add Credential'))
    await user.type(screen.getByLabelText(/Label/i), 'New Cred')
    await user.type(screen.getByLabelText(/API Token/i), 'token')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith(expect.stringContaining('created successfully'))
    })
  })

  // 23. Form Success Toast - Update
  it('shows success toast after credential update', async () => {
    const user = userEvent.setup()
    const { toast } = await import('../../utils/toast')

    mockUpdateMutate.mockResolvedValue({ uuid: 'cred-uuid-1', label: 'Updated' })

    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={mockOnOpenChange}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    const rows = screen.getAllByRole('row')
    const credRow = rows.find(r => r.innerHTML.includes('Main Zone'))
    const editBtn = credRow?.querySelectorAll('button')[1]

    await user.click(editBtn!)
    await user.type(screen.getByLabelText(/Label/i), ' Updated')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => {
      expect(toast.success).toHaveBeenCalledWith(expect.stringContaining('updated successfully'))
    })
  })

  describe('credential form seeding per open', () => {
    const openEditFor = async (user: ReturnType<typeof userEvent.setup>, label: string) => {
      const rows = screen.getAllByRole('row')
      const credRow = rows.find(r => r.innerHTML.includes(label))
      await user.click(within(credRow!).getAllByRole('button')[1]) // 0=Test, 1=Edit
    }

    it('shows the stored values on each edit, discarding unsaved edits from a previous open', async () => {
      const user = userEvent.setup()
      renderWithClient(
        <CredentialManager
          open={true}
          onOpenChange={mockOnOpenChange}
          provider={mockProvider}
          providerTypeInfo={mockProviderTypeInfo}
        />
      )

      await openEditFor(user, 'Main Zone')
      await user.clear(screen.getByLabelText(/Label/i))
      await user.type(screen.getByLabelText(/Label/i), 'Scratch')
      await user.click(screen.getByRole('button', { name: 'Cancel' }))

      await openEditFor(user, 'Main Zone')
      expect(screen.getByLabelText(/Label/i)).toHaveValue('Main Zone')
    })

    it('opens Add with blank create defaults after a prior edit', async () => {
      const user = userEvent.setup()
      renderWithClient(
        <CredentialManager
          open={true}
          onOpenChange={mockOnOpenChange}
          provider={mockProvider}
          providerTypeInfo={mockProviderTypeInfo}
        />
      )

      await openEditFor(user, 'Main Zone')
      expect(screen.getByLabelText(/Label/i)).toHaveValue('Main Zone')
      await user.click(screen.getByRole('button', { name: 'Cancel' }))

      await user.click(screen.getByText('Add Credential'))
      expect(screen.getByLabelText(/Label/i)).toHaveValue('')
      expect(screen.getByLabelText('Zone Filter')).toHaveValue('')
    })
  })

  describe('Regression: real API shape (no numeric id field)', () => {
    it('renders and performs test/delete actions when credentials have only a uuid and no numeric id', async () => {
      // This mirrors the actual API response shape: DNSProviderCredential never
      // includes a numeric `id`, only `uuid`. Previously credential.id was used
      // for the row key, action handlers, and mutation payloads, which would
      // all evaluate to `undefined` against the real API (GitHub #1361).
      const user = userEvent.setup()
      const apiShapedCredential: DNSProviderCredential = {
        uuid: 'real-api-cred-uuid-1',
        dns_provider_id: 1,
        label: 'Main Zone',
        zone_filter: 'example.com',
        enabled: true,
        propagation_timeout: 120,
        key_version: 1,
        success_count: 15,
        failure_count: 0,
        created_at: '2025-01-01T00:00:00Z',
        updated_at: '2025-01-01T00:00:00Z',
      }

      vi.mocked(useCredentials).mockReturnValue(
        createCredentialsQueryResult({ data: [apiShapedCredential] })
      )
      mockTestMutate.mockResolvedValue({ success: true, message: 'Test passed' })

      expect(() =>
        renderWithClient(
          <CredentialManager
            open={true}
            onOpenChange={mockOnOpenChange}
            provider={mockProvider}
            providerTypeInfo={mockProviderTypeInfo}
          />
        )
      ).not.toThrow()

      expect(screen.getByText('Main Zone')).toBeInTheDocument()

      const credRow = screen.getByText('Main Zone').closest('tr')
      const testBtn = credRow?.querySelectorAll('button')[0]
      const deleteBtn = credRow?.querySelectorAll('button')[2]

      await user.click(testBtn!)
      await waitFor(() => {
        expect(mockTestMutate).toHaveBeenCalledWith({
          providerId: 'uuid-1',
          credentialId: 'real-api-cred-uuid-1',
        })
      })

      await user.click(deleteBtn!)
      await user.click(screen.getByRole('button', { name: 'Delete' }))
      await waitFor(() => {
        expect(mockDeleteMutate).toHaveBeenCalledWith({
          providerId: 'uuid-1',
          credentialId: 'real-api-cred-uuid-1',
        })
      })
    })
  })
})

describe('Test in the credential form', () => {
  it('shows the server reason when the test request fails', async () => {
    const user = userEvent.setup()
    const { toast } = await import('../../utils/toast')
    const testCredential = vi.fn().mockRejectedValue({ response: { data: { error: 'Provider not found' } } })
    vi.mocked(useCredentials).mockReturnValue(createCredentialsQueryResult())
    vi.mocked(useTestCredential).mockReturnValue(createMutationResult(testCredential))

    renderWithClient(
      <CredentialManager open onOpenChange={vi.fn()} provider={mockProvider} providerTypeInfo={mockProviderTypeInfo} />
    )
    const row = screen.getByText('Main Zone').closest('tr')!
    await user.click(within(row).getAllByRole('button')[1]) // 0=Test, 1=Edit
    await user.click(screen.getByRole('button', { name: 'Test' }))

    await waitFor(() => expect(toast.error).toHaveBeenCalledWith('Credential test failed: Provider not found'))
  })
})

describe('test result texts', () => {
  it.each([
    { where: 'list', button: 'Test Main Zone' },
    { where: 'form', button: 'Test' },
  ])('uses the server text, else a translated one, in the $where', async ({ where, button }) => {
    const user = userEvent.setup()
    const { toast } = await import('../../utils/toast')
    vi.clearAllMocks()
    const testCredential = vi
      .fn()
      .mockResolvedValueOnce({ success: true })
      .mockResolvedValueOnce({ success: true, message: 'Reached Cloudflare' })
      .mockResolvedValueOnce({ success: false })
      .mockResolvedValueOnce({ success: false, error: 'Token expired' })
    vi.mocked(useCredentials).mockReturnValue(createCredentialsQueryResult())
    vi.mocked(useTestCredential).mockReturnValue(createMutationResult(testCredential))
    renderWithClient(
      <CredentialManager open onOpenChange={vi.fn()} provider={mockProvider} providerTypeInfo={mockProviderTypeInfo} />
    )
    if (where === 'form') await user.click(screen.getByRole('button', { name: 'Edit Main Zone' }))
    for (let run = 0; run < 4; run++) await user.click(screen.getByRole('button', { name: button }))

    expect(vi.mocked(toast.success).mock.calls).toEqual([['Credential test passed'], ['Reached Cloudflare']])
    expect(vi.mocked(toast.error).mock.calls).toEqual([['Credential test failed'], ['Token expired']])
  })
})

describe('CredentialManager field kinds and names', () => {
  const rfc2136: DNSProviderTypeInfo = {
    type: 'rfc2136',
    name: 'RFC 2136',
    supports_automatic_certificates: true,
    fields: [
      { name: 'key', label: 'Key File', type: 'textarea', required: true, placeholder: '{...}', hint: 'Paste it' },
      {
        name: 'tsig_algorithm',
        label: 'TSIG Algorithm',
        type: 'select',
        required: false,
        options: [{ value: 'hmac-sha512', label: 'HMAC-SHA512' }],
      },
    ],
  }
  const create = vi.fn()

  const openManager = () => {
    vi.clearAllMocks()
    vi.mocked(useCredentials).mockReturnValue(createCredentialsQueryResult())
    vi.mocked(useCreateCredential).mockReturnValue(createMutationResult(create))
    vi.mocked(useUpdateCredential).mockReturnValue(createMutationResult(vi.fn()))
    renderWithClient(
      <CredentialManager open onOpenChange={vi.fn()} provider={mockProvider} providerTypeInfo={rfc2136} />
    )
    return userEvent.setup()
  }

  it('offers a select and a multi-line field, and sends their values', async () => {
    const user = openManager()
    await user.click(screen.getByRole('button', { name: 'Add Credential' }))
    await user.type(screen.getByLabelText(/^Label/), 'Zone')

    const key = screen.getByRole('textbox', { name: 'Key File' })
    expect(key.tagName).toBe('TEXTAREA')
    expect(key).toBeRequired()
    expect(key).toHaveAttribute('placeholder', '{...}')
    expect(screen.getByText('Paste it')).toBeInTheDocument()
    await user.type(key, 'line 1{enter}line 2')
    const algorithm = screen.getByRole('combobox', { name: 'TSIG Algorithm' })
    expect(algorithm).toHaveTextContent('Select TSIG Algorithm')
    await user.click(algorithm)
    await user.click(screen.getByRole('option', { name: 'HMAC-SHA512' }))
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(create).toHaveBeenCalled())
    expect((create.mock.calls[0][0] as { data: CredentialRequest }).data.credentials).toEqual({
      key: 'line 1\nline 2',
      tsig_algorithm: 'hmac-sha512',
    })
  })

  it('keeps the saved values when a typed one is cleared again', async () => {
    const update = vi.fn()
    const user = openManager()
    vi.mocked(useUpdateCredential).mockReturnValue(createMutationResult(update))
    await user.click(screen.getByRole('button', { name: 'Edit Main Zone' }))
    const key = screen.getByRole('textbox', { name: 'Key File' })
    await user.type(key, 'x')
    await user.clear(key)
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(update).toHaveBeenCalled())
    expect((update.mock.calls[0][0] as { data: CredentialRequest }).data.credentials).toEqual({})
  })

  it('says that filling in a field replaces all of them, only when editing', async () => {
    const user = openManager()
    await user.click(screen.getByRole('button', { name: 'Add Credential' }))
    expect(screen.queryByText(/replaces all saved ones/)).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    await user.click(screen.getByRole('button', { name: 'Edit Main Zone' }))
    expect(screen.getByText(/replaces all saved ones/)).toBeInTheDocument()
  })

  it('names the missing required fields', async () => {
    const { toast } = await import('../../utils/toast')
    const user = openManager()
    await user.click(screen.getByRole('button', { name: 'Add Credential' }))
    await user.type(screen.getByLabelText(/^Label/), 'Zone')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(toast.error).toHaveBeenCalledWith('Missing required fields: Key File')
    expect(create).not.toHaveBeenCalled()
  })

  it('asks for no values when editing, and says how to keep the saved ones', async () => {
    const user = openManager()
    await user.click(screen.getByRole('button', { name: 'Edit Main Zone' }))

    const key = screen.getByRole('textbox', { name: 'Key File' })
    expect(key).not.toBeRequired()
    expect(key).toHaveAttribute('placeholder', '(leave all blank to keep existing)')
  })

  it('names the credential on each icon button', () => {
    openManager()
    for (const name of ['Test Main Zone', 'Edit Main Zone', 'Delete Main Zone']) {
      expect(screen.getByRole('button', { name })).toBeInTheDocument()
    }
  })
})

describe('CredentialManager roles', () => {
  beforeEach(() => {
    roleState.role = 'admin'
    vi.mocked(useCredentials).mockReturnValue(createCredentialsQueryResult())
  })

  it('shows add and per-credential action buttons to an administrator', () => {
    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={vi.fn()}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    expect(screen.getByText('Add Credential')).toBeInTheDocument()
    expect(within(screen.getByRole('table')).getAllByRole('button')).toHaveLength(3)
  })

  it('shows the credential list read-only to a standard user', () => {
    roleState.role = 'user'
    renderWithClient(
      <CredentialManager
        open={true}
        onOpenChange={vi.fn()}
        provider={mockProvider}
        providerTypeInfo={mockProviderTypeInfo}
      />
    )

    expect(screen.queryByText('Add Credential')).not.toBeInTheDocument()
    expect(within(screen.getByRole('table')).queryAllByRole('button')).toHaveLength(0)
    expect(screen.getByText('Main Zone')).toBeInTheDocument()
    expect(screen.getByText('example.com')).toBeInTheDocument()
  })
})
