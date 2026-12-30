import client from './client';

/** How a setting is entered. The server offers no other type. */
type ProviderSettingType = 'string' | 'url' | 'multiline' | 'select' | 'list' | 'number' | 'bool';

/** One value of a `select` setting. */
interface ProviderSettingChoice {
  value: string;
  label: string;
}

/** Describes one setting of a provider type. It never holds a saved value. */
export interface ProviderSetting {
  key: string;
  label: string;
  type: ProviderSettingType;
  required: boolean;
  /** Write-only: a saved value is never returned, only its key in `stored_secrets`. */
  secret: boolean;
  /** Decides which server or recipient gets the message. */
  destination: boolean;
  advanced: boolean;
  help: string;
  example: string;
  /** The value used when the setting is unset, as text. */
  default: string;
  choices: ProviderSettingChoice[];
  /** The URL schemes an address takes. Absent when they are http and https. */
  schemes?: string[];
}

/** A provider type Charon can offer, with what the client needs to list it and draw its form. */
export interface NotificationProviderType {
  type: string;
  display_name: string;
  categories: string[];
  /** `generated` forms are drawn from `settings`; `dedicated` types have their own fields. */
  form: 'generated' | 'dedicated';
  enabled: boolean;
  saved_count: number;
  self_hosted: boolean;
  supports_templates: boolean;
  /** The type accepts Charon's flat Minimal and Detailed payloads as a custom template. */
  legacy_detailed: boolean;
  /** Empty for dedicated types. */
  settings: ProviderSetting[];
  /** Groups of setting keys of which exactly one must be filled in. */
  exactly_one: string[][];
}

/**
 * Fetches every provider type Charon can offer, sorted by display name.
 * @returns Promise resolving to the provider types, switched-off ones included
 * @throws {AxiosError} If the request fails
 */
export const getProviderTypes = async (): Promise<NotificationProviderType[]> => {
  const response = await client.get<{ types: NotificationProviderType[] }>('/notifications/provider-types');
  return response.data.types;
};

/** What the server confirms after a provider type is switched on or off. */
export interface ProviderTypeSwitch {
  type: string;
  enabled: boolean;
}

/**
 * Switches a provider type on or off (admin only). Saved providers of a switched-off type are kept but do not send.
 * @returns Promise resolving to the type and its new state
 * @throws {AxiosError} If the type is unknown or the request fails
 */
export const setProviderTypeEnabled = async (type: string, enabled: boolean): Promise<ProviderTypeSwitch> => {
  const response = await client.put<ProviderTypeSwitch>(
    `/notifications/provider-types/${encodeURIComponent(type)}`,
    { enabled },
  );
  return response.data;
};
