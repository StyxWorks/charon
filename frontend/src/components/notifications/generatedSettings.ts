import { effectiveOrigin } from './providerUrl';

import type { NotificationProviderType, ProviderSetting } from '../../api/notificationProviderTypes';
import type { NotificationProvider, ProviderSettingValue } from '../../api/notifications';
import type { AppriseProviderFormValues } from './AppriseProviderFields';
import type { EncryptionFormValues } from './matrixEncryptionSettings';

/** Form values of the provider form. The extra keys are form-only and never sent as they are. */
export type ProviderFormValues = AppriseProviderFormValues & {
  /** The Matrix encryption fields, turned into `encryption` on save. */
  encryption_form?: EncryptionFormValues;
  /** Setting key to true when its saved value is to be removed. */
  cleared_settings?: Record<string, boolean>;
  /** Group name (see `groupName`) to the key of the setting chosen in that group of alternatives. */
  setting_groups?: Record<string, string>;
};

type SettingValues = Record<string, ProviderSettingValue>;

/** The form field name of a group of alternatives. */
export const groupName = (index: number): string => `group_${index}`;

/**
 * Translated labels for the provider types that had their own fields before forms were drawn from descriptions.
 * Every other setting shows the English label of its description.
 */
const TRANSLATED_LABEL_KEYS: Readonly<Record<string, string>> = {
  'discord.webhook_url': 'notificationProviders.urlWebhook',
  'gotify.base_url': 'notificationProviders.urlWebhook',
  'gotify.token': 'notificationProviders.gotifyToken',
  'ntfy.token': 'notificationProviders.ntfyAccessToken',
  'ntfy.url': 'notificationProviders.ntfyTopicUrl',
  'pushover.api_token': 'notificationProviders.pushoverApiToken',
  'pushover.user_key': 'notificationProviders.pushoverUserKey',
  'slack.webhook_url': 'notificationProviders.slackWebhookUrl',
  'telegram.bot_token': 'notificationProviders.telegramBotToken',
  'telegram.chat_id': 'notificationProviders.telegramChatId',
  'webhook.url': 'notificationProviders.urlWebhook',
};

export const settingLabel = (t: (key: string) => string, providerType: string, setting: ProviderSetting): string => {
  const translationKey = TRANSLATED_LABEL_KEYS[`${providerType}.${setting.key}`];
  return translationKey ? t(translationKey) : setting.label || setting.key;
};

export const isBlankSetting = (value: ProviderSettingValue | undefined): boolean =>
  value === undefined || (typeof value === 'string' && value.trim() === '') || (Array.isArray(value) && value.length === 0);

/** True when an address parses and starts with one of the schemes, by default http and https. */
export const isAddressWithScheme = (value: string, schemes: readonly string[] = ['http', 'https']): boolean => {
  try {
    const { protocol, hostname } = new URL(value.trim());
    return schemes.includes(protocol.slice(0, -1)) && hostname !== '';
  } catch {
    return false;
  }
};

/** Default ports of the schemes for which a browser reports no origin. */
const BROKER_PORTS: Readonly<Record<string, string>> = { 'mqtt:': '1883', 'mqtts:': '8883' };

/** `effectiveOrigin` that also covers the broker schemes. */
const addressOrigin = (address: string): string => {
  const origin = effectiveOrigin(address);
  if (origin !== '' || !URL.canParse(address)) return origin;
  const { protocol, hostname, port } = new URL(address);
  const defaultPort = BROKER_PORTS[protocol];
  return defaultPort ? `${protocol}//${hostname.toLowerCase()}:${port || defaultPort}` : '';
};

export const isWholeNumber = (value: string): boolean =>
  /^-?\d+$/.test(value.trim()) && Number.isSafeInteger(Number(value));

/** What a control starts with: text for every type but `bool`. A secret always starts blank. */
const initialValue = (setting: ProviderSetting, stored: ProviderSettingValue | undefined): string | boolean => {
  if (setting.type === 'bool') {
    return typeof stored === 'boolean' ? stored : setting.default === 'true';
  }
  if (setting.secret) return '';
  if (stored !== undefined) return Array.isArray(stored) ? stored.join('\n') : String(stored);
  // A required select has no "Default" option, so it starts on a real choice.
  if (setting.type === 'select' && setting.required) return setting.default || (setting.choices[0]?.value ?? '');
  return '';
};

