import { describe, it, expect } from 'vitest'

import generatedFieldsSource from '../components/notifications/GeneratedProviderFields.tsx?raw'
import generatedSettingsSource from '../components/notifications/generatedSettings.ts?raw'
import encryptionFieldsSource from '../components/notifications/MatrixEncryptionFields.tsx?raw'
import encryptionPanelSource from '../components/notifications/MatrixEncryptionPanel.tsx?raw'
import providerFormSource from '../components/notifications/ProviderForm.tsx?raw'
import typesPageSource from '../pages/NotificationProviderTypes.tsx?raw'
import pageSource from '../pages/Notifications.tsx?raw'
import { localeTrees, missingLocaleKeys, readLocaleKey } from './utils/localeKeys'

/** Every text key the notification provider screens name, also those chosen by a condition or a map. */
const USED_KEYS = [
  ...new Set(
    [
      generatedFieldsSource,
      generatedSettingsSource,
      providerFormSource,
      encryptionFieldsSource,
      encryptionPanelSource,
      pageSource,
      typesPageSource,
    ].flatMap((source) =>
      [...source.matchAll(/'(notificationProviders\.[A-Za-z0-9_.]+)'/g)].map((match) => match[1]),
    ),
  ),
]

const PROVIDER_TYPES_ROOT = 'notificationProviders.providerTypes'

const flattenKeys = (node: unknown, path: string): string[] =>
  typeof node === 'object' && node !== null
    ? Object.entries(node).flatMap(([key, child]) => flattenKeys(child, `${path}.${key}`))
    : [path]

describe('notification provider texts in every locale', () => {
  it('finds the keys the screens use', () => {
    expect(USED_KEYS).toContain('notificationProviders.settingStored')
    expect(USED_KEYS).toContain('notificationProviders.telegramChatId')
    expect(USED_KEYS).toContain('notificationProviders.providerTypes.search')
    expect(USED_KEYS).toContain('notificationProviders.encryption.reasonNoKey')
  })

  it('has a non-blank value for each key in every locale', () => {
    expect(missingLocaleKeys(USED_KEYS)).toEqual([])
  })

  // The page never names the plural forms and the category labels in full, so they are read from English.
  it('has every provider types screen text, with plural forms and category labels, in every locale', () => {
    const keys = flattenKeys(readLocaleKey(localeTrees['../../locales/en/translation.json'], PROVIDER_TYPES_ROOT), PROVIDER_TYPES_ROOT)

    expect(keys).toContain(`${PROVIDER_TYPES_ROOT}.switchOffMessage_one`)
    expect(keys).toContain(`${PROVIDER_TYPES_ROOT}.categories.other`)
    expect(missingLocaleKeys(keys)).toEqual([])
  })

  it.each(['settingDefault', 'settingAddressSchemes'])('keeps the {{value}} placeholder of %s in every locale', (key) => {
    const missing = Object.entries(localeTrees)
      .filter(([, tree]) => !String(readLocaleKey(tree, `notificationProviders.${key}`)).includes('{{value}}'))
      .map(([path]) => path)
    expect(missing).toEqual([])
  })
})
