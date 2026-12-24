import { describe, it, expect } from 'vitest'

import { APPRISE_TEMPLATE_PRESETS } from '../appriseSettings'
import { GENERIC_TEMPLATE_PRESETS } from '../genericTemplates'
import { PINGLET_TEMPLATE_PRESETS } from '../pingletSettings'

/** Text with quotes, a backslash, an apostrophe and a line break, as a real alert can carry. */
const TRICKY = 'It\'s "one" C:\\temp\nLine two'

/** The fields a real send gives a template. Any other `.Field` name fails the render. */
const EVENT_FIELDS: Record<string, unknown> = {
  Title: TRICKY,
  Message: TRICKY,
  Time: '2026-12-23T10:00:00Z',
  EventType: 'uptime_down',
}

/** The host details a real send places under `.Data`, with the same tricky text. */
const HOST_DATA: Record<string, unknown> = {
  HostName: TRICKY,
  HostIP: '10.0.0.5',
  ServiceCount: 2,
  Services: TRICKY,
}

/**
 * Renders the Go template actions the starter texts use: `{{toJSON .Field}}` and
 * `{{toJSON (index .Data "Key")}}`. A key missing from `.Data` renders as null, as Go's `index` does
 * with a nil value. Any other action or unknown name throws, so a starter cannot reference a
 * variable Charon does not send.
 */
function renderStarter(template: string, data: Record<string, unknown> | null): string {
  const values: Record<string, unknown> = { ...EVENT_FIELDS, Data: data }
  const rendered = template.replace(
    /\{\{toJSON (?:\(index \.Data "(\w+)"\)|\.(\w+))\}\}/g,
    (_match: string, dataKey: string | undefined, field: string | undefined) => {
      if (dataKey !== undefined) {
        return JSON.stringify(data?.[dataKey] ?? null)
      }
      if (field === undefined || !(field in values)) {
        throw new Error(`Starter uses a variable that is not sent: ${field ?? 'unknown'}`)
      }
      return JSON.stringify(values[field])
    },
  )
  if (rendered.includes('{{')) {
    throw new Error(`Starter has an action this test does not render: ${rendered}`)
  }
  return rendered
}

const STARTERS: Array<[string, string]> = [
  ['generic minimal', GENERIC_TEMPLATE_PRESETS.minimal],
  ['generic detailed', GENERIC_TEMPLATE_PRESETS.detailed],
  ['pinglet minimal', PINGLET_TEMPLATE_PRESETS.minimal],
  ['pinglet detailed', PINGLET_TEMPLATE_PRESETS.detailed],
  ['apprise minimal', APPRISE_TEMPLATE_PRESETS.minimal],
  ['apprise detailed', APPRISE_TEMPLATE_PRESETS.detailed],
]

describe('starter texts', () => {
  it.each(STARTERS)('%s inserts every value with toJSON', (_name, template) => {
    expect(template).not.toMatch(/\{\{(?!toJSON )/)
  })

  it.each(STARTERS)('%s renders valid JSON with event data and without it', (_name, template) => {
    expect(() => JSON.parse(renderStarter(template, HOST_DATA))).not.toThrow()
    expect(() => JSON.parse(renderStarter(template, null))).not.toThrow()
  })

  it.each(STARTERS)('%s keeps quotes, a backslash and line breaks in the message', (_name, template) => {
    const parsed = JSON.parse(renderStarter(template, HOST_DATA)) as Record<string, unknown>
    // Apprise sends the text as "body"; every other starter uses "message".
    expect(parsed.message ?? parsed.body).toBe(TRICKY)
  })

  it('generic detailed keeps the host details that legacyDetailedTemplate sends', () => {
    const parsed = JSON.parse(renderStarter(GENERIC_TEMPLATE_PRESETS.detailed, HOST_DATA)) as Record<string, unknown>
    expect(parsed).toMatchObject({
      host: TRICKY,
      host_ip: '10.0.0.5',
      service_count: 2,
      services: TRICKY,
      event: 'uptime_down',
    })
    expect(parsed.data).toEqual(HOST_DATA)
  })

  it('generic detailed renders host details as null, not an empty string, without event data', () => {
    const parsed = JSON.parse(renderStarter(GENERIC_TEMPLATE_PRESETS.detailed, null)) as Record<string, unknown>
    expect(parsed).toMatchObject({ host: null, host_ip: null, service_count: null, services: null })
  })

  it('Pinglet detailed takes the host from the host data, not from a top-level field', () => {
    const template = PINGLET_TEMPLATE_PRESETS.detailed
    expect(template).toContain('(index .Data "HostName")')
    expect(template).not.toMatch(/\{\{toJSON \.HostName\}\}/)

    const parsed = JSON.parse(renderStarter(template, HOST_DATA)) as { data: Record<string, unknown> }
    expect(parsed.data).toMatchObject({ host: TRICKY, host_ip: '10.0.0.5', service_count: 2 })
  })
})
