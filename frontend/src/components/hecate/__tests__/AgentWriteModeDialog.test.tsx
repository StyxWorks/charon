import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { toast } from 'react-hot-toast';
import { MemoryRouter } from 'react-router';
import { describe, it, expect, vi, beforeEach } from 'vitest';

import { type OrthrusAgent } from '../../../api/orthrus';
import { AgentWriteModeDialog } from '../AgentWriteModeDialog';

const mockPatch = vi.fn();
let mockProxyStatus: Record<string, unknown> | undefined;

vi.mock('../../../hooks/useOrthrus', () => ({
  usePatchAgent: () => ({ mutate: mockPatch, isPending: false }),
  useAgentProxyStatus: () => ({ data: mockProxyStatus }),
}));

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, opts?: Record<string, string>) =>
      opts?.name ? `${key}:${opts.name}` : key,
  }),
}));

vi.mock('react-hot-toast', () => ({
  toast: {
    success: vi.fn(),
  },
}));

const mockToast = vi.mocked(toast);

/** Live limits the server reports when the agent runs with the default write request limit. */
const LIVE_RATE_DEFAULTS = {
  configured_write_rate_burst: 5,
  configured_write_rate_per_minute: 30,
  active_write_rate_burst: 5,
  active_write_rate_per_minute: 30,
};

const baseAgent: OrthrusAgent = {
  uuid: 'agent-1',
  name: 'Test Agent',
  status: 'online',
  capabilities: '["proxy"]',
  hecate_tunnel_uuid: undefined,
  resolved_address: undefined,
  device_id: undefined,
  created_at: '2025-01-01T00:00:00Z',
  updated_at: '2025-01-01T00:00:00Z',
  external_proxy_port: 2375,
  write_enabled: false,
};

const renderDialog = (agent: OrthrusAgent = baseAgent, open = true, onClose = vi.fn()) =>
  render(
    <MemoryRouter>
      <AgentWriteModeDialog agent={agent} open={open} onClose={onClose} />
    </MemoryRouter>,
  );

beforeEach(() => {
  mockPatch.mockReset();
  mockToast.success.mockReset();
  mockProxyStatus = undefined;
});

