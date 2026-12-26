import { describe, it, expect } from 'vitest'

import generatedFieldsSource from '../components/notifications/GeneratedProviderFields.tsx?raw'
import generatedSettingsSource from '../components/notifications/generatedSettings.ts?raw'
import providerFormSource from '../components/notifications/ProviderForm.tsx?raw'
import pageSource from '../pages/Notifications.tsx?raw'
import { localeTrees, missingLocaleKeys, readLocaleKey } from './utils/localeKeys'

/** Every text key the notification provider screens name, also those chosen by a condition or a map. */
const USED_KEYS = [
  ...new Set(
    [generatedFieldsSource, generatedSettingsSource, providerFormSource, pageSource].flatMap((source) =>
      [...source.matchAll(/'(notificationProviders\.[A-Za-z0-9_.]+)'/g)].map((match) => match[1]),
    ),
  ),
]

describe('notification provider form texts in every locale', () => {
  it('finds the keys the screens use', () => {
    expect(USED_KEYS).toContain('notificationProviders.settingStored')
    expect(USED_KEYS).toContain('notificationProviders.telegramChatId')
  })

  it('has a non-blank value for each key in every locale', () => {
    expect(missingLocaleKeys(USED_KEYS)).toEqual([])
  })

  it('keeps the {{value}} placeholder of the default text in every locale', () => {
    const missing = Object.entries(localeTrees)
      .filter(([, tree]) => !String(readLocaleKey(tree, 'notificationProviders.settingDefault')).includes('{{value}}'))
      .map(([path]) => path)
    expect(missing).toEqual([])
  })
})
