import { describe, expect, it } from 'vitest'

import { makeProviderType, makeSetting } from '../../../test-utils/notificationProviderTypes'
import {
  buildSettingsRequest,
  initialGroupChoices,
  initialSettingValues,
  isWholeNumber,
  previewSettings,
  serverChanged,
  settingLabel,
  unchosenKeys,
} from '../generatedSettings'

import type { ProviderSettingValue } from '../../../api/notifications'

const everyType = makeProviderType({
  type: 'invented',
  settings: [
    makeSetting({ key: 'text' }),
    makeSetting({ key: 'address', type: 'url', destination: true }),
    makeSetting({ key: 'note', type: 'multiline' }),
    makeSetting({ key: 'level', type: 'select', choices: [{ value: 'a', label: 'A' }] }),
    makeSetting({ key: 'items', type: 'list' }),
    makeSetting({ key: 'count', type: 'number' }),
    makeSetting({ key: 'flag', type: 'bool' }),
    makeSetting({ key: 'password', secret: true }),
  ],
})

const grouped = makeProviderType({
  type: 'grouped',
  settings: [
    makeSetting({ key: 'token', secret: true }),
    makeSetting({ key: 'webhook', type: 'url', secret: true, destination: true }),
    makeSetting({ key: 'plain' }),
  ],
  exactly_one: [['token', 'webhook', 'plain']],
})

describe('initialSettingValues', () => {
  it('starts every control blank for a new provider', () => {
    expect(initialSettingValues(everyType)).toEqual({
      text: '', address: '', note: '', level: '', items: '', count: '', flag: false, password: '',
    })
  })

  it('shows saved values as text, and never a secret', () => {
    const settings = { text: 'x', items: ['a', 'b'], count: 3, flag: true, password: 'leaked' }
    expect(initialSettingValues(everyType, { settings })).toMatchObject({
      text: 'x', items: 'a\nb', count: '3', flag: true, password: '',
    })
  })

  it('starts a switch on its default, and a required select on a real choice', () => {
    const type = makeProviderType({
      type: 'defaults',
      settings: [
        makeSetting({ key: 'on', type: 'bool', default: 'true' }),
        makeSetting({ key: 'first', type: 'select', required: true, choices: [{ value: 'a', label: 'A' }] }),
        makeSetting({ key: 'preset', type: 'select', required: true, default: 'b', choices: [{ value: 'a', label: 'A' }, { value: 'b', label: 'B' }] }),
        makeSetting({ key: 'empty', type: 'select', required: true }),
      ],
    })
    expect(initialSettingValues(type)).toEqual({ on: true, first: 'a', preset: 'b', empty: '' })
    expect(initialSettingValues(type, { settings: { on: false } })).toMatchObject({ on: false })
  })
})

describe('buildSettingsRequest', () => {
  it('converts each control to the type the server expects', () => {
    const settings: Record<string, ProviderSettingValue> = {
      text: ' x ', address: ' https://a.example.com ', note: '  kept \n', level: 'a', items: ' a \n\n b\n', count: '42', flag: true, password: ' p ',
    }
    expect(buildSettingsRequest(everyType, { settings }, [])).toEqual({
      settings: { text: 'x', address: 'https://a.example.com', note: '  kept \n', level: 'a', items: ['a', 'b'], count: 42, flag: true, password: 'p' },
      clear_settings: [],
    })
  })

  it('leaves blank values out, and always sends a switch', () => {
    const settings = { text: '  ', items: '\n', count: '', password: '' }
    expect(buildSettingsRequest(everyType, { settings }, ['password'])).toEqual({ settings: { flag: false }, clear_settings: [] })
  })

  it('ignores values of settings the type does not have', () => {
    expect(buildSettingsRequest(grouped, { settings: { other: 'leak', token: 't' } }, []).settings).toEqual({ token: 't' })
  })

  it('removes a saved secret instead of sending a new value for it', () => {
    const form = { settings: { password: 'typed' }, cleared_settings: { password: true } }
    expect(buildSettingsRequest(everyType, form, ['password'])).toEqual({ settings: { flag: false }, clear_settings: ['password'] })
  })

  it('sends only the chosen alternative and removes the saved secret of another one', () => {
    const form = { settings: { token: 'old', webhook: 'https://a.example.com' }, setting_groups: { group_0: 'webhook' } }
    expect(buildSettingsRequest(grouped, form, ['token'])).toEqual({
      settings: { webhook: 'https://a.example.com' },
      clear_settings: ['token'],
    })
    expect(buildSettingsRequest(grouped, form, []).clear_settings).toEqual([])
  })
})