describe('AgentWriteModeDialog', () => {
  describe('off by default', () => {
    it('toggle reflects write_enabled: false and no confirmation input is shown', () => {
      renderDialog();
      expect(screen.getByRole('switch')).not.toBeChecked();
      expect(screen.queryByLabelText(/confirmPrompt/)).not.toBeInTheDocument();
    });

  });

  describe('enabling requires typed confirmation', () => {
    it('reveals the confirmation input when toggled on', () => {
      renderDialog();
      fireEvent.click(screen.getByRole('switch'));
      expect(screen.getByLabelText('hecate.writeMode.confirmPrompt:Test Agent')).toBeInTheDocument();
    });

    it('Save is disabled with empty or mismatched confirmation text', () => {
      renderDialog();
      fireEvent.click(screen.getByRole('switch'));

      const saveButton = screen.getByRole('button', { name: 'common.save' });
      expect(saveButton).toBeDisabled();

      const input = screen.getByLabelText('hecate.writeMode.confirmPrompt:Test Agent');
      fireEvent.change(input, { target: { value: 'wrong-name' } });
      expect(saveButton).toBeDisabled();
    });

    it('Save is enabled once the typed value exactly matches the agent name', () => {
      renderDialog();
      fireEvent.click(screen.getByRole('switch'));

      const input = screen.getByLabelText('hecate.writeMode.confirmPrompt:Test Agent');
      fireEvent.change(input, { target: { value: 'Test Agent' } });

      expect(screen.getByRole('button', { name: 'common.save' })).toBeEnabled();
    });

    it('submits write_enabled: true once confirmed', async () => {
      mockPatch.mockImplementation(
        (_args: unknown, { onSuccess }: { onSuccess: (agent: OrthrusAgent) => void }) => {
          onSuccess({ ...baseAgent, write_enabled: true, status: 'offline' });
        },
      );
      const onClose = vi.fn();
      renderDialog(baseAgent, true, onClose);

      fireEvent.click(screen.getByRole('switch'));
      fireEvent.change(screen.getByLabelText('hecate.writeMode.confirmPrompt:Test Agent'), {
        target: { value: 'Test Agent' },
      });
      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      await waitFor(() => {
        expect(mockPatch).toHaveBeenCalledWith(
          { uuid: 'agent-1', req: { write_enabled: true } },
          expect.objectContaining({ onSuccess: expect.any(Function) }),
        );
        expect(onClose).toHaveBeenCalled();
      });
    });
  });

  describe('disabling requires no typed confirmation', () => {
    const enabledAgent: OrthrusAgent = { ...baseAgent, write_enabled: true };

    it('toggle starts checked and no confirmation input appears when turning off', () => {
      renderDialog(enabledAgent);
      expect(screen.getByRole('switch')).toBeChecked();

      fireEvent.click(screen.getByRole('switch'));
      expect(screen.queryByLabelText(/confirmPrompt/)).not.toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'hecate.writeMode.disableConfirm' })).toBeEnabled();
    });

    it('submits write_enabled: false without any confirmation text', async () => {
      mockPatch.mockImplementation(
        (_args: unknown, { onSuccess }: { onSuccess: (agent: OrthrusAgent) => void }) => {
          onSuccess({ ...enabledAgent, write_enabled: false, status: 'online' });
        },
      );
      renderDialog(enabledAgent);

      fireEvent.click(screen.getByRole('switch'));
      fireEvent.click(screen.getByRole('button', { name: 'hecate.writeMode.disableConfirm' }));

      await waitFor(() => {
        expect(mockPatch).toHaveBeenCalledWith(
          { uuid: 'agent-1', req: { write_enabled: false } },
          expect.objectContaining({ onSuccess: expect.any(Function) }),
        );
      });
    });
  });

  describe('restart-required toast', () => {
    const patchAndResolve = (updatedAgent: OrthrusAgent) => {
      mockPatch.mockImplementation(
        (_args: unknown, { onSuccess }: { onSuccess: (agent: OrthrusAgent) => void }) => {
          onSuccess(updatedAgent);
        },
      );
    };

    it('fires when turned on while the agent is connected', async () => {
      patchAndResolve({ ...baseAgent, write_enabled: true, status: 'online' });
      renderDialog(baseAgent);

      fireEvent.click(screen.getByRole('switch'));
      fireEvent.change(screen.getByLabelText('hecate.writeMode.confirmPrompt:Test Agent'), {
        target: { value: 'Test Agent' },
      });
      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      await waitFor(() => {
        expect(mockToast.success).toHaveBeenCalledWith(
          'hecate.writeMode.restartRequiredToast:Test Agent',
          { id: 'write-mode-restart-agent-1', duration: 8000 },
        );
      });
    });

    it('does not fire when turned on while the agent is disconnected', async () => {
      patchAndResolve({ ...baseAgent, write_enabled: true, status: 'offline' });
      renderDialog(baseAgent);

      fireEvent.click(screen.getByRole('switch'));
      fireEvent.change(screen.getByLabelText('hecate.writeMode.confirmPrompt:Test Agent'), {
        target: { value: 'Test Agent' },
      });
      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      await waitFor(() => expect(mockPatch).toHaveBeenCalled());
      expect(mockToast.success).not.toHaveBeenCalled();
    });

    it('does not fire when turned off', async () => {
      const enabledAgent: OrthrusAgent = { ...baseAgent, write_enabled: true };
      patchAndResolve({ ...enabledAgent, write_enabled: false, status: 'online' });
      renderDialog(enabledAgent);

      fireEvent.click(screen.getByRole('switch'));
      fireEvent.click(screen.getByRole('button', { name: 'hecate.writeMode.disableConfirm' }));

      await waitFor(() => expect(mockPatch).toHaveBeenCalled());
      expect(mockToast.success).not.toHaveBeenCalled();
    });

    it('does not fire on a no-op save (already on, saved again unchanged)', () => {
      const enabledAgent: OrthrusAgent = { ...baseAgent, write_enabled: true };
      patchAndResolve({ ...enabledAgent, write_enabled: true, status: 'online' });
      renderDialog(enabledAgent);

      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      expect(mockPatch).not.toHaveBeenCalled();
      expect(mockToast.success).not.toHaveBeenCalled();
    });
  });

  describe('reconnect notice', () => {
    it('is shown when configured write_enabled differs from the live session value', () => {
      mockProxyStatus = {
        agent_uuid: 'agent-1',
        agent_online: true,
        configured_port: 2375,
        active: true,
        active_port: 2375,
        bind_address: '0.0.0.0:2375',
        connection_string: 'tcp://charon:2375',
        configured_write_enabled: true,
        active_write_enabled: false,
        error: '',
        ...LIVE_RATE_DEFAULTS,
      };
      renderDialog({ ...baseAgent, write_enabled: true });
      expect(screen.getByText('hecate.writeMode.reconnectNotice')).toBeInTheDocument();
    });

    it('is not shown when configured and active write_enabled agree', () => {
      mockProxyStatus = {
        agent_uuid: 'agent-1',
        agent_online: true,
        configured_port: 2375,
        active: true,
        active_port: 2375,
        bind_address: '0.0.0.0:2375',
        connection_string: 'tcp://charon:2375',
        configured_write_enabled: true,
        active_write_enabled: true,
        error: '',
        ...LIVE_RATE_DEFAULTS,
      };
      renderDialog({ ...baseAgent, write_enabled: true });
      expect(screen.queryByText('hecate.writeMode.reconnectNotice')).not.toBeInTheDocument();
    });
  });

  describe('audit log link', () => {
    it('links to a pre-filtered audit-logs view for this agent', () => {
      renderDialog();
      const link = screen.getByRole('link', { name: 'hecate.writeMode.viewAuditLog' });
      expect(link).toHaveAttribute(
        'href',
        '/audit-logs?resource_uuid=agent-1&event_category=orthrus_write',
      );
    });
  });
});

