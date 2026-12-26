import type { NotificationProviderType, ProviderSetting } from '../api/notificationProviderTypes'

/** Builds a setting description; every attribute not given has its blank value. */
export const makeSetting = (setting: Partial<ProviderSetting> & Pick<ProviderSetting, 'key'>): ProviderSetting => ({
  label: setting.key,
  type: 'string',
  required: false,
  secret: false,
  destination: false,
  advanced: false,
  help: '',
  example: '',
  default: '',
  choices: [],
  ...setting,
})

/** Builds a provider type; by default a switched-on generated type without settings. */
export const makeProviderType = (
  type: Partial<NotificationProviderType> & Pick<NotificationProviderType, 'type'>,
): NotificationProviderType => ({
  display_name: type.type,
  categories: ['other'],
  form: 'generated',
  enabled: true,
  saved_count: 0,
  self_hosted: false,
  supports_templates: true,
  legacy_detailed: false,
  settings: [],
  exactly_one: [],
  ...type,
})

const secretAddress = { type: 'url', required: true, secret: true, destination: true } as const

/** What the server answers on a fresh install: the established types are on, Matrix and Notifiarr are off. */
export const providerTypesFixture: NotificationProviderType[] = [
  makeProviderType({ type: 'apprise', display_name: 'Apprise', form: 'dedicated' }),
  makeProviderType({
    type: 'discord',
    display_name: 'Discord',
    legacy_detailed: true,
    settings: [makeSetting({ ...secretAddress, key: 'webhook_url', label: 'Webhook URL', example: 'https://discord.com/api/webhooks/000/not-a-real-token' })],
  }),
  makeProviderType({ type: 'email', display_name: 'Email', form: 'dedicated', supports_templates: false }),
  makeProviderType({
    type: 'gotify',
    display_name: 'Gotify',
    self_hosted: true,
    legacy_detailed: true,
    settings: [
      makeSetting({ key: 'base_url', label: 'Server address', type: 'url', required: true, destination: true, example: 'https://gotify.example.com' }),
      makeSetting({ key: 'token', label: 'Application token', secret: true, destination: true, example: 'not-a-real-token' }),
    ],
  }),
  makeProviderType({
    type: 'matrix',
    display_name: 'Matrix',
    enabled: false,
    self_hosted: true,
    settings: [
      makeSetting({ key: 'base_url', label: 'Homeserver address', type: 'url', required: true, destination: true }),
      makeSetting({ key: 'room_id', label: 'Room ID', required: true, destination: true }),
      makeSetting({ key: 'access_token', label: 'Access token', required: true, secret: true }),
      makeSetting({
        key: 'msg_type',
        label: 'Message type',
        type: 'select',
        advanced: true,
        default: 'm.text',
        choices: [{ value: 'm.text', label: 'Message' }, { value: 'm.notice', label: 'Notice' }],
      }),
    ],
  }),
  makeProviderType({
    type: 'ntfy',
    display_name: 'ntfy',
    self_hosted: true,
    legacy_detailed: true,
    settings: [
      makeSetting({ ...secretAddress, key: 'url', label: 'Topic URL' }),
      makeSetting({ key: 'token', label: 'Access token', secret: true }),
    ],
  }),
  makeProviderType({ type: 'pinglet', display_name: 'Pinglet', form: 'dedicated', self_hosted: true }),
  makeProviderType({
    type: 'pushover',
    display_name: 'Pushover',
    legacy_detailed: true,
    settings: [
      makeSetting({ key: 'user_key', label: 'User or group key', required: true, secret: true, destination: true }),
      makeSetting({ key: 'api_token', label: 'Application API token', required: true, secret: true }),
    ],
  }),
  makeProviderType({
    type: 'slack',
    display_name: 'Slack',
    legacy_detailed: true,
    settings: [makeSetting({ ...secretAddress, key: 'webhook_url', label: 'Webhook URL' })],
  }),
  makeProviderType({
    type: 'telegram',
    display_name: 'Telegram',
    legacy_detailed: true,
    settings: [
      makeSetting({ key: 'bot_token', label: 'Bot token', required: true, secret: true }),
      makeSetting({ key: 'chat_id', label: 'Chat ID', required: true, destination: true }),
    ],
  }),
  makeProviderType({ type: 'webpush', display_name: 'Web Push', form: 'dedicated', legacy_detailed: true }),
  makeProviderType({
    type: 'webhook',
    display_name: 'Webhook',
    self_hosted: true,
    legacy_detailed: true,
    settings: [makeSetting({ ...secretAddress, key: 'url', label: 'URL' })],
  }),
]

/** The fixture with one or more types switched on or off. */
export const providerTypesWith = (switches: Record<string, boolean>): NotificationProviderType[] =>
  providerTypesFixture.map((type) => ({ ...type, enabled: switches[type.type] ?? type.enabled }))
