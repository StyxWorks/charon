import { describe, it, expect } from 'vitest'

import { EXPECTED_LOCALE_COUNT, localeTrees, missingLocaleKeys, readLocaleKey } from './utils/localeKeys'

const AVAILABLE_VARIABLES_KEY = 'notificationProviders.availableVariables'
const SAVED_TEMPLATE_TEXT_SOURCE_KEY = 'notificationProviders.savedTemplateTextSource'

/**
 * UTF-8 text that was decoded as Latin-1 and saved again shows lead bytes (U+00C2-U+00F4) followed by a
 * continuation byte (U+0080-U+00BF), for example "Â«" for «. Real locale text never contains that pair.
 */
const MOJIBAKE_PATTERN = /[\u00C2-\u00F4][\u0080-\u00BF]/

/** Matches the `{{name}}` placeholder that the saved-template hint fills in at render time. */
const NAME_PLACEHOLDER = '{{name}}'

/** Variables Charon really sends to a template. Anything else named in the help text is stale. */
const REAL_VARIABLES = ['.Title', '.Message', '.Time', '.EventType', '.Data']
const RETIRED_VARIABLES = ['.Status', '.Name', '.Latency']

describe('template variable help in every locale', () => {
  it(`bundles exactly ${EXPECTED_LOCALE_COUNT} locale files`, () => {
    expect(Object.keys(localeTrees)).toHaveLength(EXPECTED_LOCALE_COUNT)
  })

  it('has a non-blank variable help line in every locale', () => {
    expect(missingLocaleKeys([AVAILABLE_VARIABLES_KEY])).toEqual([])
  })

  it('names only variables that exist and lists each real one', () => {
    const stale = Object.entries(localeTrees).filter(([, tree]) => {
      const help = readLocaleKey(tree, AVAILABLE_VARIABLES_KEY)
      if (typeof help !== 'string') return true
      const mentionsRetired = RETIRED_VARIABLES.some((name) => help.includes(name))
      const missingReal = REAL_VARIABLES.some((name) => !help.includes(name))
      return mentionsRetired || missingReal
    })
    expect(stale.map(([path]) => path)).toEqual([])
  })

  it('does not mention the retired Discord-only rollout in any locale', () => {
    const stale = Object.entries(localeTrees).filter(([, tree]) => {
      const help = readLocaleKey(tree, AVAILABLE_VARIABLES_KEY)
      return typeof help !== 'string' || /discord/i.test(help)
    })
    expect(stale.map(([path]) => path)).toEqual([])
  })

  it('stores the saved-template hint as readable text with its name placeholder in every locale', () => {
    const broken = Object.entries(localeTrees).flatMap(([path, tree]) => {
      const text = readLocaleKey(tree, SAVED_TEMPLATE_TEXT_SOURCE_KEY)
      if (typeof text !== 'string') return [`${path} missing`]
      const problems: string[] = []
      if (MOJIBAKE_PATTERN.test(text)) problems.push(`${path} mojibake`)
      if (!text.includes(NAME_PLACEHOLDER)) problems.push(`${path} lost ${NAME_PLACEHOLDER}`)
      return problems
    })
    expect(broken).toEqual([])
  })

  it('has no mojibake in any notificationProviders key added on this branch', () => {
    const broken = Object.entries(localeTrees).flatMap(([path, tree]) =>
      [AVAILABLE_VARIABLES_KEY, SAVED_TEMPLATE_TEXT_SOURCE_KEY]
        .filter((key) => {
          const text = readLocaleKey(tree, key)
          return typeof text === 'string' && MOJIBAKE_PATTERN.test(text)
        })
        .map((key) => `${path} ${key}`),
    )
    expect(broken).toEqual([])
  })

  it('tells every locale to insert values with toJSON', () => {
    const stale = Object.entries(localeTrees).filter(([, tree]) => {
      const help = readLocaleKey(tree, AVAILABLE_VARIABLES_KEY)
      return typeof help !== 'string' || !help.includes('toJSON')
    })
    expect(stale.map(([path]) => path)).toEqual([])
  })
})
