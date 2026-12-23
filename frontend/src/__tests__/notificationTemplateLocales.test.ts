import { describe, it, expect } from 'vitest'

import { EXPECTED_LOCALE_COUNT, localeTrees, missingLocaleKeys, readLocaleKey } from './utils/localeKeys'

const AVAILABLE_VARIABLES_KEY = 'notificationProviders.availableVariables'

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

  it('tells every locale to insert values with toJSON', () => {
    const stale = Object.entries(localeTrees).filter(([, tree]) => {
      const help = readLocaleKey(tree, AVAILABLE_VARIABLES_KEY)
      return typeof help !== 'string' || !help.includes('toJSON')
    })
    expect(stale.map(([path]) => path)).toEqual([])
  })
})
