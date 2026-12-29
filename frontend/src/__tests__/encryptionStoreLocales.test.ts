import { describe, it, expect } from 'vitest'

import { missingLocaleKeys } from './utils/localeKeys'

describe('Encrypted store labels in every locale', () => {
  it('has a non-blank Matrix encryption keys label in every locale', () => {
    expect(missingLocaleKeys(['encryption.stores.matrixEncryptionKeys'])).toEqual([])
  })
})
