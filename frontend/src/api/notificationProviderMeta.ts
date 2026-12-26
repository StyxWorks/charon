/**
 * Metadata for the notification provider types that have their own form fields. Every other type is drawn from
 * the description the server returns (see `notificationProviderTypes.ts`).
 *
 * Lives outside `api/notifications.ts` so UI components can import the helpers
 * without pulling in the HTTP client, and so page tests that mock the API module
 * still get the real metadata.
 */

/** The admin screen on which provider types are switched on and off. */
export const PROVIDER_TYPES_PATH = '/settings/notifications/provider-types';

interface DedicatedTypeMeta {
  /** The form shows a credential field. False for webpush, whose key is server-generated. */
  userEntersToken: boolean;
  /** i18n key for the credential label. */
  tokenLabelKey?: string;
  /** i18n key for the credential placeholder. */
  tokenPlaceholderKey?: string;
  /** Example text for the URL input, for the type that uses it. */
  urlPlaceholder?: string;
  /** Settings travel in a typed object of their own, and the server derives the display URL. */
  typedSettings?: boolean;
  /** The server accepts clear_token to remove a stored credential for this type. */
  removableToken?: boolean;
}

export const DEDICATED_PROVIDER_META = {
  email: {
    userEntersToken: false,
    urlPlaceholder: 'user@example.com, admin@example.com',
  },
  pinglet: {
    userEntersToken: true,
    tokenLabelKey: 'notificationProviders.pingletApiKey',
    tokenPlaceholderKey: 'notificationProviders.pingletApiKeyPlaceholder',
    typedSettings: true,
  },
  apprise: {
    userEntersToken: true,
    // Basic Auth is entered as username and password in AppriseProviderFields and packed into the token.
    typedSettings: true,
    removableToken: true,
  },
  webpush: {
    userEntersToken: false,
  },
} as const satisfies Record<string, DedicatedTypeMeta>;

export type DedicatedProviderType = keyof typeof DEDICATED_PROVIDER_META;

/** Metadata for a dedicated type, matched case-insensitively. Undefined for every other type. */
const metaFor = (type: string | undefined): DedicatedTypeMeta | undefined => {
  const normalized = type?.toLowerCase() ?? '';
  return Object.hasOwn(DEDICATED_PROVIDER_META, normalized)
    ? DEDICATED_PROVIDER_META[normalized as DedicatedProviderType]
    : undefined;
};

/** True for a type with its own form fields and request shape. */
export const isDedicatedProviderType = (type: string | undefined): boolean => metaFor(type) !== undefined;

/** True when the user enters a credential that travels in `token`. */
export const providerUserEntersToken = (type: string | undefined): boolean =>
  metaFor(type)?.userEntersToken ?? false;

/** True when the type sends a typed settings object instead of a URL. */
export const providerHasTypedSettings = (type: string | undefined): boolean =>
  metaFor(type)?.typedSettings ?? false;

/** True when a stored credential can be removed with clear_token for this type. */
export const providerCanRemoveToken = (type: string | undefined): boolean =>
  metaFor(type)?.removableToken ?? false;

/** i18n key for the credential label. Empty for a type without one. */
export const providerTokenLabelKey = (type: string | undefined): string => metaFor(type)?.tokenLabelKey ?? '';

/** i18n key for the credential placeholder. Empty for a type without one. */
export const providerTokenPlaceholderKey = (type: string | undefined): string =>
  metaFor(type)?.tokenPlaceholderKey ?? '';

/** Example text for the URL input. Empty for a type without one. */
export const providerUrlPlaceholder = (type: string | undefined): string => metaFor(type)?.urlPlaceholder ?? '';
