import { describe, it, expect } from 'vitest'

import { EXPECTED_LOCALE_COUNT, localeTrees, missingLocaleKeys } from './utils/localeKeys'

const CLEAR_SAVED_TOKEN_KEYS = ['notificationProviders.clearSavedToken'] as const

describe('Remove-saved-token string in every locale', () => {
  it(`bundles exactly ${EXPECTED_LOCALE_COUNT} locale files`, () => {
    expect(Object.keys(localeTrees)).toHaveLength(EXPECTED_LOCALE_COUNT)
  })

  it('has a non-blank value in every locale', () => {
    expect(missingLocaleKeys(CLEAR_SAVED_TOKEN_KEYS)).toEqual([])
  })
})
