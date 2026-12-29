import { isBlankSetting, type ProviderFormValues } from './generatedSettings';

import type { EncryptionFailureMode, ProviderEncryption } from '../../api/matrixEncryption';
import type { NotificationProvider, ProviderSettingValue } from '../../api/notifications';

export const MAX_ALLOWED_USERS = 100;
const MAX_USER_ID_BYTES = 255;
const USER_ID_PATTERN = /^@[^:\s]+:\S+$/;
const FAILURE_MODES: readonly EncryptionFailureMode[] = ['skip', 'notice', 'plain'];

/** Form values of the encryption fields of a Matrix provider. */
export interface EncryptionFormValues {
  enabled: boolean;
  /** One Matrix user ID per line. */
  allowed_users: string;
  on_failure: EncryptionFailureMode;
  /** The "I understand" box of the unencrypted failure choice. */
  acknowledged: boolean;
}

export const initialEncryptionValues = (stored?: ProviderEncryption): EncryptionFormValues => {
  // The server reads a missing or unknown stored value as "skip".
  const onFailure: EncryptionFailureMode = stored
    ? FAILURE_MODES.find((mode) => mode === stored.on_failure) ?? 'skip'
    : 'notice';
  return {
    enabled: stored?.enabled ?? false,
    allowed_users: stored?.allowed_users?.join('\n') ?? '',
    on_failure: onFailure,
    acknowledged: false,
  };
};

export const parseAllowedUsers = (text: string): string[] => [
  ...new Set(text.split('\n').map((line) => line.trim()).filter(Boolean)),
];

export const isMatrixUserId = (value: string): boolean =>
  USER_ID_PATTERN.test(value) && new TextEncoder().encode(value).length <= MAX_USER_ID_BYTES;

/** True when saving the plain failure choice needs the "I understand" confirmation. */
export const needsPlaintextAcknowledgement = (values: EncryptionFormValues, stored?: ProviderEncryption): boolean =>
  values.enabled && values.on_failure === 'plain' && !(stored?.enabled && stored.on_failure === 'plain');

/** The `encryption` object to send, or undefined to leave the stored settings alone. */
export const buildEncryptionRequest = (
  values: EncryptionFormValues,
  stored?: ProviderEncryption,
): ProviderEncryption | undefined => {
  if (!values.enabled) return stored?.enabled ? { enabled: false } : undefined;
  return {
    enabled: true,
    allowed_users: parseAllowedUsers(values.allowed_users),
    on_failure: values.on_failure,
    ...(needsPlaintextAcknowledgement(values, stored) && values.acknowledged && { acknowledge_plaintext: true }),
  };
};

export const hasUnsavedEncryptionChanges = (values: EncryptionFormValues, stored?: ProviderEncryption): boolean => {
  const saved = initialEncryptionValues(stored);
  return (
    values.enabled !== saved.enabled ||
    values.on_failure !== saved.on_failure ||
    parseAllowedUsers(values.allowed_users).join('\n') !== parseAllowedUsers(saved.allowed_users).join('\n')
  );
};

/** A text setting as a save stores it: only the spaces around it are dropped. */
const storedText = (value: ProviderSettingValue | undefined): string => String(value ?? '').trim();

/**
 * True while a setting that setup uses differs from the saved one. Setup runs on the saved settings, so it would
 * silently ignore what was typed.
 */
export const hasUnsavedSetupChanges = (
  form: Pick<ProviderFormValues, 'settings' | 'cleared_settings' | 'encryption_form'>,
  provider: Partial<NotificationProvider>,
): boolean =>
  // A saved token is never returned, so any typed one is new.
  !isBlankSetting(form.settings?.access_token) ||
  form.cleared_settings?.access_token === true ||
  storedText(form.settings?.base_url) !== storedText(provider.settings?.base_url) ||
  (form.encryption_form !== undefined && hasUnsavedEncryptionChanges(form.encryption_form, provider.encryption));

/** Why the admin is asked to set up after a save: encryption was turned on, or an earlier setup no longer counts. */
export type SetupPrompt = 'enabled' | 'recheck';

/**
 * The prompt for a save that leaves setup unconfirmed, or null. The server clears the confirmation when encryption
 * is turned on, and when the access token or homeserver of an encrypted provider changes.
 */
export const setupPromptAfterSave = (
  request: Partial<NotificationProvider>,
  previous?: NotificationProvider,
): SetupPrompt | null => {
  if (!request.encryption?.enabled) return null;
  if (!previous?.encryption?.enabled) return 'enabled';
  // A saved token is never returned, so it is only sent when the admin typed one.
  const changed = Boolean(request.settings?.access_token) || request.settings?.base_url !== previous.settings?.base_url;
  return changed ? 'recheck' : null;
};
