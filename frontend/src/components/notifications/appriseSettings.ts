import { effectiveOrigin, isHttpUrl, isPlainHttpUrl } from './providerUrl';

import type { AppriseSettings } from '../../api/notifications';

/**
 * Client-side mirror of the Apprise rules enforced by the backend (`notify_apprise.go`). The server
 * stays authoritative; these checks give inline errors before a save.
 */

const CONFIG_KEY_PATTERN = /^[A-Za-z0-9_-]{1,128}$/;
const CONFIG_KEY_MAX_LENGTH = 128;
const TAG_MAX_LENGTH = 256;
const USERNAME_MAX_LENGTH = 128;
const PASSWORD_MAX_LENGTH = 256;
const CONTROL_CHARACTER = /\p{Cc}/u;

/** Blank form state for a new Apprise provider. */
export const EMPTY_APPRISE_SETTINGS: AppriseSettings = {
  base_url: '',
  config_key: '',
  tag: '',
  notify_type: '',
  format: '',
};

/**
 * Basic Auth values as typed in the form. They are form-only: `ProviderForm` packs them into the
 * `token` field on submit (see `packAppriseBasicAuth`) and never sends them as their own keys.
 */
export interface AppriseAuthFormValues {
  username: string;
  password: string;
}

/** Blank Basic Auth form state. */
export const BLANK_APPRISE_AUTH: AppriseAuthFormValues = { username: '', password: '' };

/** Length in Unicode code points, matching the backend's `utf8.RuneCountInString`. */
const codePointLength = (value: string): number => [...value].length;

/** True when a trimmed config key is 1 to 128 letters, digits, `-` or `_`. */
export const isValidAppriseConfigKey = (value: string): boolean =>
  codePointLength(value) <= CONFIG_KEY_MAX_LENGTH && CONFIG_KEY_PATTERN.test(value);

/** True when a tag is at most 256 characters and has no control characters. Blank is allowed. */
export const isValidAppriseTag = (value: string): boolean =>
  codePointLength(value) <= TAG_MAX_LENGTH && !CONTROL_CHARACTER.test(value);

/**
 * True when the server URL is required and is an https URL, or an http URL while `allowPrivateHttp`
 * is true. A host is required, and userinfo, query and fragment are refused. The server decides
 * whether an http host is actually private, so this check is best-effort.
 */
export const isValidAppriseBaseUrl = (value: string | undefined, allowPrivateHttp = false): boolean => {
  const trimmed = value?.trim() ?? '';
  return trimmed !== '' && isHttpUrl(trimmed, { allowPrivateHttp });
};

/** True when a server URL parses and uses plain http://. */
export const isPlainHttpAppriseBaseUrl = (value: string | undefined): boolean => isPlainHttpUrl(value ?? '');

/** True when a Basic Auth username is 1 to 128 characters, has no colon, no control characters and no outer whitespace. */
export const isValidAppriseUsername = (value: string): boolean =>
  codePointLength(value) >= 1 &&
  codePointLength(value) <= USERNAME_MAX_LENGTH &&
  !value.includes(':') &&
  !CONTROL_CHARACTER.test(value) &&
  value === value.trim();

/** True when a Basic Auth password is 1 to 256 characters, has no control characters and no outer whitespace. */
export const isValidApprisePassword = (value: string): boolean =>
  codePointLength(value) >= 1 &&
  codePointLength(value) <= PASSWORD_MAX_LENGTH &&
  !CONTROL_CHARACTER.test(value) &&
  value === value.trim();

/**
 * The canonical origin the server compares when it decides whether stored credentials may be reused.
 * Default ports drop out (`https://a:443` is `https://a`); a scheme change does not.
 */
export const appriseEffectiveOrigin = (url: string | undefined): string => effectiveOrigin(url?.trim() ?? '');

/** "" when both are blank (no auth or keep stored); otherwise "username:password". */
export const packAppriseBasicAuth = (username: string, password: string): string =>
  username === '' && password === '' ? '' : `${username}:${password}`;

/** Why the Basic Auth pair cannot be saved as entered. Null when it can. */
export type AppriseAuthProblem = 'required' | 'pair' | 'invalid';

/**
 * Checks the Basic Auth pair. Both blank is fine (no auth, or keep the stored credentials) unless
 * `credentialsRequired` is set, which happens when the server origin changed while credentials are
 * stored. One filled and the other blank is always a pair problem.
 */
export const appriseAuthProblem = (
  { username, password }: AppriseAuthFormValues,
  credentialsRequired: boolean,
): AppriseAuthProblem | null => {
  if (username === '' && password === '') return credentialsRequired ? 'required' : null;
  if (username === '' || password === '') return 'pair';
  return isValidAppriseUsername(username) && isValidApprisePassword(password) ? null : 'invalid';
};

/**
 * Template presets for Apprise. They are a starting point for a custom template the admin edits in
 * the form. They are not a copy of Hermes's built-in template: the built-in adds `title` only when it
 * is non-empty, while these always emit it, which is allowed. Both use `toJSON` so values are escaped.
 */
export const APPRISE_TEMPLATE_PRESETS = {
  minimal: '{"body": {{toJSON .Message}}, "title": {{toJSON .Title}}}',
  detailed: '{"body": {{toJSON .Message}}, "title": {{toJSON .Title}}}',
} as const;
