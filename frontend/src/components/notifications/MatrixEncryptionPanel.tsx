import { useEffect, useId, useRef, useState, type FC } from 'react';
import { useTranslation } from 'react-i18next';

import { encryptionErrorCode, type EncryptionStatus } from '../../api/matrixEncryption';
import { useMatrixEncryption } from '../../hooks/useMatrixEncryption';
import { Button } from '../ui/Button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '../ui/Dialog';
import { Input } from '../ui/Input';

import type { SetupPrompt } from './matrixEncryptionSettings';

const PROMPT_KEYS: Readonly<Record<SetupPrompt, string>> = {
  enabled: 'notificationProviders.encryption.nowSetUp',
  recheck: 'notificationProviders.encryption.recheckSetUp',
};

const START_OVER_CODES = ['E2EE_DEVICE_MISMATCH', 'E2EE_STATE_UNREADABLE'];

const STATUS_KEYS: Readonly<Record<EncryptionStatus, string>> = {
  off: 'notificationProviders.encryption.statusOff',
  not_set_up: 'notificationProviders.encryption.statusNotSetUp',
  ready: 'notificationProviders.encryption.statusReady',
  needs_attention: 'notificationProviders.encryption.statusNeedsAttention',
};

/** Labels for the reasons the server passes through; any other reason reads as "could not get the key". */
const REASON_KEYS: Readonly<Record<string, string>> = {
  unverified: 'notificationProviders.encryption.reasonUnverified',
  'identity changed': 'notificationProviders.encryption.reasonIdentityChanged',
  'device key changed': 'notificationProviders.encryption.reasonDeviceKeyChanged',
  'not allowed': 'notificationProviders.encryption.reasonNotAllowed',
  'too many devices': 'notificationProviders.encryption.reasonTooManyDevices',
};

type PendingConfirmation = { action: 'startOver' } | { action: 'trust'; userId: string };

interface MatrixEncryptionPanelProps {
  providerId: string;
  /** Every action works on the saved settings, so all wait until the settings that setup uses are saved. */
  hasUnsavedChanges: boolean;
  /** Set right after a save that leaves setup unconfirmed, to ask the admin to set up now. */
  setupPrompt?: SetupPrompt;
}

