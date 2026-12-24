import { describe, it, expect } from 'vitest'

import {
  APPRISE_TEMPLATE_PRESETS,
  appriseAuthProblem,
  appriseEffectiveOrigin,
  isPlainHttpAppriseBaseUrl,
  isValidAppriseBaseUrl,
  isValidAppriseConfigKey,
  isValidAppriseTag,
  isValidApprisePassword,
  isValidAppriseUsername,
  packAppriseBasicAuth,
} from '../appriseSettings'

describe('isValidAppriseConfigKey', () => {
  it.each(['team', 'Team_1-x', 'a', 'A'.repeat(128)])('accepts %s', (key) => {
    expect(isValidAppriseConfigKey(key)).toBe(true)
  })

  it.each(['', 'A'.repeat(129), 'has space', 'dot.key', 'slash/key', 'héllo'])('refuses %j', (key) => {
    expect(isValidAppriseConfigKey(key)).toBe(false)
  })
})

describe('isValidAppriseTag', () => {
  it('accepts blank and ordinary tags, including comma and space operators', () => {
    expect(isValidAppriseTag('')).toBe(true)
    expect(isValidAppriseTag('ops,alerts urgent')).toBe(true)
    expect(isValidAppriseTag('é'.repeat(256))).toBe(true)
  })

  it('refuses more than 256 characters', () => {
    expect(isValidAppriseTag('a'.repeat(257))).toBe(false)
  })

  it.each(['tab\there', 'line\nbreak', 'nul\u0000', 'del\u007f'])('refuses control characters in %j', (tag) => {
    expect(isValidAppriseTag(tag)).toBe(false)
  })
})

describe('isValidAppriseBaseUrl', () => {
  it('accepts https always', () => {
    expect(isValidAppriseBaseUrl('https://apprise.example.com', false)).toBe(true)
    expect(isValidAppriseBaseUrl('https://apprise.example.com:8443/base', true)).toBe(true)
  })

  it('refuses http when private http is not allowed', () => {
    expect(isValidAppriseBaseUrl('http://192.168.1.20:8000', false)).toBe(false)
  })

  it('accepts http when private http is allowed', () => {
    expect(isValidAppriseBaseUrl('http://192.168.1.20:8000', true)).toBe(true)
  })

  it('refuses blank and whitespace-only values', () => {
    expect(isValidAppriseBaseUrl('', true)).toBe(false)
    expect(isValidAppriseBaseUrl('   ', true)).toBe(false)
    expect(isValidAppriseBaseUrl(undefined, false)).toBe(false)
  })

  it('refuses userinfo, query, fragment and non-http schemes', () => {
    expect(isValidAppriseBaseUrl('https://user:pass@apprise.example.com', true)).toBe(false)
    expect(isValidAppriseBaseUrl('https://apprise.example.com/?x=1', true)).toBe(false)
    expect(isValidAppriseBaseUrl('https://apprise.example.com/#frag', true)).toBe(false)
    expect(isValidAppriseBaseUrl('ftp://apprise.example.com', true)).toBe(false)
  })
})

describe('isPlainHttpAppriseBaseUrl', () => {
  it('detects plain http only', () => {
    expect(isPlainHttpAppriseBaseUrl('http://apprise:8000')).toBe(true)
    expect(isPlainHttpAppriseBaseUrl('https://apprise.example.com')).toBe(false)
    expect(isPlainHttpAppriseBaseUrl(undefined)).toBe(false)
    expect(isPlainHttpAppriseBaseUrl('not a url')).toBe(false)
  })
})

describe('isValidAppriseUsername and isValidApprisePassword', () => {
  it('accept 1 to the maximum length without control characters or outer whitespace', () => {
    expect(isValidAppriseUsername('u')).toBe(true)
    expect(isValidAppriseUsername('u'.repeat(128))).toBe(true)
    expect(isValidApprisePassword('p')).toBe(true)
    expect(isValidApprisePassword('p'.repeat(256))).toBe(true)
  })

  it('refuse blank, over-long, colon-containing (username only) and control-character values', () => {
    expect(isValidAppriseUsername('')).toBe(false)
    expect(isValidAppriseUsername('u'.repeat(129))).toBe(false)
    expect(isValidAppriseUsername('a:b')).toBe(false)
    expect(isValidAppriseUsername('a\nb')).toBe(false)
    expect(isValidApprisePassword('')).toBe(false)
    expect(isValidApprisePassword('p'.repeat(257))).toBe(false)
    expect(isValidApprisePassword('p\u0007')).toBe(false)
  })

  it('refuse leading and trailing whitespace', () => {
    expect(isValidAppriseUsername(' user')).toBe(false)
    expect(isValidAppriseUsername('user ')).toBe(false)
    expect(isValidApprisePassword(' pass')).toBe(false)
    expect(isValidApprisePassword('pass ')).toBe(false)
  })

  it('allows a colon in the password, because only the first colon separates the pair', () => {
    expect(isValidApprisePassword('p:q')).toBe(true)
  })
})

describe('appriseEffectiveOrigin', () => {
  it('drops default ports and lower-cases the host', () => {
    expect(appriseEffectiveOrigin('https://A.example.com:443/path')).toBe('https://a.example.com')
    expect(appriseEffectiveOrigin('http://apprise:80')).toBe('http://apprise')
  })

  it('keeps a non-default port and a scheme change', () => {
    expect(appriseEffectiveOrigin('https://apprise:8443')).toBe('https://apprise:8443')
    expect(appriseEffectiveOrigin('http://a')).not.toBe(appriseEffectiveOrigin('https://a'))
  })

  it('returns an empty string for blank or unparseable input', () => {
    expect(appriseEffectiveOrigin('')).toBe('')
    expect(appriseEffectiveOrigin(undefined)).toBe('')
    expect(appriseEffectiveOrigin('not a url')).toBe('')
  })
})

describe('packAppriseBasicAuth', () => {
  it('returns an empty string when both are blank', () => {
    expect(packAppriseBasicAuth('', '')).toBe('')
  })

  it('joins username and password with a colon', () => {
    expect(packAppriseBasicAuth('u', 'p')).toBe('u:p')
  })

  it('keeps any further colons in the password', () => {
    expect(packAppriseBasicAuth('u', 'p:q')).toBe('u:p:q')
  })
})

describe('appriseAuthProblem', () => {
  it('is null when both are blank and no credentials are required (no auth or keep stored)', () => {
    expect(appriseAuthProblem({ username: '', password: '' }, false)).toBeNull()
  })

  it('is required when both are blank and credentials are required', () => {
    expect(appriseAuthProblem({ username: '', password: '' }, true)).toBe('required')
  })

  it('is a pair problem when only one side is filled', () => {
    expect(appriseAuthProblem({ username: 'u', password: '' }, false)).toBe('pair')
    expect(appriseAuthProblem({ username: '', password: 'p' }, true)).toBe('pair')
  })

  it('is invalid when a filled side breaks its rule', () => {
    expect(appriseAuthProblem({ username: 'a:b', password: 'p' }, false)).toBe('invalid')
  })

  it('is null for a valid pair', () => {
    expect(appriseAuthProblem({ username: 'u', password: 'p' }, true)).toBeNull()
  })
})

describe('APPRISE_TEMPLATE_PRESETS', () => {
  it('uses toJSON for both presets and the same body', () => {
    expect(APPRISE_TEMPLATE_PRESETS.minimal).toBe('{"body": {{toJSON .Message}}, "title": {{toJSON .Title}}}')
    expect(APPRISE_TEMPLATE_PRESETS.detailed).toBe(APPRISE_TEMPLATE_PRESETS.minimal)
  })
})
