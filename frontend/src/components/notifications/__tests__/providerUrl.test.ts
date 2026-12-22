import { describe, it, expect } from 'vitest';

import originVectors from '../../../../../backend/internal/services/testdata/url_origin_vectors.json';
import { effectiveOrigin, isHttpUrl, isPlainHttpUrl } from '../providerUrl';

/** Shared with the backend `urlOrigin` test; both implementations must agree on every row. */

describe('effectiveOrigin', () => {
  it('lower-cases scheme and host and drops the default port', () => {
    expect(effectiveOrigin('HTTPS://Pinglet.Example.COM:443/path')).toBe('https://pinglet.example.com');
    expect(effectiveOrigin('http://a:80')).toBe('http://a');
  });

  it('keeps a non-default port and ignores path, query and fragment', () => {
    expect(effectiveOrigin('https://a:8443/x?y=1#z')).toBe('https://a:8443');
    expect(effectiveOrigin('http://a:443')).toBe('http://a:443');
  });

  it('returns an empty string for unparseable input and for a null origin', () => {
    expect(effectiveOrigin('not a url')).toBe('');
    expect(effectiveOrigin('')).toBe('');
    expect(effectiveOrigin('mailto:user@example.com')).toBe('');
  });

  it('agrees with every row of the shared backend origin fixture', () => {
    expect(originVectors.length).toBeGreaterThan(0);
    for (const { input, origin } of originVectors) {
      expect(effectiveOrigin(input), `input ${JSON.stringify(input)}`).toBe(origin);
    }
  });
});

describe('isPlainHttpUrl', () => {
  it('detects http with surrounding whitespace ignored', () => {
    expect(isPlainHttpUrl('  http://pinglet:8080 ')).toBe(true);
  });

  it('is false for https, unparseable and empty values', () => {
    expect(isPlainHttpUrl('https://pinglet.example.com')).toBe(false);
    expect(isPlainHttpUrl('not a url')).toBe(false);
    expect(isPlainHttpUrl('')).toBe(false);
  });
});

describe('isHttpUrl', () => {
  const noPrivate = { allowPrivateHttp: false };
  const privateHttp = { allowPrivateHttp: true };

  it('accepts https regardless of the private-http setting', () => {
    expect(isHttpUrl('https://example.com', noPrivate)).toBe(true);
    expect(isHttpUrl('https://example.com', privateHttp)).toBe(true);
  });

  it('accepts http only when private http is allowed', () => {
    expect(isHttpUrl('http://192.168.1.20:8080', noPrivate)).toBe(false);
    expect(isHttpUrl('http://192.168.1.20:8080', privateHttp)).toBe(true);
  });

  it('rejects other schemes even when private http is allowed', () => {
    expect(isHttpUrl('ftp://example.com', privateHttp)).toBe(false);
    expect(isHttpUrl('ws://example.com', privateHttp)).toBe(false);
  });

  it('requires a host', () => {
    expect(isHttpUrl('https://', privateHttp)).toBe(false);
    expect(isHttpUrl('http://', privateHttp)).toBe(false);
  });

  it('rejects userinfo, query and fragment', () => {
    expect(isHttpUrl('https://user@example.com', noPrivate)).toBe(false);
    expect(isHttpUrl('https://user:pass@example.com', noPrivate)).toBe(false);
    expect(isHttpUrl('https://example.com/?a=1', noPrivate)).toBe(false);
    expect(isHttpUrl('https://example.com/#frag', noPrivate)).toBe(false);
  });

  it('accepts a path and trailing slash', () => {
    expect(isHttpUrl('https://example.com/base/', noPrivate)).toBe(true);
  });

  it('trims surrounding whitespace and rejects unparseable input', () => {
    expect(isHttpUrl('  https://example.com  ', noPrivate)).toBe(true);
    expect(isHttpUrl('not a url', privateHttp)).toBe(false);
    expect(isHttpUrl('', privateHttp)).toBe(false);
  });
});
