import { describe, it, expect } from 'vitest'

import credentialManagerSource from '../components/CredentialManager.tsx?raw'
import credentialFieldsSource from '../components/DNSCredentialFields.tsx?raw'
import providerFormSource from '../components/DNSProviderForm.tsx?raw'
import {
  EXPECTED_LOCALE_COUNT,
  localeTrees,
  missingLocaleKeys,
  readLocaleKey,
  usedTranslationKeys,
} from './utils/localeKeys'

const NEW_KEYS = [
  'dnsProviders.propagationTimeoutHint',
  'dnsProviders.saveFailed',
  'dnsProviders.typesLoadFailed',
  'dnsProviders.noAutomationNotice',
  'dnsProviders.cannotAutomate',
  'dnsProviders.configIssue',
  'dnsProviders.retry',
  'credentials.useMultiCredentials',
  'credentials.manageCredentials',
  'credentials.multiCredentialInfo',
  'credentials.keepCredentialsHint',
  'credentials.disableWarning',
  'credentials.enableWarningTitle',
  'credentials.enableWarning',
  'credentials.enableConfirm',
  'credentials.enableFailed',
  'credentials.propagationTimeoutHint',
  'credentials.replaceAllHint',
] as const

describe('DNS provider form messages in every locale', () => {
  it(`bundles exactly ${EXPECTED_LOCALE_COUNT} locale files`, () => {
    expect(Object.keys(localeTrees)).toHaveLength(EXPECTED_LOCALE_COUNT)
  })

  it('has a non-empty value for each new key in every locale', () => {
    expect(missingLocaleKeys(NEW_KEYS)).toEqual([])
  })

  it('has every key the provider and zone credential forms use, in every locale', () => {
    const used = [providerFormSource, credentialManagerSource, credentialFieldsSource].flatMap(usedTranslationKeys)
    expect(used).toContain('credentials.zoneFilterHint')
    expect(missingLocaleKeys([...new Set(used)])).toEqual([])
  })

  it('has the same credential keys and placeholders in every locale', () => {
    const credentialTexts = (tree: unknown) => (tree as { credentials: Record<string, string> }).credentials
    const shape = (tree: unknown) =>
      Object.entries(credentialTexts(tree))
        .map(([key, text]) => `${key} ${(text.match(/\{\{\w+\}\}/g) ?? []).join()}`)
        .sort()
    const expected = shape(localeTrees['../../locales/en/translation.json'])
    const different = Object.entries(localeTrees)
      .filter(([, tree]) => JSON.stringify(shape(tree)) !== JSON.stringify(expected))
      .map(([path]) => path)
    expect(different).toEqual([])
  })

  it('translates the new texts in every other locale', () => {
    const en = localeTrees['../../locales/en/translation.json']
    const untranslated = Object.entries(localeTrees)
      .filter(([, tree]) => tree !== en)
      .flatMap(([path, tree]) =>
        NEW_KEYS.filter((key) => readLocaleKey(tree, key) === readLocaleKey(en, key)).map((key) => `${path} ${key}`)
      )
    expect(untranslated).toEqual([])
  })

  it('names Tencent Cloud DNSPod in every locale (GitHub #2438)', () => {
    const key = 'dnsProviders.types.tencentcloud'
    expect(missingLocaleKeys([key])).toEqual([])
    const unnamed = Object.entries(localeTrees)
      .filter(([, tree]) => !String(readLocaleKey(tree, key)).includes('DNSPod'))
      .map(([path]) => path)
    expect(unnamed).toEqual([])
  })

  it('has no polling interval text (GitHub #2490)', () => {
    const left = Object.entries(localeTrees)
      .filter(([, tree]) =>
        ['pollingInterval', 'pollingIntervalHint'].some((key) => readLocaleKey(tree, `dnsProviders.${key}`) !== undefined)
      )
      .map(([path]) => path)
    expect(left).toEqual([])
  })
})
