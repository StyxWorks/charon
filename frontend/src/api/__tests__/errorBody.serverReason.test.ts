import { describe, expect, it } from 'vitest'

import { serverErrorText, withServerReason } from '../errorBody'

const refusal = (error: unknown) => ({ response: { status: 400, data: { error } } })

describe('serverErrorText', () => {
  it('returns the error text of the response', () => {
    expect(serverErrorText(refusal('invalid credentials: api_token'))).toBe('invalid credentials: api_token')
  })

  it.each([undefined, null, new Error('Network Error'), refusal(''), refusal({ code: 1 }), { response: {} }])(
    'returns undefined when the server gave no text (%#)',
    (err) => {
      expect(serverErrorText(err)).toBeUndefined()
    }
  )

  it('keeps the localized message of a throttled request', () => {
    const throttled = Object.assign(new Error('Please wait 5 seconds'), {
      response: { status: 429, data: { error: 'rate limit exceeded' } },
    })
    expect(serverErrorText(throttled)).toBe('Please wait 5 seconds')
  })
})

describe('withServerReason', () => {
  it('adds the reason to the summary only when there is one', () => {
    expect(withServerReason('Could not delete', refusal('in use'))).toBe('Could not delete: in use')
    expect(withServerReason('Could not delete', new Error('Network Error'))).toBe('Could not delete')
  })
})
