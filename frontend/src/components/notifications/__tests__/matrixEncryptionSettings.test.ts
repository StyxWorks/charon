import { describe, expect, it } from 'vitest'

import { providerTypesFixture } from '../../../test-utils/notificationProviderTypes'
import { initialSettingValues, type ProviderFormValues } from '../generatedSettings'
import {
  buildEncryptionRequest,
  hasUnsavedEncryptionChanges,
  hasUnsavedSetupChanges,
  initialEncryptionValues,
  isMatrixUserId,
  needsPlaintextAcknowledgement,
  parseAllowedUsers,
} from '../matrixEncryptionSettings'

import type { NotificationProviderType } from '../../../api/notificationProviderTypes'

const stored = { enabled: true, allowed_users: ['@a:x.org'], on_failure: 'plain' as const }

describe('matrix encryption settings', () => {
  it('starts off with the short notice for a provider without stored settings', () => {
    expect(initialEncryptionValues()).toEqual({ enabled: false, allowed_users: '', on_failure: 'notice', acknowledged: false })
  })

  it('reads a missing stored failure choice as "skip", like the server', () => {
    expect(initialEncryptionValues({ enabled: true }).on_failure).toBe('skip')
  })

  it('reads one user per line, without blanks or repeats', () => {
    expect(parseAllowedUsers(' @a:x.org \n\n@b:x.org\n@a:x.org')).toEqual(['@a:x.org', '@b:x.org'])
  })

  it('accepts only @name:server IDs of at most 255 bytes', () => {
    expect(isMatrixUserId('@a:x.org:8448')).toBe(true)
    expect(isMatrixUserId('alice')).toBe(false)
    expect(isMatrixUserId('@a b:x.org')).toBe(false)
    expect(isMatrixUserId(`@${'é'.repeat(130)}:x.org`)).toBe(false)
  })

  it('omits the object for a provider that never had encryption', () => {
    expect(buildEncryptionRequest(initialEncryptionValues())).toBeUndefined()
  })

  it('sends enabled: false only to turn off stored encryption', () => {
    const off = { ...initialEncryptionValues(stored), enabled: false }
    expect(buildEncryptionRequest(off, stored)).toEqual({ enabled: false })
    expect(buildEncryptionRequest(off, { ...stored, enabled: false })).toBeUndefined()
  })

  it('asks for the acknowledgement only when the provider newly becomes plain', () => {
    const values = { ...initialEncryptionValues(stored), acknowledged: true }
    expect(needsPlaintextAcknowledgement(values, stored)).toBe(false)
    expect(buildEncryptionRequest(values, stored)).not.toHaveProperty('acknowledge_plaintext')
    expect(needsPlaintextAcknowledgement(values, { ...stored, enabled: false })).toBe(true)
    expect(buildEncryptionRequest(values, { ...stored, on_failure: 'notice' })).toMatchObject({ acknowledge_plaintext: true })
  })

  it('notices unsaved changes, ignoring blank lines', () => {
    const values = initialEncryptionValues(stored)
    expect(hasUnsavedEncryptionChanges({ ...values, allowed_users: '@a:x.org\n' }, stored)).toBe(false)
    expect(hasUnsavedEncryptionChanges({ ...values, allowed_users: '@b:x.org' }, stored)).toBe(true)
    expect(hasUnsavedEncryptionChanges({ ...values, on_failure: 'skip' }, stored)).toBe(true)
    expect(hasUnsavedEncryptionChanges({ ...values, enabled: false }, stored)).toBe(true)
  })
})

describe('hasUnsavedSetupChanges', () => {
  const matrix = providerTypesFixture.find(({ type }) => type === 'matrix') as NotificationProviderType
  const provider = {
    settings: { base_url: 'https://example.com', room_id: '!r:example.com' },
    stored_secrets: ['access_token'],
    encryption: stored,
  }
  const settings = initialSettingValues(matrix, provider)
  const encryption_form = initialEncryptionValues(stored)

  it.each<[string, Partial<ProviderFormValues>, boolean]>([
    ['nothing', {}, false],
    ['a typed access token', { settings: { ...settings, access_token: 'new' } }, true],
    ['only spaces as access token', { settings: { ...settings, access_token: '  ' } }, false],
    ['an access token marked to be cleared', { cleared_settings: { access_token: true } }, true],
    ['another server address', { settings: { ...settings, base_url: 'https://other.example.com' } }, true],
    ['another path on the same server', { settings: { ...settings, base_url: 'https://example.com/matrix' } }, true],
    ['a trailing slash on the server address', { settings: { ...settings, base_url: 'https://example.com/' } }, true],
    ['a blank server address', { settings: { ...settings, base_url: '' } }, true],
    ['a half-typed server address', { settings: { ...settings, base_url: 'https:/' } }, true],
    ['spaces around the server address, which a save drops', { settings: { ...settings, base_url: ' https://example.com ' } }, false],
    ['the room', { settings: { ...settings, room_id: '!s:example.com' } }, false],
    ['the readers', { encryption_form: { ...encryption_form, allowed_users: '@b:x.org' } }, true],
  ])('compares %s', (_what, change, expected) => {
    expect(hasUnsavedSetupChanges({ settings, encryption_form, ...change }, provider)).toBe(expected)
  })
})
