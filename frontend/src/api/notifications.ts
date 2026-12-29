import client from './client';
import { ENCRYPTION_REQUEST_TIMEOUT_MS, type ProviderEncryption } from './matrixEncryption';
import { isDedicatedProviderType, providerHasTypedSettings, providerUserEntersToken } from './notificationProviderMeta';

type PingletPriority = '' | 'silent' | 'normal' | 'urgent';
type PingletLevel = '' | 'info' | 'success' | 'warning' | 'error';

type AppriseNotifyType = '' | 'info' | 'success' | 'warning' | 'failure';
type AppriseFormat = '' | 'text' | 'markdown' | 'html';

/** Typed Apprise settings. Basic Auth credentials are not part of this object; they travel in `token`. */
export interface AppriseSettings {
  base_url: string;
  config_key: string;
  tag: string;
  notify_type: AppriseNotifyType;
  format: AppriseFormat;
}

/** Typed Pinglet settings. The API key is not part of this object; it travels in `token`. */
export interface PingletSettings {
  namespace: string;
  topic: string;
  /** Empty means the default pinglet.dev server. */
  base_url: string;
  priority: PingletPriority;
  level: PingletLevel;
}

/** The value of one setting of a generated provider type. */
export type ProviderSettingValue = string | number | boolean | string[];

/** Notification provider configuration. */
export interface NotificationProvider {
  id: string;
  name: string;
  type: string;
  /** Only dedicated types use it. Omitted for standard users; `has_url` tells them whether an address is set. */
  url?: string;
  has_url?: boolean;
  config?: string;
  service_config?: string;
  legacy_url?: string;
  template?: string;
  gotify_token?: string;
  token?: string;
  /** Request-only, update only: true removes the stored credential of an Apprise provider. Never sent with a token. */
  clear_token?: boolean;
  has_token?: boolean;
  /** Pinglet settings. Omitted for other types and for non-admin reads. */
  pinglet?: PingletSettings;
  /** Apprise settings. Omitted for other types and for non-admin reads. */
  apprise?: AppriseSettings;
  /** Settings of a generated type: the saved values that are not secret, or on save every value entered. */
  settings?: Record<string, ProviderSettingValue>;
  /** Matrix only. Omitted on save keeps the stored settings; omitted from non-admin reads. */
  encryption?: ProviderEncryption;
  /** Response-only: the keys of the settings whose value is saved but never returned. */
  stored_secrets?: string[];
  /** Request-only, update only: the keys of the saved secrets to remove. */
  clear_settings?: string[];
  enabled: boolean;
  notify_proxy_hosts: boolean;
  notify_remote_servers: boolean;
  notify_domains: boolean;
  notify_certs: boolean;
  notify_uptime: boolean;
  notify_security_waf_blocks: boolean;
  notify_security_acl_denies: boolean;
  notify_security_rate_limit_hits: boolean;
  notify_security_crowdsec_decisions: boolean;
  managed_legacy_security?: boolean;
  created_at: string;
}

/** Keeps only the fields a provider's type uses: `settings` for generated types, `url` and `token` for dedicated ones. */
const sanitizeProviderForWriteAction = (data: Partial<NotificationProvider>): Partial<NotificationProvider> => {
  const type = data.type?.toLowerCase();
  const payload: Partial<NotificationProvider> = { ...data };
  if (type !== undefined) {
    payload.type = type;
  }

  const enteredToken = payload.gotify_token?.trim() || payload.token?.trim();

  delete payload.gotify_token;
  delete payload.stored_secrets;

  // Each typed object is kept only for its own provider type.
  if (type !== 'pinglet') {
    delete payload.pinglet;
  }
  if (type !== 'apprise') {
    delete payload.apprise;
  }
  if (type !== 'matrix') {
    delete payload.encryption;
  }

  if (!isDedicatedProviderType(type)) {
    // The server refuses a request that mixes settings with the older url and token fields.
    delete payload.url;
    delete payload.token;
    delete payload.clear_token;
    return payload;
  }

  delete payload.settings;
  delete payload.clear_settings;
  // Typed-settings providers take their settings only from the typed object, and the server derives
  // their display URL.
  if (providerHasTypedSettings(type)) {
    delete payload.url;
  }
  if (providerUserEntersToken(type) && enteredToken) {
    payload.token = enteredToken;
  } else {
    delete payload.token;
  }
  return payload;
};

const sanitizeProviderForReadLikeAction = (data: Partial<NotificationProvider>): Partial<NotificationProvider> => {
  const payload = sanitizeProviderForWriteAction(data);
  delete payload.token;
  delete payload.clear_settings;
  return payload;
};

