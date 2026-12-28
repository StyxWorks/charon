import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, it, expect, vi, beforeEach } from 'vitest';

import { useDNSProviderTypes } from '../../hooks/useDNSProviders';
import DNSProviderForm from '../DNSProviderForm';

import type { DNSProvider } from '../../api/dnsProviders';

// Mock the hooks
const mockCreateMutation = {
  mutateAsync: vi.fn(),
  isPending: false,
};
const mockUpdateMutation = {
  mutateAsync: vi.fn(),
  isPending: false,
};
const mockTestCredentialsMutation = {
  mutateAsync: vi.fn(),
  isPending: false,
};
const mockEnableMultiCredentialsMutation = {
  mutateAsync: vi.fn(),
  isPending: false,
};

// Components under test read the caller's role; default to an administrator.
vi.mock('../../hooks/useAuth', () => ({
  useAuth: () => ({ user: { user_id: 1, role: 'admin' } }),
}));

vi.mock('../../hooks/useDNSProviders', () => ({
  useDNSProviderTypes: vi.fn(() => ({
    data: [
      {
        type: 'cloudflare',
        name: 'Cloudflare',
        supports_automatic_certificates: true,
        fields: [
          { name: 'api_token', label: 'API Token', type: 'password', required: true }
        ]
      },
      {
        type: 'route53',
        name: 'Route53',
        supports_automatic_certificates: true,
        fields: [
            { name: 'access_key_id', label: 'Access Key ID', type: 'text', required: true },
            { name: 'secret_access_key', label: 'Secret Access Key', type: 'password', required: true }
        ]
      },
      { type: 'manual', name: 'Manual', supports_automatic_certificates: false, fields: [] }
    ],
    isLoading: false,
  })),
  useDNSProviderMutations: vi.fn(() => ({
    createMutation: mockCreateMutation,
    updateMutation: mockUpdateMutation,
    testCredentialsMutation: mockTestCredentialsMutation,
  })),
}));

vi.mock('../../hooks/useCredentials', () => ({
  useEnableMultiCredentials: vi.fn(() => mockEnableMultiCredentialsMutation),
}));

// Mock CredentialManager component to avoid complex nested testing
vi.mock('../CredentialManager', () => ({
  default: () => <div data-testid="credential-manager">Credential Manager Mock</div>,
}));

// Mock translations
vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => {
      const translations: Record<string, string> = {
        'dnsProviders.addProvider': 'Add DNS Provider',
        'dnsProviders.editProvider': 'Edit DNS Provider',
        'dnsProviders.providerName': 'Provider Name',
        'dnsProviders.providerType': 'Provider Type',
        'dnsProviders.propagationTimeout': 'Propagation Timeout (seconds)',
        'dnsProviders.setAsDefault': 'Set as default provider',
        'dnsProviders.advancedSettings': 'Advanced Settings',
        'dnsProviders.testConnection': 'Test Connection',
        'dnsProviders.testSuccess': 'Connection test successful',
        'dnsProviders.testFailed': 'Connection test failed',
        'common.create': 'Create',
        'common.update': 'Update',
        'common.cancel': 'Cancel',
      };
      return translations[key] || key;
    },
  }),
}));

