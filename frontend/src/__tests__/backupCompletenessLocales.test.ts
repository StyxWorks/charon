import { describe, it, expect } from 'vitest'

import { EXPECTED_LOCALE_COUNT, localeTrees, missingLocaleKeys, readLocaleKey } from './utils/localeKeys'

const NEW_KEYS = [
  'backups.createIncomplete_one',
  'backups.createIncomplete_other',
  'backups.completeness.incomplete',
  'backups.completeness.incompleteTooltip',
  'backups.restoreErrors.rolledBack',
  'backups.restoreErrors.rolledBackIncomplete',
  'backups.restoreErrors.rollbackFailed',
  'backups.restoreErrors.safetyBackup',
] as const

const REQUIRED_PLACEHOLDERS: ReadonlyArray<readonly [string, string]> = [
  ['backups.createIncomplete_one', '{{count}}'],
  ['backups.createIncomplete_other', '{{count}}'],
  ['backups.restoreErrors.safetyBackup', '{{filename}}'],
]

const EN_PATH = '../../locales/en/translation.json'

describe('backup completeness text in every locale', () => {
  it(`bundles exactly ${EXPECTED_LOCALE_COUNT} locale files`, () => {
    expect(Object.keys(localeTrees)).toHaveLength(EXPECTED_LOCALE_COUNT)
  })

  it('has a non-empty value for each new key in every locale', () => {
    expect(missingLocaleKeys(NEW_KEYS)).toEqual([])
  })

  it.each(REQUIRED_PLACEHOLDERS)('keeps the placeholder of %s in every locale', (key, placeholder) => {
    const missing = Object.entries(localeTrees)
      .filter(([, tree]) => !String(readLocaleKey(tree, key)).includes(placeholder))
      .map(([path]) => path)
    expect(missing).toEqual([])
  })

  it('translates the new texts in every non-English locale', () => {
    const untranslated = Object.entries(localeTrees)
      .filter(([path]) => path !== EN_PATH)
      .flatMap(([path, tree]) =>
        NEW_KEYS.filter((key) => readLocaleKey(tree, key) === readLocaleKey(localeTrees[EN_PATH], key)).map(
          (key) => `${path} ${key}`
        )
      )
    expect(untranslated).toEqual([])
  })

  it('uses the specified English texts', () => {
    const en = localeTrees[EN_PATH]
    expect(readLocaleKey(en, 'backups.completeness.incomplete')).toBe('Incomplete')
    expect(readLocaleKey(en, 'backups.completeness.incompleteTooltip')).toBe(
      "Some files could not be read and are missing from this backup. Check the file permissions in Charon's data folder, then make a new backup."
    )
    expect(readLocaleKey(en, 'backups.restoreErrors.rolledBack')).toBe(
      'The restore failed. Your previous files were put back.'
    )
    expect(readLocaleKey(en, 'backups.restoreErrors.rolledBackIncomplete')).toBe(
      'The restore failed. Your previous files were put back, except for some that could not be read before the restore. Check them.'
    )
    expect(readLocaleKey(en, 'backups.restoreErrors.rollbackFailed')).toBe(
      'The restore failed and your previous files could not all be put back. Restore the safety backup by hand.'
    )
    expect(readLocaleKey(en, 'backups.restoreErrors.safetyBackup')).toBe('Safety backup: {{filename}}')
  })
})