describe('groups of alternatives', () => {
  it('starts on the first one, or on the one with a saved value', () => {
    expect(initialGroupChoices(grouped)).toEqual({ group_0: 'token' })
    expect(initialGroupChoices(grouped, { stored_secrets: ['webhook'] })).toEqual({ group_0: 'webhook' })
    expect(initialGroupChoices(grouped, { settings: { plain: 'x' } })).toEqual({ group_0: 'plain' })
  })

  it('treats the first one as chosen when nothing is chosen yet', () => {
    expect([...unchosenKeys(grouped, undefined)]).toEqual(['webhook', 'plain'])
  })
})

describe('previewSettings', () => {
  it('drops credentials and keeps plain values and addresses', () => {
    expect(previewSettings(grouped, { token: 't', webhook: 'https://a.example.com', plain: 'x' })).toEqual({
      webhook: 'https://a.example.com',
      plain: 'x',
    })
  })
})

describe('serverChanged', () => {
  const saved = { settings: { address: 'https://a.example.com/path' } }

  it.each([
    ['the same server with another path', 'https://A.example.com/other', false],
    ['another host', 'https://b.example.com', true],
    ['another scheme', 'http://a.example.com', true],
    ['text that is not an address yet', 'https:/', false],
    ['a blank field', '', false],
  ])('compares %s', (_label, address, expected) => {
    expect(serverChanged(everyType, saved, { address })).toBe(expected)
  })

  it.each([
    ['its default port written out', 'mqtts://A.example.com:8883', false],
    ['another host', 'mqtts://b.example.com', true],
    ['another port', 'mqtts://a.example.com:8884', true],
    ['another scheme', 'mqtt://a.example.com', true],
    ['text that is not an address yet', 'mqtts', false],
  ])('compares a broker address with %s', (_label, address, expected) => {
    expect(serverChanged(everyType, { settings: { address: 'mqtts://a.example.com' } }, { address })).toBe(expected)
  })

  it('uses the default address for a blank value, and never compares a secret one', () => {
    const type = makeProviderType({
      type: 'x',
      settings: [makeSetting({ key: 'address', type: 'url', destination: true, default: 'https://default.example.com' })],
    })
    expect(serverChanged(type, saved, { address: '' })).toBe(true)
    expect(serverChanged(type, {}, { address: 'https://default.example.com' })).toBe(false)
    expect(serverChanged(grouped, {}, { webhook: 'https://b.example.com' })).toBe(false)
  })
})

describe('small helpers', () => {
  it.each([['1', true], ['-5', true], ['1.5', false], ['1e3', false], ['99999999999999999999', false]])('isWholeNumber(%s)', (text, expected) => {
    expect(isWholeNumber(text)).toBe(expected)
  })

  it('translates the labels it knows and shows the described label or key otherwise', () => {
    const t = (key: string) => `translated:${key}`
    expect(settingLabel(t, 'telegram', makeSetting({ key: 'chat_id' }))).toBe('translated:notificationProviders.telegramChatId')
    expect(settingLabel(t, 'matrix', makeSetting({ key: 'room_id', label: 'Room ID' }))).toBe('Room ID')
    expect(settingLabel(t, 'matrix', makeSetting({ key: 'room_id', label: '' }))).toBe('room_id')
  })
})
