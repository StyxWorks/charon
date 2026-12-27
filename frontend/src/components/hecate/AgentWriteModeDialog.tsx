import { AlertTriangle } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'react-hot-toast';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';

import { writeAccessErrorMessage } from '../../api/errorBody';
import { type OrthrusAgent, type PatchAgentRequest, WRITE_RATE_LIMITS } from '../../api/orthrus';
import { useAgentProxyStatus, usePatchAgent } from '../../hooks/useOrthrus';
import { Button } from '../ui/Button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '../ui/Dialog';
import { Input } from '../ui/Input';
import { Switch } from '../ui/Switch';
import { AgentWriteRateFields } from './AgentWriteRateFields';
import { normalizeWriteRate, parseWriteRateInput } from './writeRateLimit';

interface AgentWriteModeDialogProps {
  agent: OrthrusAgent;
  open: boolean;
  onClose: () => void;
}

/**
 * Write-mode dialog is intentionally separate from AgentExternalProxyDialog
 * rather than a section bolted onto it — the port dialog governs a
 * transport-layer setting (is there a TCP port bound at all), this dialog
 * governs a permissions-escalation setting (what that tunnel is allowed to
 * do). Keeping them as two components with minimal, independent local state
 * is more testable than one component tracking two loosely-related
 * "configured vs. active" pairs.
 *
 * Write mode grants full, unrestricted Docker Engine API access once
 * enabled — there is no per-endpoint or per-field allowlist. This is a
 * deliberate operator-consent trust model: the typed-name confirmation step
 * below exists specifically to make that unambiguous before the toggle can
 * be turned on.
 *
 * The write request limit (burst and per-minute) is shown only while write
 * access is on. Save sends only the fields that changed, so an unchanged
 * toggle never writes a false audit entry.
 */
