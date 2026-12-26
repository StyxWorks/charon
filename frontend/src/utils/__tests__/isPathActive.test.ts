import { describe, expect, it } from 'vitest'

import { isPathActive } from '../isPathActive'

describe('isPathActive', () => {
  it.each([
    ['/settings/notifications', true],
    ['/settings/notifications/provider-types', true],
    ['/settings/notifications-archive', false],
    ['/settings', false],
  ])('for %s is %s', (pathname, expected) => {
    expect(isPathActive(pathname, '/settings/notifications')).toBe(expected)
  })
})