describe('AgentWriteModeDialog re-seeding', () => {
  const dialog = (agent: OrthrusAgent, open: boolean) => (
    <MemoryRouter>
      <AgentWriteModeDialog agent={agent} open={open} onClose={vi.fn()} />
    </MemoryRouter>
  );
  const confirmLabel = 'hecate.writeMode.confirmPrompt:Test Agent';

  it('clears toggle state and typed confirmation when reopened', () => {
    const { rerender } = render(dialog(baseAgent, true));
    fireEvent.click(screen.getByRole('switch'));
    fireEvent.change(screen.getByLabelText(confirmLabel), { target: { value: 'Test Agent' } });

    rerender(dialog(baseAgent, false));
    rerender(dialog(baseAgent, true));
    expect(screen.getByRole('switch')).not.toBeChecked();

    fireEvent.click(screen.getByRole('switch'));
    expect(screen.getByLabelText(confirmLabel)).toHaveValue('');
  });

  it('re-seeds the toggle when agent.write_enabled changes while open', () => {
    const { rerender } = render(dialog(baseAgent, true));
    expect(screen.getByRole('switch')).not.toBeChecked();
    rerender(dialog({ ...baseAgent, write_enabled: true }, true));
    expect(screen.getByRole('switch')).toBeChecked();
  });

  it('does not re-seed while closed', () => {
    const { rerender } = render(dialog(baseAgent, false));
    rerender(dialog({ ...baseAgent, write_enabled: true }, false));
    rerender(dialog({ ...baseAgent, write_enabled: false }, true));
    expect(screen.getByRole('switch')).not.toBeChecked();
  });
});

const burstLabel = 'hecate.writeMode.rateBurstLabel';
const perMinuteLabel = 'hecate.writeMode.ratePerMinuteLabel';
const enabledAgent: OrthrusAgent = { ...baseAgent, write_enabled: true };
const liveOnlineStatus = {
  agent_uuid: 'agent-1',
  agent_online: true,
  configured_port: 2375,
  active: true,
  active_port: 2375,
  bind_address: '0.0.0.0:2375',
  connection_string: 'tcp://charon:2375',
  configured_write_enabled: true,
  active_write_enabled: true,
  error: '',
  ...LIVE_RATE_DEFAULTS,
};

