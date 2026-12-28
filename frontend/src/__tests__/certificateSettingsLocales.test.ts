import { describe, it, expect } from 'vitest'

import { EXPECTED_LOCALE_COUNT, localeTrees, missingLocaleKeys, readLocaleKey } from './utils/localeKeys'

const NEW_KEYS = [
  'systemSettings.general.acmeEmail',
  'systemSettings.general.acmeEmailHelper',
  'systemSettings.general.acmeEmailRequired',
  'systemSettings.general.acmeEmailInvalid',
  'systemSettings.general.zeroSslNeedsEmail',
  'systemSettings.general.zeroSslFreePlan',
  'systemSettings.general.stagingUntrusted',
  'certificates.autoManage',
  'certificates.autoManageHelp',
] as const

const EN_PATH = '../../locales/en/translation.json'

describe('certificate settings text in every locale', () => {
  it(`bundles exactly ${EXPECTED_LOCALE_COUNT} locale files`, () => {
    expect(Object.keys(localeTrees)).toHaveLength(EXPECTED_LOCALE_COUNT)
  })

  it('has a non-empty value for each new key in every locale', () => {
    expect(missingLocaleKeys(NEW_KEYS)).toEqual([])
  })

  it('translates the new texts in every other locale', () => {
    const untranslated = Object.entries(localeTrees)
      .filter(([path]) => path !== EN_PATH)
      .flatMap(([path, tree]) =>
        NEW_KEYS.filter((key) => readLocaleKey(tree, key) === readLocaleKey(localeTrees[EN_PATH], key)).map(
          (key) => `${path} ${key}`
        )
      )
    expect(untranslated).toEqual([])
  })

  it('names no authority in the automatic certificate texts (GitHub #2532)', () => {
    const named = Object.entries(localeTrees)
      .filter(([, tree]) =>
        ['autoManage', 'autoManageHelp'].some((key) =>
          /Let's Encrypt|ZeroSSL/.test(String(readLocaleKey(tree, `certificates.${key}`)))
        )
      )
      .map(([path]) => path)
    expect(named).toEqual([])
  })

  it('states the free plan limit in every locale (GitHub #2530)', () => {
    const incomplete = Object.entries(localeTrees)
      .filter(([, tree]) => !/(?=.*2027)(?=.*ZeroSSL)(?=.*3)/.test(String(readLocaleKey(tree, 'systemSettings.general.zeroSslFreePlan'))))
      .map(([path]) => path)
    expect(incomplete).toEqual([])
  })
})