export function AgentWriteModeDialog({ agent, open, onClose }: AgentWriteModeDialogProps) {
  const { t } = useTranslation();
  const { mutate: patch, isPending } = usePatchAgent();

  const isOnline = agent.status === 'online';

  const { data: proxyStatus } = useAgentProxyStatus(agent.uuid, open && isOnline);

  // Compared and seeded against the effective values the backend enforces, so an out-of-bounds stored value
  // (R7) shows and compares as the number actually in use.
  const storedBurst = normalizeWriteRate(agent.write_rate_burst, WRITE_RATE_LIMITS.burst);
  const storedPerMinute = normalizeWriteRate(agent.write_rate_per_minute, WRITE_RATE_LIMITS.perMinute);

  const [desiredEnabled, setDesiredEnabled] = useState(agent.write_enabled);
  const [confirmText, setConfirmText] = useState('');
  const [burstText, setBurstText] = useState(String(storedBurst));
  const [perMinuteText, setPerMinuteText] = useState(String(storedPerMinute));
  const [saveError, setSaveError] = useState<string | null>(null);

  // Re-seed on open or when a stored value changes (adjust-during-render, no effect). A refetch that
  // leaves the stored values unchanged does not touch an edit in progress.
  const [seededFor, setSeededFor] = useState({
    open,
    writeEnabled: agent.write_enabled,
    burst: storedBurst,
    perMinute: storedPerMinute,
  });
  if (
    seededFor.open !== open ||
    seededFor.writeEnabled !== agent.write_enabled ||
    seededFor.burst !== storedBurst ||
    seededFor.perMinute !== storedPerMinute
  ) {
    setSeededFor({ open, writeEnabled: agent.write_enabled, burst: storedBurst, perMinute: storedPerMinute });
    if (open) {
      setDesiredEnabled(agent.write_enabled);
      setConfirmText('');
      setBurstText(String(storedBurst));
      setPerMinuteText(String(storedPerMinute));
      setSaveError(null);
    }
  }

  // Only turning the toggle ON (from an off starting point) requires the
  // typed-name confirmation gate — disabling is strictly safety-increasing
  // and needs no extra friction. This is why the check compares against
  // agent.write_enabled (the value the dialog opened with), not merely
  // "is desiredEnabled true": flipping on then back off within the same
  // dialog session must not require typing anything either.
  const requiresConfirmation = desiredEnabled && !agent.write_enabled;
  const confirmMatches = confirmText.trim() === agent.name;

  // The limit fields exist only while write access is on. When it is off they are neither validated
  // nor sent, so a stale invalid value cannot block turning access off.
  const burstValue = parseWriteRateInput(burstText, WRITE_RATE_LIMITS.burst);
  const perMinuteValue = parseWriteRateInput(perMinuteText, WRITE_RATE_LIMITS.perMinute);
  const rateValid = burstValue !== null && perMinuteValue !== null;
  const changedBurst =
    desiredEnabled && burstValue !== null && burstValue !== storedBurst ? burstValue : undefined;
  const changedPerMinute =
    desiredEnabled && perMinuteValue !== null && perMinuteValue !== storedPerMinute
      ? perMinuteValue
      : undefined;
  const rateChanged = changedBurst !== undefined || changedPerMinute !== undefined;

  const canSave = (!requiresConfirmation || confirmMatches) && (!desiredEnabled || rateValid);

  const handleReset = () => {
    setBurstText(String(WRITE_RATE_LIMITS.burst.default));
    setPerMinuteText(String(WRITE_RATE_LIMITS.perMinute.default));
    setSaveError(null);
  };

  const handleSave = () => {
    if (!canSave) return;

    // Send only what changed. An unchanged toggle is not sent, so a rate-only save does not create a
    // false orthrus_write_enabled / orthrus_write_disabled audit entry.
    const req: PatchAgentRequest = {};
    if (desiredEnabled !== agent.write_enabled) req.write_enabled = desiredEnabled;
    if (changedBurst !== undefined) req.write_rate_burst = changedBurst;
    if (changedPerMinute !== undefined) req.write_rate_per_minute = changedPerMinute;

    if (Object.keys(req).length === 0) {
      onClose();
      return;
    }

    // A change to write access or to the limit only takes effect on the agent's next reconnect.
    const needsRestart = requiresConfirmation || rateChanged;
    patch(
      { uuid: agent.uuid, req },
      {
        onSuccess: (updatedAgent) => {
          if (needsRestart && updatedAgent.status === 'online') {
            toast.success(
              t('hecate.writeMode.restartRequiredToast', { name: agent.name }),
              { id: `write-mode-restart-${agent.uuid}`, duration: 8000 },
            );
          }
          onClose();
        },
        onError: (saveErr) => {
          setSaveError(writeAccessErrorMessage(saveErr, t));
        },
      },
    );
  };

  // Active values are 0 while the agent is offline or read-only, so the limits are compared only when
  // write access is on at both ends. The live limit must match the normalized stored value.
  const liveRatesDiffer =
    proxyStatus !== undefined &&
    agent.write_enabled &&
    proxyStatus.active_write_enabled &&
    (proxyStatus.active_write_rate_burst !== storedBurst ||
      proxyStatus.active_write_rate_per_minute !== storedPerMinute);
  const configuredDiffersFromActive =
    proxyStatus !== undefined &&
    (proxyStatus.active_write_enabled !== agent.write_enabled || liveRatesDiffer);

  const auditLogHref = `/audit-logs?resource_uuid=${encodeURIComponent(agent.uuid)}&event_category=orthrus_write`;

  return (
    <Dialog open={open} onOpenChange={(isOpen) => !isOpen && onClose()}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t('hecate.writeMode.title', { name: agent.name })}</DialogTitle>
          <DialogDescription>{t('hecate.writeMode.description')}</DialogDescription>
        </DialogHeader>

        <div className="space-y-5 py-2">
          {/* Toggle */}
          <div className="flex items-center justify-between">
            <span id="write-mode-toggle-label" className="text-sm font-medium text-content-primary">
              {t('hecate.writeMode.toggleLabel')}
            </span>
            <Switch
              role="switch"
              aria-labelledby="write-mode-toggle-label"
              checked={desiredEnabled}
              onCheckedChange={(checked) => {
                setDesiredEnabled(checked);
                if (!checked) setConfirmText('');
                setSaveError(null);
              }}
              disabled={isPending}
            />
          </div>

          {/* Typed-name confirmation — only shown when enabling from off */}
          {requiresConfirmation && (
            <div className="space-y-1.5">
              <label
                htmlFor="write-mode-confirm"
                className="block text-sm font-medium text-content-primary"
              >
                {t('hecate.writeMode.confirmPrompt', { name: agent.name })}
              </label>
              <Input
                id="write-mode-confirm"
                type="text"
                value={confirmText}
                onChange={(e) => setConfirmText(e.target.value)}
                placeholder={t('hecate.writeMode.confirmPlaceholder')}
                disabled={isPending}
                aria-describedby="write-mode-confirm-hint"
              />
              <p id="write-mode-confirm-hint" className="text-xs text-content-muted">
                {t('hecate.writeMode.confirmHint')}
              </p>
            </div>
          )}

          {/* Write request limit — only while write access is on */}
          {desiredEnabled && (
            <AgentWriteRateFields
              burstText={burstText}
              perMinuteText={perMinuteText}
              onBurstChange={(text) => {
                setBurstText(text);
                setSaveError(null);
              }}
              onPerMinuteChange={(text) => {
                setPerMinuteText(text);
                setSaveError(null);
              }}
              onReset={handleReset}
              disabled={isPending}
            />
          )}

          {/* Security warning — distinct from AgentExternalProxyDialog's
              network-exposure warning: different DOM node, different copy,
              describes a permissions escalation rather than a network
              reachability change. Copy states this is full, unrestricted
              Docker API access (no fixed operation list) — see
              hecate.writeMode.securityWarning in translation.json. */}
          <div
            role="note"
            className="flex gap-2 rounded-lg border border-warning/30 bg-warning/10 p-3"
          >
            <AlertTriangle className="h-4 w-4 shrink-0 text-warning mt-0.5" aria-hidden="true" />
            <p className="text-xs text-content-secondary">{t('hecate.writeMode.securityWarning')}</p>
          </div>

          {configuredDiffersFromActive && (
            <p className="text-xs text-content-secondary italic">
              {t('hecate.writeMode.reconnectNotice')}
            </p>
          )}

          {saveError && (
            <p role="alert" className="text-xs text-destructive">
              {saveError}
            </p>
          )}

          <Link
            to={auditLogHref}
            className="text-xs text-brand-500 hover:underline inline-block"
          >
            {t('hecate.writeMode.viewAuditLog')}
          </Link>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={isPending}>
            {t('common.cancel')}
          </Button>
          <Button onClick={handleSave} disabled={isPending || !canSave}>
            {desiredEnabled ? t('common.save') : t('hecate.writeMode.disableConfirm')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