/** Starting form values for every setting of a type, from the saved provider when there is one. */
export const initialSettingValues = (
  type: NotificationProviderType,
  provider?: Partial<NotificationProvider>,
): SettingValues =>
  Object.fromEntries(type.settings.map((setting) => [setting.key, initialValue(setting, provider?.settings?.[setting.key])]));

/** For each group of alternatives, the setting that has a saved value, or the first one. */
export const initialGroupChoices = (
  type: NotificationProviderType,
  provider?: Partial<NotificationProvider>,
): Record<string, string> =>
  Object.fromEntries(
    type.exactly_one.map((group, index) => {
      const saved = group.find(
        (key) => provider?.stored_secrets?.includes(key) || !isBlankSetting(provider?.settings?.[key]),
      );
      return [groupName(index), saved ?? group[0]];
    }),
  );

/** The keys of the alternatives that are not chosen. They are neither shown nor sent. */
export const unchosenKeys = (type: NotificationProviderType, choices: Record<string, string> | undefined): Set<string> =>
  new Set(type.exactly_one.flatMap((group, index) => group.filter((key) => key !== (choices?.[groupName(index)] ?? group[0]))));

/** Converts what the control holds to the value the server expects, or undefined when it is blank. */
const requestValue = (setting: ProviderSetting, value: ProviderSettingValue | undefined): ProviderSettingValue | undefined => {
  if (setting.type === 'bool') return value === true;
  const text = typeof value === 'string' ? value : '';
  if (text.trim() === '') return undefined;
  switch (setting.type) {
    case 'multiline':
      return text;
    case 'list':
      return text.split('\n').map((line) => line.trim()).filter((line) => line !== '');
    case 'number':
      return Number(text);
    default:
      return text.trim();
  }
};

/**
 * Builds `settings` and `clear_settings` from the form. A blank field is left out: the server then unsets a plain
 * setting and keeps a saved secret.
 */
export const buildSettingsRequest = (
  type: NotificationProviderType,
  form: ProviderFormValues,
  storedSecrets: readonly string[],
): { settings: SettingValues; clear_settings: string[] } => {
  const hidden = unchosenKeys(type, form.setting_groups);
  const settings: SettingValues = {};
  const clearSettings: string[] = [];

  for (const setting of type.settings) {
    const { key } = setting;
    const removed = hidden.has(key) || form.cleared_settings?.[key] === true;
    if (removed) {
      if (storedSecrets.includes(key)) clearSettings.push(key);
      continue;
    }
    const value = requestValue(setting, form.settings?.[key]);
    if (value !== undefined) settings[key] = value;
  }
  return { settings, clear_settings: clearSettings };
};

/** True for a setting that holds the web address of a server. */
const isAddressSetting = (setting: ProviderSetting): boolean => setting.type === 'url' && setting.destination;

/**
 * Drops the credentials from settings meant for a preview, which refuses them. A secret address may stay, because
 * a preview shows what depends on it (an ntfy topic) and never connects to it.
 */
export const previewSettings = (type: NotificationProviderType, settings: SettingValues): SettingValues =>
  Object.fromEntries(
    type.settings
      .filter((setting) => setting.key in settings && (!setting.secret || isAddressSetting(setting)))
      .map((setting) => [setting.key, settings[setting.key]]),
  );

/**
 * True when an address points to another server than the saved one, so the server will want the saved secrets
 * again. A secret address is not compared, because its saved value is unknown here; the server decides for it.
 */
export const serverChanged = (
  type: NotificationProviderType,
  provider: Partial<NotificationProvider> | undefined,
  values: SettingValues | undefined,
): boolean =>
  type.settings.some((setting) => {
    if (!isAddressSetting(setting) || setting.secret) return false;
    const originOf = (value: ProviderSettingValue | undefined) =>
      addressOrigin(isBlankSetting(value) ? setting.default : String(value).trim());
    const before = originOf(provider?.settings?.[setting.key]);
    const after = originOf(values?.[setting.key]);
    return before !== '' && after !== '' && before !== after;
  });