/** The request body of the first PATCH, as sent. Reads raw keys so an absent key is distinguishable from undefined. */
const sentReq = (): Record<string, unknown> => {
  const call = mockPatch.mock.calls[0] as [{ req: Record<string, unknown> }, unknown];
  return call[0].req;
};

const resolvePatchWith = (updated: OrthrusAgent) => {
  mockPatch.mockImplementation(
    (_args: unknown, { onSuccess }: { onSuccess: (agent: OrthrusAgent) => void }) => {
      onSuccess(updated);
    },
  );
};

const rejectPatchWith = (err: unknown) => {
  mockPatch.mockImplementation(
    (_args: unknown, { onError }: { onError: (error: unknown) => void }) => {
      onError(err);
    },
  );
};

const axiosLike = (data: unknown): Error =>
  Object.assign(new Error('request failed'), {
    isAxiosError: true,
    response: { data, status: 400 },
  });

describe('write request limit fields', () => {
  it('are hidden while write access is off', () => {
    renderDialog();
    expect(screen.queryByLabelText(burstLabel)).not.toBeInTheDocument();
    expect(screen.queryByLabelText(perMinuteLabel)).not.toBeInTheDocument();
  });

  it('appear once write access is switched on, at the defaults for an agent with no stored limit', () => {
    renderDialog();
    fireEvent.click(screen.getByRole('switch'));
    expect(screen.getByLabelText(burstLabel)).toHaveValue(5);
    expect(screen.getByLabelText(perMinuteLabel)).toHaveValue(30);
  });

  it('seed from the agent stored values', () => {
    renderDialog({ ...enabledAgent, write_rate_burst: 20, write_rate_per_minute: 60 });
    expect(screen.getByLabelText(burstLabel)).toHaveValue(20);
    expect(screen.getByLabelText(perMinuteLabel)).toHaveValue(60);
  });

  it('seed from the normalized stored value, as the backend enforces it', () => {
    renderDialog({ ...enabledAgent, write_rate_burst: 500, write_rate_per_minute: 0 });
    expect(screen.getByLabelText(burstLabel)).toHaveValue(100);
    expect(screen.getByLabelText(perMinuteLabel)).toHaveValue(30);
  });

  it('describe each input with its range hint and the help text', () => {
    renderDialog(enabledAgent);
    const burst = screen.getByLabelText(burstLabel);
    expect(burst).toHaveAttribute('type', 'number');
    expect(burst).toHaveAttribute('aria-invalid', 'false');
    const describedBy = burst.getAttribute('aria-describedby') ?? '';
    expect(describedBy).toContain('write-rate-burst-range');
    expect(describedBy).toContain('write-rate-help');
    expect(screen.getByText('hecate.writeMode.rateHelp')).toHaveAttribute('id', 'write-rate-help');
  });

  it('Reset to defaults sets 5 and 30 in the form without saving', () => {
    renderDialog({ ...enabledAgent, write_rate_burst: 20, write_rate_per_minute: 60 });
    fireEvent.click(screen.getByRole('button', { name: 'hecate.writeMode.rateReset' }));
    expect(screen.getByLabelText(burstLabel)).toHaveValue(5);
    expect(screen.getByLabelText(perMinuteLabel)).toHaveValue(30);
    expect(mockPatch).not.toHaveBeenCalled();
  });

  it('Reset to defaults clears a previous invalid value', () => {
    renderDialog(enabledAgent);
    fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: 'hecate.writeMode.rateReset' }));
    expect(screen.getByLabelText(burstLabel)).toHaveAttribute('aria-invalid', 'false');
    expect(screen.getByRole('button', { name: 'common.save' })).toBeEnabled();
  });

  describe('validation', () => {
    const invalidCases: [string, string][] = [
      ['empty', ''],
      ['decimal', '2.5'],
      ['below the minimum', '0'],
      ['above the maximum', '101'],
      ['negative', '-3'],
    ];

    it.each(invalidCases)('shows the inline error and disables Save for %s burst', (_label, value) => {
      renderDialog(enabledAgent);
      const burst = screen.getByLabelText(burstLabel);
      fireEvent.change(burst, { target: { value } });

      expect(burst).toHaveAttribute('aria-invalid', 'true');
      expect(burst.getAttribute('aria-describedby')).toContain('write-rate-burst-error');
      expect(screen.getByText('hecate.writeMode.rateInvalid')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'common.save' })).toBeDisabled();
    });

    it.each([
      ['empty', ''],
      ['decimal', '1.5'],
      ['below the minimum', '0'],
      ['above the maximum', '121'],
    ])('shows the inline error and disables Save for %s requests per minute', (_label, value) => {
      renderDialog(enabledAgent);
      const perMinute = screen.getByLabelText(perMinuteLabel);
      fireEvent.change(perMinute, { target: { value } });

      expect(perMinute).toHaveAttribute('aria-invalid', 'true');
      expect(perMinute.getAttribute('aria-describedby')).toContain('write-rate-per-minute-error');
      expect(screen.getByText('hecate.writeMode.rateInvalid')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'common.save' })).toBeDisabled();
    });

    it('accepts the exact bounds and re-enables Save', () => {
      renderDialog(enabledAgent);
      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '100' } });
      fireEvent.change(screen.getByLabelText(perMinuteLabel), { target: { value: '1' } });
      expect(screen.getByLabelText(burstLabel)).toHaveAttribute('aria-invalid', 'false');
      expect(screen.getByLabelText(perMinuteLabel)).toHaveAttribute('aria-invalid', 'false');
      expect(screen.getByRole('button', { name: 'common.save' })).toBeEnabled();
    });

    it('does not block turning write access off while a limit field holds an invalid value', () => {
      resolvePatchWith({ ...enabledAgent, write_enabled: false, status: 'online' });
      renderDialog(enabledAgent);
      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '' } });
      fireEvent.click(screen.getByRole('switch'));

      expect(screen.getByRole('button', { name: 'hecate.writeMode.disableConfirm' })).toBeEnabled();
      fireEvent.click(screen.getByRole('button', { name: 'hecate.writeMode.disableConfirm' }));
      expect(sentReq()).toEqual({ write_enabled: false });
    });
  });

  describe('only changed fields are sent', () => {
    it('a rate-only change sends the changed limit and no write_enabled', () => {
      resolvePatchWith({ ...enabledAgent, write_rate_burst: 10, status: 'offline' });
      const onClose = vi.fn();
      renderDialog(enabledAgent, true, onClose);

      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '10' } });
      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      expect(mockPatch).toHaveBeenCalledTimes(1);
      expect(sentReq()).toEqual({ write_rate_burst: 10 });
      expect(sentReq()).not.toHaveProperty('write_enabled');
      expect(onClose).toHaveBeenCalled();
    });

    it('a toggle-only change sends write_enabled and no limit fields', () => {
      resolvePatchWith({ ...enabledAgent, write_enabled: false, status: 'offline' });
      renderDialog(enabledAgent);

      fireEvent.click(screen.getByRole('switch'));
      fireEvent.click(screen.getByRole('button', { name: 'hecate.writeMode.disableConfirm' }));

      expect(sentReq()).toEqual({ write_enabled: false });
      expect(sentReq()).not.toHaveProperty('write_rate_burst');
      expect(sentReq()).not.toHaveProperty('write_rate_per_minute');
    });

    it('turning access off sends no limit even when a limit was edited first', () => {
      resolvePatchWith({ ...enabledAgent, write_enabled: false, status: 'offline' });
      renderDialog(enabledAgent);

      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '40' } });
      fireEvent.click(screen.getByRole('switch'));
      fireEvent.click(screen.getByRole('button', { name: 'hecate.writeMode.disableConfirm' }));

      expect(sentReq()).toEqual({ write_enabled: false });
    });

    it('sends both limits when both changed', () => {
      resolvePatchWith({ ...enabledAgent, status: 'offline' });
      renderDialog(enabledAgent);

      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '10' } });
      fireEvent.change(screen.getByLabelText(perMinuteLabel), { target: { value: '60' } });
      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      expect(sentReq()).toEqual({ write_rate_burst: 10, write_rate_per_minute: 60 });
    });

    it('sends only the limit that changed when the other was left alone', () => {
      resolvePatchWith({ ...enabledAgent, status: 'offline' });
      renderDialog({ ...enabledAgent, write_rate_per_minute: 60 });

      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '7' } });
      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      expect(sentReq()).toEqual({ write_rate_burst: 7 });
    });

    it('enabling with a changed limit sends write_enabled and the limit together', () => {
      resolvePatchWith({ ...baseAgent, write_enabled: true, status: 'offline' });
      renderDialog(baseAgent);

      fireEvent.click(screen.getByRole('switch'));
      fireEvent.change(screen.getByLabelText('hecate.writeMode.confirmPrompt:Test Agent'), {
        target: { value: 'Test Agent' },
      });
      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '12' } });
      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      expect(sentReq()).toEqual({ write_enabled: true, write_rate_burst: 12 });
    });

    it('nothing changed closes the dialog without a request', () => {
      const onClose = vi.fn();
      renderDialog({ ...enabledAgent, write_rate_burst: 20 }, true, onClose);

      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      expect(mockPatch).not.toHaveBeenCalled();
      expect(onClose).toHaveBeenCalled();
    });

    it('editing a limit and setting it back sends nothing', () => {
      const onClose = vi.fn();
      renderDialog(enabledAgent, true, onClose);

      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '9' } });
      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '5' } });
      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      expect(mockPatch).not.toHaveBeenCalled();
      expect(onClose).toHaveBeenCalled();
    });

    it('a stored out-of-bounds limit that the form shows normalized is not sent back unchanged', () => {
      const onClose = vi.fn();
      renderDialog({ ...enabledAgent, write_rate_burst: 500 }, true, onClose);

      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      expect(mockPatch).not.toHaveBeenCalled();
      expect(onClose).toHaveBeenCalled();
    });
  });

  describe('restart notice and toast for a limit change', () => {
    it('fires the restart toast for a rate-only change on a connected agent', () => {
      resolvePatchWith({ ...enabledAgent, write_rate_burst: 10, status: 'online' });
      renderDialog(enabledAgent);

      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '10' } });
      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      expect(mockToast.success).toHaveBeenCalledWith('hecate.writeMode.restartRequiredToast:Test Agent', {
        id: 'write-mode-restart-agent-1',
        duration: 8000,
      });
    });

    it('does not fire the restart toast for a rate-only change on a disconnected agent', () => {
      resolvePatchWith({ ...enabledAgent, write_rate_burst: 10, status: 'offline' });
      renderDialog(enabledAgent);

      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '10' } });
      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      expect(mockPatch).toHaveBeenCalled();
      expect(mockToast.success).not.toHaveBeenCalled();
    });

    it('shows the reconnect notice when the live burst differs from the stored one', () => {
      mockProxyStatus = { ...liveOnlineStatus, active_write_rate_burst: 5 };
      renderDialog({ ...enabledAgent, write_rate_burst: 20 });
      expect(screen.getByText('hecate.writeMode.reconnectNotice')).toBeInTheDocument();
    });

    it('shows the reconnect notice when the live requests per minute differ from the stored one', () => {
      mockProxyStatus = { ...liveOnlineStatus, active_write_rate_per_minute: 30 };
      renderDialog({ ...enabledAgent, write_rate_per_minute: 90 });
      expect(screen.getByText('hecate.writeMode.reconnectNotice')).toBeInTheDocument();
    });

    it('clears once the live limits match the stored normalized value (out-of-bounds stored burst)', () => {
      // Stored 500 is enforced as 100. The raw 500 would never equal the live 100.
      mockProxyStatus = { ...liveOnlineStatus, active_write_rate_burst: 100 };
      renderDialog({ ...enabledAgent, write_rate_burst: 500 });
      expect(screen.queryByText('hecate.writeMode.reconnectNotice')).not.toBeInTheDocument();
    });

    it('clears when a stored zero is enforced as the default', () => {
      // Stored 0 is enforced as the default 5. The raw 0 would never equal the live 5.
      mockProxyStatus = { ...liveOnlineStatus, active_write_rate_burst: 5 };
      renderDialog({ ...enabledAgent, write_rate_burst: 0 });
      expect(screen.queryByText('hecate.writeMode.reconnectNotice')).not.toBeInTheDocument();
    });

    it('is not shown for limits while write access is off at both ends', () => {
      mockProxyStatus = {
        ...liveOnlineStatus,
        configured_write_enabled: false,
        active_write_enabled: false,
        active_write_rate_burst: 0,
        active_write_rate_per_minute: 0,
      };
      renderDialog({ ...baseAgent, write_rate_burst: 20 });
      expect(screen.queryByText('hecate.writeMode.reconnectNotice')).not.toBeInTheDocument();
    });
  });

  describe('failed save', () => {
    it('keeps the dialog open and shows the translated text for orthrus_write_rate_invalid', () => {
      rejectPatchWith(axiosLike({ error: 'server text', error_code: 'orthrus_write_rate_invalid' }));
      const onClose = vi.fn();
      renderDialog(enabledAgent, true, onClose);

      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '10' } });
      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      expect(onClose).not.toHaveBeenCalled();
      expect(screen.getByRole('alert')).toHaveTextContent('hecate.writeMode.rateServerInvalid');
    });

    it("shows the server's own message for any other refusal", () => {
      rejectPatchWith(axiosLike({ error: 'Agent is busy, try again' }));
      renderDialog(enabledAgent);

      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '10' } });
      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      expect(screen.getByRole('alert')).toHaveTextContent('Agent is busy, try again');
    });

    it('shows the generic save text when the failure has no message', () => {
      rejectPatchWith(new Error('network down'));
      renderDialog(enabledAgent);

      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '10' } });
      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));

      expect(screen.getByRole('alert')).toHaveTextContent('hecate.writeMode.saveError');
    });

    it('clears the error when the admin edits a limit again', () => {
      rejectPatchWith(axiosLike({ error_code: 'orthrus_write_rate_invalid' }));
      renderDialog(enabledAgent);

      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '10' } });
      fireEvent.click(screen.getByRole('button', { name: 'common.save' }));
      expect(screen.getByRole('alert')).toBeInTheDocument();

      fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '11' } });
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    });
  });
});