/**
 * Fetches all notification providers.
 * @returns Promise resolving to array of NotificationProvider objects
 * @throws {AxiosError} If the request fails
 */
export const getProviders = async () => {
  const response = await client.get<NotificationProvider[]>('/notifications/providers');
  return response.data;
};

/**
 * Creates a new notification provider.
 * @param data - Partial NotificationProvider configuration
 * @returns Promise resolving to the created NotificationProvider
 * @throws {AxiosError} If creation fails
 */
export const createProvider = async (data: Partial<NotificationProvider>) => {
  const response = await client.post<NotificationProvider>('/notifications/providers', sanitizeProviderForWriteAction(data));
  return response.data;
};

/**
 * Updates an existing notification provider.
 * @param id - The provider ID to update
 * @param data - Partial NotificationProvider with fields to update
 * @returns Promise resolving to the updated NotificationProvider
 * @throws {AxiosError} If update fails or provider not found
 */
export const updateProvider = async (id: string, data: Partial<NotificationProvider>) => {
  const response = await client.put<NotificationProvider>(`/notifications/providers/${id}`, sanitizeProviderForWriteAction(data));
  return response.data;
};

/**
 * Deletes a notification provider.
 * @param id - The provider ID to delete
 * @throws {AxiosError} If deletion fails or provider not found
 */
export const deleteProvider = async (id: string) => {
  await client.delete(`/notifications/providers/${id}`);
};

/**
 * Tests a notification provider by sending a test message. The server sends with the saved settings, so none
 * are included.
 * @param provider - Provider configuration to test
 * @throws {AxiosError} If test fails
 */
export const testProvider = async (provider: Partial<NotificationProvider>) => {
  const payload = sanitizeProviderForReadLikeAction(provider);
  delete payload.settings;
  // A Matrix test may have to encrypt first, which takes longer than the default timeout.
  const config = payload.type === 'matrix' ? [{ timeout: ENCRYPTION_REQUEST_TIMEOUT_MS }] : [];
  await client.post('/notifications/providers/test', payload, ...config);
};

/**
 * Fetches all available notification templates.
 * @returns Promise resolving to array of NotificationTemplate objects
 * @throws {AxiosError} If the request fails
 */
export const getTemplates = async () => {
  const response = await client.get<NotificationTemplate[]>('/notifications/templates');
  return response.data;
};

/** Notification template definition. */
export interface NotificationTemplate {
  id: string;
  name: string;
}

/**
 * Previews a notification with sample data.
 * @param provider - Provider configuration for preview. The server refuses settings that hold a credential.
 * @param data - Optional sample data for template rendering
 * @returns Promise resolving to preview result
 * @throws {AxiosError} If preview fails
 */
export const previewProvider = async (provider: Partial<NotificationProvider>, data?: Record<string, unknown>) => {
  const payload: Record<string, unknown> = sanitizeProviderForReadLikeAction(provider) as Record<string, unknown>;
  delete payload.encryption;
  if (data) payload.data = data;
  const response = await client.post('/notifications/providers/preview', payload);
  return response.data;
};

// External (saved) templates API
/** External notification template configuration. */
export interface ExternalTemplate {
  id: string;
  name: string;
  description?: string;
  config?: string;
  template?: string;
  created_at?: string;
}

/**
 * Fetches all external notification templates.
 * @returns Promise resolving to array of ExternalTemplate objects
 * @throws {AxiosError} If the request fails
 */
export const getExternalTemplates = async () => {
  const response = await client.get<ExternalTemplate[]>('/notifications/external-templates');
  return response.data;
};

/**
 * Creates a new external notification template.
 * @param data - Partial ExternalTemplate configuration
 * @returns Promise resolving to the created ExternalTemplate
 * @throws {AxiosError} If creation fails
 */
export const createExternalTemplate = async (data: Partial<ExternalTemplate>) => {
  const response = await client.post<ExternalTemplate>('/notifications/external-templates', data);
  return response.data;
};

/**
 * Updates an existing external notification template.
 * @param id - The template ID to update
 * @param data - Partial ExternalTemplate with fields to update
 * @returns Promise resolving to the updated ExternalTemplate
 * @throws {AxiosError} If update fails or template not found
 */
export const updateExternalTemplate = async (id: string, data: Partial<ExternalTemplate>) => {
  const response = await client.put<ExternalTemplate>(`/notifications/external-templates/${id}`, data);
  return response.data;
};