describe('DNSProviderForm', () => {
  const defaultProps = {
    open: true,
    onOpenChange: vi.fn(),
    onSuccess: vi.fn(),
  };

  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('renders correctly in add mode', () => {
    render(<DNSProviderForm {...defaultProps} />);

    expect(screen.getByText('Add DNS Provider')).toBeInTheDocument();
    expect(screen.getByLabelText('Provider Name')).toBeInTheDocument();
    // Use role to find the trigger specifically
    expect(screen.getByRole('combobox', { name: 'Provider Type' })).toBeInTheDocument();
  });

  it('populates fields when editing', async () => {
    const provider = {
      uuid: 'prov-uuid',
      name: 'My Cloudflare',
      provider_type: 'cloudflare' as const,
      is_default: true,
      enabled: true,
      propagation_timeout: 180,
      use_multi_credentials: false,
      zone_credential_count: 0,
      has_credentials: true,
      success_count: 0,
      failure_count: 0,
      created_at: '2023-01-01',
      updated_at: '2023-01-01',
    };

    render(<DNSProviderForm {...defaultProps} provider={provider} />);

    expect(screen.getByText('Edit DNS Provider')).toBeInTheDocument();
    expect(screen.getByDisplayValue('My Cloudflare')).toBeInTheDocument();

    await waitFor(() => {
        expect(screen.getByLabelText(/^API Token/)).toBeInTheDocument();
    });
  });

  it('handles form submission for creation', async () => {
    const user = userEvent.setup();
    render(<DNSProviderForm {...defaultProps} />);

    await user.type(screen.getByLabelText('Provider Name'), 'New Provider');

    const typeSelectTrigger = screen.getByRole('combobox', { name: 'Provider Type' });
    await user.click(typeSelectTrigger);

    // Select option by role to distinguish from trigger text
    await user.click(screen.getByRole('option', { name: 'Cloudflare' }));

    const tokenInput = await screen.findByLabelText(/^API Token/);
    await user.type(tokenInput, 'my-token');

    mockCreateMutation.mutateAsync.mockResolvedValue({});
    await user.click(screen.getByRole('button', { name: 'Create' }));

    expect(mockCreateMutation.mutateAsync).toHaveBeenCalledWith(expect.objectContaining({
      name: 'New Provider',
      provider_type: 'cloudflare',
      credentials: { api_token: 'my-token' },
    }));
    expect(defaultProps.onSuccess).toHaveBeenCalled();
  });

  it('handles validation failure (missing required fields)', async () => {
    const user = userEvent.setup();
    render(<DNSProviderForm {...defaultProps} />);

    await user.type(screen.getByLabelText('Provider Name'), 'New Provider');

    // Type is not selected, submit button should be disabled
    const submitBtn = screen.getByRole('button', { name: 'Create' });
    expect(submitBtn).toBeDisabled();
  });

  it('tests connection', async () => {
    const user = userEvent.setup();
    render(<DNSProviderForm {...defaultProps} />);

    await user.type(screen.getByLabelText('Provider Name'), 'Test Prov');
    await user.click(screen.getByRole('combobox', { name: 'Provider Type' }));
    await user.click(screen.getByRole('option', { name: 'Cloudflare' }));
    await user.type(screen.getByLabelText(/^API Token/), 'token');

    mockTestCredentialsMutation.mutateAsync.mockResolvedValue({ success: true, message: 'Connection valid' });

    await user.click(screen.getByRole('button', { name: 'Test Connection' }));

    expect(mockTestCredentialsMutation.mutateAsync).toHaveBeenCalledWith(expect.objectContaining({
        provider_type: 'cloudflare',
        credentials: { api_token: 'token' }
    }));

    expect(await screen.findByText('Connection test successful')).toBeInTheDocument();
  });

  it('handles test connection failure', async () => {
    const user = userEvent.setup();
    render(<DNSProviderForm {...defaultProps} />);

    await user.type(screen.getByLabelText('Provider Name'), 'Test Prov');
    await user.click(screen.getByRole('combobox', { name: 'Provider Type' }));
    await user.click(screen.getByRole('option', { name: 'Cloudflare' }));
    await user.type(screen.getByLabelText(/^API Token/), 'token');

    // Simulate error response structure
    const errorResponse = {
        response: { data: { error: 'Invalid token' } }
    };
    mockTestCredentialsMutation.mutateAsync.mockRejectedValue(errorResponse);

    await user.click(screen.getByRole('button', { name: 'Test Connection' }));

    expect(await screen.findByText('Connection test failed')).toBeInTheDocument();
    expect(await screen.findByText('Invalid token')).toBeInTheDocument();
  });

  it('toggles advanced settings', async () => {
    const user = userEvent.setup();
    render(<DNSProviderForm {...defaultProps} />);

    expect(screen.queryByLabelText('Propagation Timeout (seconds)')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Advanced Settings' }));

    expect(screen.getByLabelText('Propagation Timeout (seconds)')).toBeInTheDocument();
    expect(screen.queryByLabelText(/polling/i)).not.toBeInTheDocument();
    expect(screen.getByLabelText('Set as default provider')).toBeInTheDocument();
  });
});

describe('DNSProviderForm form seeding', () => {
  const providerA = {
    uuid: 'prov-a',
    name: 'Provider A',
    provider_type: 'cloudflare' as const,
    is_default: false,
    enabled: true,
    propagation_timeout: 180,
    use_multi_credentials: false,
    zone_credential_count: 0,
    has_credentials: true,
    success_count: 0,
    failure_count: 0,
    created_at: '2023-01-01',
    updated_at: '2023-01-01',
  };
  const providerB = { ...providerA, uuid: 'prov-b', name: 'Provider B' };

  const form = (open: boolean, provider: typeof providerA | null) => (
    <DNSProviderForm open={open} onOpenChange={vi.fn()} onSuccess={vi.fn()} provider={provider} />
  );

  it('re-seeds the name when the provider changes while open', () => {
    const { rerender } = render(form(true, providerA));
    expect(screen.getByDisplayValue('Provider A')).toBeInTheDocument();

    rerender(form(true, providerB));
    expect(screen.getByDisplayValue('Provider B')).toBeInTheDocument();
    expect(screen.queryByDisplayValue('Provider A')).not.toBeInTheDocument();
  });

  it('discards unsaved edits when reopened', async () => {
    const user = userEvent.setup();
    const { rerender } = render(form(true, providerA));
    await user.clear(screen.getByLabelText('Provider Name'));
    await user.type(screen.getByLabelText('Provider Name'), 'Edited');

    rerender(form(false, providerA));
    rerender(form(true, providerA));
    expect(screen.getByLabelText('Provider Name')).toHaveValue('Provider A');
  });

  it('resets to blank add-mode values when the provider is cleared', () => {
    const { rerender } = render(form(true, providerA));
    rerender(form(true, null));
    expect(screen.getByLabelText('Provider Name')).toHaveValue('');
    expect(screen.getByText('Add DNS Provider')).toBeInTheDocument();
  });
});

describe('DNSProviderForm save', () => {
  const provider: DNSProvider = {
    uuid: 'prov-uuid',
    name: 'My Cloudflare',
    provider_type: 'cloudflare',
    is_default: false,
    enabled: true,
    use_multi_credentials: false,
    zone_credential_count: 0,
    propagation_timeout: 180,
    has_credentials: true,
    success_count: 0,
    failure_count: 0,
    created_at: '2023-01-01',
    updated_at: '2023-01-01',
  };
  const multiProvider: DNSProvider = { ...provider, use_multi_credentials: true, zone_credential_count: 2 };
  const refusal = (error: string) => ({ response: { status: 400, data: { error } } });

  const renderForm = (current: DNSProvider | null = null) => {
    const props = { onOpenChange: vi.fn(), onSuccess: vi.fn() };
    const view = render(<DNSProviderForm open provider={current} {...props} />);
    return { user: userEvent.setup(), ...props, ...view };
  };
  type User = ReturnType<typeof userEvent.setup>;

  const pickType = async (user: User, name: string) => {
    await user.click(screen.getByRole('combobox', { name: 'Provider Type' }));
    await user.click(screen.getByRole('option', { name }));
  };
  const multiBox = () => screen.getByRole('checkbox', { name: 'credentials.useMultiCredentials' });
  const save = (user: User) => user.click(screen.getByRole('button', { name: /^(Create|Update)$/ }));
  const sentUpdate = () => mockUpdateMutation.mutateAsync.mock.calls[0][0].data as Record<string, unknown>;

  beforeEach(() => {
    vi.resetAllMocks();
    mockUpdateMutation.isPending = false;
    mockEnableMultiCredentialsMutation.isPending = false;
  });

  describe('errors (GitHub #2494)', () => {
    it('shows the server message, keeps the values, and clears the message on the next submit', async () => {
      mockCreateMutation.mutateAsync.mockRejectedValueOnce(refusal('invalid credentials: api_token'));
      const { user, onOpenChange, onSuccess } = renderForm();
      await user.type(screen.getByLabelText('Provider Name'), 'New');
      await pickType(user, 'Cloudflare');
      await user.type(screen.getByLabelText(/^API Token/), 'bad');
      await save(user);

      const alert = await screen.findByRole('alert');
      expect(alert).toHaveTextContent('invalid credentials: api_token');
      expect(alert.compareDocumentPosition(screen.getByRole('button', { name: 'Cancel' }))).toBe(
        Node.DOCUMENT_POSITION_FOLLOWING
      );
      expect(screen.getByLabelText(/^API Token/)).toHaveValue('bad');
      expect(onSuccess).not.toHaveBeenCalled();
      expect(onOpenChange).not.toHaveBeenCalled();

      mockCreateMutation.mutateAsync.mockResolvedValueOnce({});
      await save(user);
      await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    });

    it('falls back to a translated message', async () => {
      mockUpdateMutation.mutateAsync.mockRejectedValueOnce(new Error('Network Error'));
      const { user } = renderForm(provider);
      await save(user);

      expect(await screen.findByRole('alert')).toHaveTextContent('dnsProviders.saveFailed');
    });

    it('clears the message and the old credential values when the type changes', async () => {
      mockCreateMutation.mutateAsync.mockRejectedValueOnce(refusal('refused')).mockResolvedValueOnce({});
      const { user } = renderForm();
      await user.type(screen.getByLabelText('Provider Name'), 'New');
      await pickType(user, 'Cloudflare');
      await user.type(screen.getByLabelText(/^API Token/), 'cf-token');
      await save(user);
      await screen.findByRole('alert');

      await pickType(user, 'Route53');
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
      await user.type(screen.getByLabelText(/^Access Key ID/), 'id');
      await user.type(screen.getByLabelText(/^Secret Access Key/), 'secret');
      await save(user);

      expect(mockCreateMutation.mutateAsync.mock.calls[1][0].credentials).toEqual({
        access_key_id: 'id',
        secret_access_key: 'secret',
      });
    });

    it('shows a translated reason when the connection test cannot reach the server', async () => {
      mockTestCredentialsMutation.mutateAsync.mockRejectedValueOnce(new Error('Network Error'));
      const { user } = renderForm(provider);
      await user.click(screen.getByRole('button', { name: 'Test Connection' }));

      expect(await screen.findAllByText('Connection test failed')).toHaveLength(2);
      expect(screen.queryByText('Network Error')).not.toBeInTheDocument();
    });

    it('clears the message when reopened', async () => {
      mockUpdateMutation.mutateAsync.mockRejectedValueOnce(refusal('refused'));
      const { user, rerender } = renderForm(provider);
      await save(user);
      await screen.findByRole('alert');

      const props = { provider, onOpenChange: vi.fn(), onSuccess: vi.fn() };
      rerender(<DNSProviderForm open={false} {...props} />);
      rerender(<DNSProviderForm open {...props} />);
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    });

    it('stays open while a save runs', async () => {
      mockUpdateMutation.isPending = true;
      const { user, onOpenChange } = renderForm(provider);
      await user.keyboard('{Escape}');
      expect(onOpenChange).not.toHaveBeenCalled();
    });

    it('closes on Cancel', async () => {
      const { user, onOpenChange } = renderForm(provider);
      await user.click(screen.getByRole('button', { name: 'Cancel' }));
      expect(onOpenChange).toHaveBeenCalledWith(false);
      expect(mockUpdateMutation.mutateAsync).not.toHaveBeenCalled();
    });
  });

  describe('provider types (GitHub #2492)', () => {
    it('offers Retry when the types cannot be loaded, and still names the type of a saved provider', async () => {
      const refetch = vi.fn();
      vi.mocked(useDNSProviderTypes).mockReturnValue({
        data: undefined,
        isLoading: false,
        isError: true,
        refetch,
      } as unknown as ReturnType<typeof useDNSProviderTypes>);
      const { user } = renderForm(provider);

      expect(screen.getByText('dnsProviders.typesLoadFailed')).toBeInTheDocument();
      expect(screen.getByRole('combobox', { name: 'Provider Type' })).toHaveTextContent('dnsProviders.types.cloudflare');
      expect(screen.queryByLabelText(/^API Token/)).not.toBeInTheDocument();
      await user.click(screen.getByRole('button', { name: 'dnsProviders.retry' }));
      expect(refetch).toHaveBeenCalledOnce();
    });

    it('renders and sends every field kind, with hints and the documentation link', async () => {
      const field = (name: string, type: string, extra = {}) => ({ name, label: name, type, required: false, hint: `${name} hint`, ...extra });
      vi.mocked(useDNSProviderTypes).mockReturnValue({
        data: [
          {
            type: 'script',
            name: 'Script',
            supports_automatic_certificates: false,
            documentation_url: 'https://docs.example.com',
            fields: [
              field('algorithm', 'select', { options: [{ value: 'hmac-sha256', label: 'HMAC SHA-256' }] }),
              field('key_file', 'textarea', { required: true }),
              field('create_script', 'text'),
            ],
          },
        ],
        isLoading: false,
        isError: false,
      } as unknown as ReturnType<typeof useDNSProviderTypes>);
      const { user } = renderForm();
      await user.type(screen.getByLabelText('Provider Name'), 'Scripted');
      await pickType(user, 'Script');
      expect(screen.getByRole('link')).toHaveAttribute('href', 'https://docs.example.com');
      for (const name of ['algorithm', 'key_file', 'create_script']) {
        expect(screen.getByText(`${name} hint`)).toBeInTheDocument();
      }
      await user.click(screen.getByRole('combobox', { name: 'algorithm' }));
      await user.click(screen.getByRole('option', { name: 'HMAC SHA-256' }));
      await user.type(screen.getByLabelText(/^key_file/), 'line');
      await user.type(screen.getByLabelText('Script Path'), '/run.sh');
      await user.click(screen.getByRole('button', { name: 'Advanced Settings' }));
      await user.click(screen.getByLabelText('Set as default provider'));
      await save(user);

      expect(mockCreateMutation.mutateAsync).toHaveBeenCalledWith(
        expect.objectContaining({
          credentials: { algorithm: 'hmac-sha256', key_file: 'line', create_script: '/run.sh' },
          is_default: true,
        })
      );
    });

    it('shows the notice only for a type that cannot issue certificates automatically', async () => {
      const { user } = renderForm();
      await pickType(user, 'Cloudflare');
      expect(screen.queryByText('dnsProviders.noAutomationNotice')).not.toBeInTheDocument();
      await pickType(user, 'Manual');
      expect(screen.getByText('dnsProviders.noAutomationNotice')).toBeInTheDocument();
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    });
  });

  describe('propagation timeout (GitHub #2490)', () => {
    it('starts blank for a new provider and sends 0', async () => {
      const { user } = renderForm();
      await user.type(screen.getByLabelText('Provider Name'), 'By hand');
      await pickType(user, 'Manual');
      await user.click(screen.getByRole('button', { name: 'Advanced Settings' }));
      expect(screen.getByLabelText('Propagation Timeout (seconds)')).toHaveValue(null);
      await save(user);

      expect(mockCreateMutation.mutateAsync).toHaveBeenCalledWith({
        name: 'By hand',
        provider_type: 'manual',
        credentials: {},
        propagation_timeout: 0,
        is_default: false,
      });
    });

    it('sends the typed value, or 0 when cleared', async () => {
      mockUpdateMutation.mutateAsync.mockRejectedValue(refusal('refused')); // keeps the form open
      const { user } = renderForm(provider);
      await user.click(screen.getByRole('button', { name: 'Advanced Settings' }));
      const timeout = screen.getByLabelText('Propagation Timeout (seconds)');
      expect(timeout).toHaveValue(180);
      await user.clear(timeout);
      await save(user);
      await user.type(timeout, '240');
      await save(user);

      const sent = mockUpdateMutation.mutateAsync.mock.calls.map(([{ data }]) => data.propagation_timeout);
      expect(sent).toEqual([0, 240]);
    });
  });

  it('says that filling in a field replaces all of them, only when editing', async () => {
    const { user, unmount } = renderForm();
    await pickType(user, 'Cloudflare');
    expect(screen.queryByText('credentials.replaceAllHint')).not.toBeInTheDocument();
    unmount();

    renderForm(provider);
    expect(screen.getByText('credentials.replaceAllHint')).toBeInTheDocument();
  });

  describe('multi-credential mode (GitHub #2497, #2499)', () => {
    it('sends no credentials and no mode when the mode is off and the fields are blank', async () => {
      const { user } = renderForm(provider);
      expect(screen.queryByText('credentials.keepCredentialsHint')).not.toBeInTheDocument();
      await user.type(screen.getByLabelText(/^API Token/), 'x');
      await user.clear(screen.getByLabelText(/^API Token/));
      await save(user);

      expect(sentUpdate()).toEqual({ name: 'My Cloudflare', propagation_timeout: 180, is_default: false });
    });

    it('hides the credential fields and the test while the box is checked', async () => {
      const { user } = renderForm(multiProvider);
      expect(multiBox()).toBeChecked();
      expect(screen.queryByLabelText(/^API Token/)).not.toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Test Connection' })).not.toBeInTheDocument();
      expect(screen.getByText('credentials.multiCredentialInfo')).toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: 'credentials.manageCredentials' }));
      expect(screen.getByTestId('credential-manager')).toBeInTheDocument();
      await save(user);

      expect(sentUpdate()).not.toHaveProperty('credentials');
      expect(sentUpdate()).not.toHaveProperty('use_multi_credentials');
    });

    it('turns the mode off on save, without a prompt and without credentials when they are blank', async () => {
      const confirmSpy = vi.spyOn(window, 'confirm');
      const { user } = renderForm(multiProvider);
      await user.click(multiBox());

      expect(confirmSpy).not.toHaveBeenCalled();
      expect(multiBox()).not.toBeChecked();
      expect(screen.getByText('credentials.disableWarning')).toBeInTheDocument();
      expect(screen.getByText('credentials.keepCredentialsHint')).toBeInTheDocument();
      expect(screen.getByLabelText(/^API Token/)).not.toBeRequired();
      expect(mockUpdateMutation.mutateAsync).not.toHaveBeenCalled();
      await save(user);

      expect(sentUpdate()).toMatchObject({ use_multi_credentials: false });
      expect(sentUpdate()).not.toHaveProperty('credentials');
    });

    it('sends new credentials with the mode when they are filled in', async () => {
      const { user } = renderForm(multiProvider);
      await user.click(multiBox());
      await user.type(screen.getByLabelText(/^API Token/), 'new-token');
      await save(user);

      expect(sentUpdate()).toMatchObject({ use_multi_credentials: false, credentials: { api_token: 'new-token' } });
    });

    it('drops typed values when the box is checked again, without calling the server', async () => {
      const { user } = renderForm(multiProvider);
      await user.click(multiBox());
      await user.type(screen.getByLabelText(/^API Token/), 'typed');
      await user.click(multiBox());

      expect(mockEnableMultiCredentialsMutation.mutateAsync).not.toHaveBeenCalled();
      await user.click(multiBox());
      expect(screen.getByLabelText(/^API Token/)).toHaveValue('');
      await user.click(multiBox());
      await save(user);
      expect(sentUpdate()).not.toHaveProperty('credentials');
    });

    it('turns on at once when no zone credentials exist, and drops typed values and the test result', async () => {
      mockTestCredentialsMutation.mutateAsync.mockResolvedValue({ success: true, message: 'Connection valid' });
      mockEnableMultiCredentialsMutation.mutateAsync.mockResolvedValue(undefined);
      const { user } = renderForm(provider);
      await user.type(screen.getByLabelText(/^API Token/), 'typed');
      await user.click(screen.getByRole('button', { name: 'Test Connection' }));
      expect(await screen.findByText('Connection valid')).toBeInTheDocument();

      await user.click(multiBox());
      await waitFor(() => expect(multiBox()).toBeChecked());
      expect(mockEnableMultiCredentialsMutation.mutateAsync).toHaveBeenCalledWith('prov-uuid');
      expect(screen.queryByText('credentials.enableWarning')).not.toBeInTheDocument();

      await user.click(multiBox());
      expect(screen.getByLabelText(/^API Token/)).toHaveValue('');
      expect(screen.queryByText('Connection valid')).not.toBeInTheDocument();
      await save(user);
      expect(sentUpdate()).toMatchObject({ use_multi_credentials: false });
    });

    it('asks first when zone credentials were kept', async () => {
      mockEnableMultiCredentialsMutation.mutateAsync.mockResolvedValue(undefined);
      const { user } = renderForm({ ...provider, zone_credential_count: 1 });

      await user.click(multiBox());
      const prompt = await screen.findByRole('dialog', { name: 'credentials.enableWarningTitle' });
      expect(within(prompt).getByText('credentials.enableWarning')).toBeInTheDocument();
      await user.click(within(prompt).getByRole('button', { name: 'Cancel' }));
      expect(mockEnableMultiCredentialsMutation.mutateAsync).not.toHaveBeenCalled();
      expect(multiBox()).not.toBeChecked();

      await user.click(multiBox());
      await user.click(await screen.findByRole('button', { name: 'credentials.enableConfirm' }));
      expect(mockEnableMultiCredentialsMutation.mutateAsync).toHaveBeenCalledWith('prov-uuid');
      await waitFor(() => expect(multiBox()).toBeChecked());
    });

    it.each([
      { error: refusal('saved credentials cannot be used'), text: 'saved credentials cannot be used' },
      { error: new Error('Network Error'), text: 'credentials.enableFailed' },
    ])('shows "$text" when turning on fails, and leaves the box clear', async ({ error, text }) => {
      mockEnableMultiCredentialsMutation.mutateAsync.mockRejectedValue(error);
      const { user } = renderForm(provider);
      await user.click(multiBox());

      expect(await screen.findByRole('alert')).toHaveTextContent(text);
      expect(multiBox()).not.toBeChecked();
    });
  });
});