describe('write request limit re-seeding', () => {
  const dialog = (agent: OrthrusAgent, open: boolean) => (
    <MemoryRouter>
      <AgentWriteModeDialog agent={agent} open={open} onClose={vi.fn()} />
    </MemoryRouter>
  );

  it('shows a limit changed by someone else on the server while open', () => {
    const { rerender } = render(dialog(enabledAgent, true));
    expect(screen.getByLabelText(burstLabel)).toHaveValue(5);
    rerender(dialog({ ...enabledAgent, write_rate_burst: 20 }, true));
    expect(screen.getByLabelText(burstLabel)).toHaveValue(20);
  });

  it('keeps an in-progress edit when a refetch leaves the stored values unchanged', () => {
    const { rerender } = render(dialog(enabledAgent, true));
    fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '42' } });
    rerender(dialog({ ...enabledAgent, updated_at: '2025-06-01T00:00:00Z' }, true));
    expect(screen.getByLabelText(burstLabel)).toHaveValue(42);
  });

  it('re-seeds the limit fields on reopen', () => {
    const { rerender } = render(dialog(enabledAgent, true));
    fireEvent.change(screen.getByLabelText(burstLabel), { target: { value: '42' } });
    rerender(dialog(enabledAgent, false));
    rerender(dialog(enabledAgent, true));
    expect(screen.getByLabelText(burstLabel)).toHaveValue(5);
  });
});
