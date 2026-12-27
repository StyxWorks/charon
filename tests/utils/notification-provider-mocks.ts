/**
 * Helpers for specs that stub the notification provider endpoints (GitHub #2439).
 *
 * The real server never returns a secret setting. It lists the setting's key in `stored_secrets` instead, so a
 * stub that echoed the request back would show the form something the server never sends.
 */

type ProviderBody = Record<string, unknown>;

/** Settings of the described provider types that can be read back. Every other setting is a secret. */
const READABLE_SETTINGS = new Set(['base_url', 'chat_id']);

/** Turns a create request body into the body the server answers with. */
export function asStoredProvider(payload: ProviderBody): ProviderBody {
  const { settings = {}, ...rest } = payload;
  const saved = Object.entries(settings as ProviderBody).filter(([, value]) => value !== '');
  const storedSecrets = saved.map(([key]) => key).filter((key) => !READABLE_SETTINGS.has(key));

  return {
    ...rest,
    settings: Object.fromEntries(saved.filter(([key]) => READABLE_SETTINGS.has(key))),
    stored_secrets: storedSecrets,
    has_token: storedSecrets.length > 0,
  };
}