/**
 * Deletes an external notification template.
 * @param id - The template ID to delete
 * @throws {AxiosError} If deletion fails or template not found
 */
export const deleteExternalTemplate = async (id: string) => {
  await client.delete(`/notifications/external-templates/${id}`);
};

/**
 * Previews an external template with sample data.
 * @param templateId - Optional existing template ID to preview
 * @param template - Optional template content string
 * @param data - Optional sample data for rendering
 * @returns Promise resolving to preview result
 * @throws {AxiosError} If preview fails
 */
export const previewExternalTemplate = async (templateId?: string, template?: string, data?: Record<string, unknown>) => {
  const payload: Record<string, unknown> = {};
  if (templateId) payload.template_id = templateId;
  if (template) payload.template = template;
  if (data) payload.data = data;
  const response = await client.post('/notifications/external-templates/preview', payload);
  return response.data;
};

// Web Push provider
/** A single browser/device subscription registered for Web Push delivery. */
export interface WebPushSubscription {
  id: string;
  endpoint: string;
  user_agent?: string;
  created_at: string;
  last_seen_at: string;
}

/** Payload shape for registering a new Web Push subscription, matching the browser's `PushSubscription.toJSON()` output. */
export interface WebPushSubscriptionPayload {
  endpoint: string;
  keys: {
    p256dh: string;
    auth: string;
  };
  user_agent?: string;
}

/**
 * Provisions the (singleton) Web Push notification provider. Admin-only —
 * the backend route rejects non-admin callers with a 403.
 * @param data - Provider name and the RFC 8292 VAPID subject (a `mailto:` or `https:` URI)
 * @returns Promise resolving to the created NotificationProvider
 * @throws {AxiosError} 409 if already provisioned, 400 for an invalid vapid_subject
 */
export const provisionWebPush = async (data: { name: string; vapid_subject: string }) => {
  const response = await client.post<NotificationProvider>('/notifications/providers/webpush/provision', data);
  return response.data;
};

/**
 * Fetches the public VAPID key needed to create a browser push subscription.
 * @returns Promise resolving to the base64url-encoded VAPID public key
 * @throws {AxiosError} 404 if Web Push has not been provisioned yet
 */
export const getWebPushVapidPublicKey = async () => {
  const response = await client.get<{ vapid_public_key: string }>('/notifications/providers/webpush/vapid-public-key');
  return response.data;
};

/**
 * Registers (or idempotently re-registers) this device's push subscription.
 * @param subscription - The subscription details from `PushSubscription.toJSON()` plus the device's user agent
 * @returns Promise resolving to the subscription's id and endpoint
 * @throws {AxiosError} 404 if not provisioned, 503 if the provider is disabled, 400 for a malformed payload
 */
export const subscribeWebPush = async (subscription: WebPushSubscriptionPayload) => {
  const response = await client.post<{ id: string; endpoint: string }>('/notifications/providers/webpush/subscriptions', subscription);
  return response.data;
};

/**
 * Fetches the caller's own Web Push subscriptions.
 * @returns Promise resolving to an array of WebPushSubscription objects
 * @throws {AxiosError} If the request fails
 */
export const listWebPushSubscriptions = async () => {
  const response = await client.get<WebPushSubscription[]>('/notifications/providers/webpush/subscriptions');
  return response.data;
};

/**
 * Deletes a Web Push subscription owned by the caller.
 * @param id - The subscription ID to delete
 * @throws {AxiosError} 404 if not found or not owned by the caller
 */
export const unsubscribeWebPush = async (id: string) => {
  await client.delete(`/notifications/providers/webpush/subscriptions/${id}`);
};

/** Admin-controlled setting that lets notification servers sit on private addresses (see docs/features/notifications.md). */
export interface NotificationNetworkSettings {
  allow_private_destinations: boolean;
}

/**
 * Fetches the private-network notification setting. Readable by admins and standard users.
 * @returns Promise resolving to the stored setting
 * @throws {AxiosError} If the request fails
 */
export const getNotificationNetworkSettings = async () => {
  const response = await client.get<NotificationNetworkSettings>('/notifications/settings/network');
  return response.data;
};

/**
 * Updates the private-network notification setting. Admin only.
 * @param settings - The new setting value
 * @returns Promise resolving to the stored setting
 * @throws {AxiosError} 403 for non-admins, 400 when the value is not a boolean
 */
export const updateNotificationNetworkSettings = async (settings: NotificationNetworkSettings) => {
  const response = await client.put<NotificationNetworkSettings>('/notifications/settings/network', settings);
  return response.data;
};
