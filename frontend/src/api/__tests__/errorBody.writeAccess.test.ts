import { describe, it, expect } from 'vitest'

import { writeAccessErrorMessage } from '../errorBody'

import type { AxiosError } from 'axios'
import type { TFunction } from 'i18next'

const t = ((key: string) => `translated:${key}`) as unknown as TFunction

function axiosError(data: unknown): AxiosError {
  const err = new Error('request failed') as AxiosError
  err.isAxiosError = true
  err.response = { data, status: 400, statusText: 'Bad Request', headers: {}, config: {} } as AxiosError['response']
  return err
}

describe('writeAccessErrorMessage', () => {
  it('maps orthrus_write_rate_invalid to its translated text', () => {
    expect(writeAccessErrorMessage(axiosError({ error_code: 'orthrus_write_rate_invalid', error: 'x' }), t)).toBe(
      'translated:hecate.writeMode.rateServerInvalid',
    )
  })

  it("shows the server's own error text for other refusals", () => {
    expect(writeAccessErrorMessage(axiosError({ error: 'Agent not found' }), t)).toBe('Agent not found')
  })

  it('falls back to the generic save text when the refusal has no usable message', () => {
    expect(writeAccessErrorMessage(axiosError({ error: '' }), t)).toBe('translated:hecate.writeMode.saveError')
    expect(writeAccessErrorMessage(axiosError({ error: 42 }), t)).toBe('translated:hecate.writeMode.saveError')
  })

  it('falls back to the generic save text for non-axios errors', () => {
    expect(writeAccessErrorMessage(new Error('boom'), t)).toBe('translated:hecate.writeMode.saveError')
  })
})
