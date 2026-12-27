import { describe, expect, it } from 'vitest'

import { filledCredentials } from '../filledCredentials'

describe('filledCredentials', () => {
  it('drops blank values and keeps the rest as typed', () => {
    expect(filledCredentials({ api_token: '', port: '53', note: ' ' })).toEqual({ port: '53', note: ' ' })
    expect(filledCredentials({ api_token: '' })).toEqual({})
  })
})