/** Setup and status of a saved, encrypted Matrix provider. */
export const MatrixEncryptionPanel: FC<MatrixEncryptionPanelProps> = ({ providerId, hasUnsavedChanges, setupPrompt }) => {
  const { t } = useTranslation();
  const id = useId();
  const { view, setUp, resetUser } = useMatrixEncryption(providerId);
  // Held only here, and emptied as soon as an attempt starts.
  const [recoveryKey, setRecoveryKey] = useState('');
  const [failure, setFailure] = useState<{ message: string; code?: string } | null>(null);
  const [confirmation, setConfirmation] = useState<PendingConfirmation | null>(null);

  const promptRef = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    promptRef.current?.focus();
  }, []);

  const data = view.data;
  const skipped = data?.skipped ?? [];
  const hiddenSkipped = (data?.skipped_total ?? 0) - skipped.length;
  const busy = setUp.isPending || resetUser.isPending;
  const blocked = busy || hasUnsavedChanges;
  const unsavedHintId = hasUnsavedChanges ? `${id}-unsaved` : undefined;
  const canStartOver = [failure?.code, data?.last_error?.code, encryptionErrorCode(view.error)].some(
    (code) => code !== undefined && START_OVER_CODES.includes(code),
  );

  const toFailure = (error: unknown) => ({
    message: error instanceof Error ? error.message : String(error),
    code: encryptionErrorCode(error),
  });

  const runSetUp = async (startOver: boolean) => {
    const key = recoveryKey.trim();
    setRecoveryKey('');
    setFailure(null);
    try {
      await setUp.mutateAsync({ ...(key && { recovery_key: key }), start_over: startOver });
    } catch (error: unknown) {
      setFailure(toFailure(error));
    } finally {
      // The mutation remembers its request, and with it the key.
      setUp.reset();
    }
  };

  const trustAgain = async (userId: string) => {
    setFailure(null);
    try {
      await resetUser.mutateAsync(userId);
    } catch (error: unknown) {
      setFailure(toFailure(error));
    }
  };

  const askToStartOver = () => {
    if (!recoveryKey.trim()) {
      setFailure((previous) => ({ code: previous?.code, message: t('notificationProviders.encryption.recoveryKeyRequired') }));
      return;
    }
    setConfirmation({ action: 'startOver' });
  };

  const confirm = () => {
    if (confirmation?.action === 'startOver') void runSetUp(true);
    if (confirmation?.action === 'trust') void trustAgain(confirmation.userId);
    setConfirmation(null);
  };

  const statusText = () => {
    if (data) return t('notificationProviders.encryption.statusLine', { status: t(STATUS_KEYS[data.status]) });
    return view.isLoading ? t('common.loading') : '';
  };

  const errorText = failure?.message ?? (view.error ? view.error.message : undefined);
  const confirmLabel = confirmation?.action === 'trust'
    ? t('notificationProviders.encryption.trustAgain')
    : t('notificationProviders.encryption.startOver');

  return (
    <section aria-labelledby={`${id}-title`} className="space-y-3 rounded-md border border-gray-200 dark:border-gray-700 p-3">
      <h4 id={`${id}-title`} className="text-sm font-medium text-gray-900 dark:text-white">
        {t('notificationProviders.encryption.setupTitle')}
      </h4>
      {setupPrompt && (
        <p ref={promptRef} tabIndex={-1} className="text-sm font-medium text-blue-600 dark:text-blue-400">
          {t(PROMPT_KEYS[setupPrompt])}
        </p>
      )}
      <p role="status" className="text-sm text-gray-700 dark:text-gray-300">{statusText()}</p>
      {data?.status === 'needs_attention' && data.last_error && !errorText && (
        <p className="text-sm text-amber-600 dark:text-amber-400">{data.last_error.message}</p>
      )}

      <div>
        <Input
          id={`${id}-key`}
          label={t('notificationProviders.encryption.recoveryKey')}
          type="password"
          autoComplete="off"
          maxLength={256}
          value={recoveryKey}
          onChange={(event) => setRecoveryKey(event.target.value)}
          onKeyDown={(event) => {
            // Enter must not save the provider form around this field.
            if (event.key !== 'Enter') return;
            event.preventDefault();
            if (!blocked) void runSetUp(false);
          }}
          aria-describedby={`${id}-key-help`}
        />
        <p id={`${id}-key-help`} className="text-xs text-gray-500 mt-1">{t('notificationProviders.encryption.recoveryKeyHelp')}</p>
      </div>

      {errorText && <p role="alert" className="text-sm text-red-600">{errorText}</p>}
      {hasUnsavedChanges && (
        <p id={unsavedHintId} className="text-xs text-amber-600 dark:text-amber-400">
          {t('notificationProviders.encryption.saveFirst')}
        </p>
      )}

      <div className="flex gap-2">
        <Button
          type="button"
          size="sm"
          onClick={() => void runSetUp(false)}
          isLoading={setUp.isPending}
          disabled={blocked}
          aria-label={t('notificationProviders.encryption.setUp')}
          aria-describedby={unsavedHintId}
        >
          {t('notificationProviders.encryption.setUp')}
        </Button>
        {canStartOver && (
          <Button
            type="button"
            size="sm"
            variant="danger"
            onClick={askToStartOver}
            disabled={blocked}
            aria-describedby={unsavedHintId}
          >
            {t('notificationProviders.encryption.startOver')}
          </Button>
        )}
      </div>

      {skipped.length > 0 && (
        <div>
          <h5 id={`${id}-skipped`} className="text-sm font-medium text-gray-900 dark:text-white">
            {t('notificationProviders.encryption.skippedTitle')}
          </h5>
          <ul aria-labelledby={`${id}-skipped`} className="mt-1 space-y-1">
            {skipped.map((recipient) => {
              const rowId = `${id}-${recipient.user_id}-${recipient.device_id}`;
              return (
                <li key={rowId} className="flex items-center justify-between gap-2 text-sm text-gray-700 dark:text-gray-300">
                  <span id={rowId} className="break-all">
                    {recipient.user_id} - {t(REASON_KEYS[recipient.reason] ?? 'notificationProviders.encryption.reasonNoKey')}
                  </span>
                  {recipient.can_reset && (
                    <Button
                      type="button"
                      size="sm"
                      variant="secondary"
                      disabled={blocked}
                      aria-describedby={unsavedHintId ? `${rowId} ${unsavedHintId}` : rowId}
                      onClick={() => setConfirmation({ action: 'trust', userId: recipient.user_id })}
                    >
                      {t('notificationProviders.encryption.trustAgain')}
                    </Button>
                  )}
                </li>
              );
            })}
          </ul>
          {hiddenSkipped > 0 && (
            <p className="text-xs text-gray-500 mt-1">{t('notificationProviders.encryption.skippedMore', { number: hiddenSkipped })}</p>
          )}
        </div>
      )}

      <Dialog open={confirmation !== null} onOpenChange={(open) => !open && setConfirmation(null)}>
        <DialogContent showCloseButton={false}>
          <DialogHeader>
            <DialogTitle>{confirmLabel}</DialogTitle>
            <p className="text-sm text-content-secondary">
              {confirmation?.action === 'trust'
                ? t('notificationProviders.encryption.trustAgainMessage', { user: confirmation.userId })
                : t('notificationProviders.encryption.startOverMessage')}
            </p>
          </DialogHeader>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => setConfirmation(null)}>{t('common.cancel')}</Button>
            <Button type="button" variant="danger" onClick={confirm}>{confirmLabel}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </section>
  );
};
