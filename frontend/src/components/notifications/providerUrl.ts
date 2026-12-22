/**
 * Shared URL checks for notification providers that take a user-entered server URL.
 * Mirrors the backend `normalizeProviderBaseURL` and `urlOrigin` rules; the server stays authoritative.
 */

/**
 * The canonical `scheme://host[:port]` a browser reports as `URL.origin`, lower-cased.
 * Returns "" when the input cannot be parsed or has no origin (for example a `null` origin).
 */
export const effectiveOrigin = (url: string): string => {
  try {
    const origin = new URL(url).origin.toLowerCase();
    return origin === 'null' ? '' : origin;
  } catch {
    return '';
  }
};

/** True when the (trimmed) URL parses and uses plain http://. */
export const isPlainHttpUrl = (url: string): boolean => {
  try {
    return new URL(url.trim()).protocol === 'http:';
  } catch {
    return false;
  }
};

/**
 * True when the (trimmed) URL is an https URL, or an http URL while `allowPrivateHttp` is true.
 * A host is required, and userinfo, query and fragment are refused.
 */
export const isHttpUrl = (url: string, opts: { allowPrivateHttp: boolean }): boolean => {
  try {
    const parsed = new URL(url.trim());
    const schemeAllowed = parsed.protocol === 'https:' || (opts.allowPrivateHttp && parsed.protocol === 'http:');
    const hasUserinfo = parsed.username !== '' || parsed.password !== '';
    return schemeAllowed && parsed.host !== '' && !hasUserinfo && parsed.search === '' && parsed.hash === '';
  } catch {
    return false;
  }
};
