import { describe, it, expect } from 'vitest'

import { EXPECTED_LOCALE_COUNT, localeTrees, missingLocaleKeys, readLocaleKey } from './utils/localeKeys'

const APPRISE_KEYS = [
  'notificationProviders.apprise',
  'notificationProviders.appriseIntro',
  'notificationProviders.appriseDocsLink',
  'notificationProviders.appriseBaseUrl',
  'notificationProviders.appriseBaseUrlHelp',
  'notificationProviders.appriseBaseUrlInvalid',
  'notificationProviders.appriseConfigKey',
  'notificationProviders.appriseConfigKeyHelp',
  'notificationProviders.appriseConfigKeyInvalid',
  'notificationProviders.appriseAdvanced',
  'notificationProviders.appriseTag',
  'notificationProviders.appriseTagHelp',
  'notificationProviders.appriseTagInvalid',
  'notificationProviders.appriseNotifyType',
  'notificationProviders.appriseNotifyTypeInfo',
  'notificationProviders.appriseNotifyTypeSuccess',
  'notificationProviders.appriseNotifyTypeWarning',
  'notificationProviders.appriseNotifyTypeFailure',
  'notificationProviders.appriseFormat',
  'notificationProviders.appriseFormatText',
  'notificationProviders.appriseFormatMarkdown',
  'notificationProviders.appriseFormatHtml',
  'notificationProviders.appriseDefaultOption',
  'notificationProviders.appriseBasicAuthUsername',
  'notificationProviders.appriseBasicAuthPassword',
  'notificationProviders.appriseBasicAuthPasswordPlaceholder',
  'notificationProviders.appriseBasicAuthHelp',
  'notificationProviders.appriseBasicAuthStored',
  'notificationProviders.appriseBasicAuthClear',
  'notificationProviders.appriseBasicAuthReenterHint',
  'notificationProviders.appriseBasicAuthReenterError',
  'notificationProviders.appriseBasicAuthPairError',
  'notificationProviders.appriseBasicAuthInvalid',
  'notificationProviders.appriseTemplateHelp',
  'notificationProviders.appriseDetailedSameAsMinimal',
  // Shared with every provider that takes a server URL; the Apprise server URL uses it too.
  'notificationProviders.providerBaseUrlPrivateNetworkOff',
] as const

describe('Apprise provider strings in every locale', () => {
  it(`bundles exactly ${EXPECTED_LOCALE_COUNT} locale files`, () => {
    expect(Object.keys(localeTrees)).toHaveLength(EXPECTED_LOCALE_COUNT)
  })

  it('has a non-blank value for each Apprise key in every locale', () => {
    expect(missingLocaleKeys(APPRISE_KEYS)).toEqual([])
  })

  it('tells every locale that a custom template may set the template field and must use toJSON', () => {
    const stale = Object.entries(localeTrees).filter(([, tree]) => {
      const help = readLocaleKey(tree, 'notificationProviders.appriseTemplateHelp')
      return typeof help !== 'string' || !help.includes('"template"') || !help.includes('toJSON')
    })
    expect(stale.map(([path]) => path)).toEqual([])
  })

  it('tells every locale that the Tag field also applies to custom templates', () => {
    const stale = Object.entries(localeTrees).filter(([, tree]) => {
      const help = readLocaleKey(tree, 'notificationProviders.appriseTagHelp')
      return typeof help !== 'string' || !help.includes('custom template')
    })
    expect(stale.map(([path]) => path)).toEqual([])
  })
})
