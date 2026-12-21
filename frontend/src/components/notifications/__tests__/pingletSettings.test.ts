import { describe, it, expect } from 'vitest'

import { isPlainHttpPingletBaseUrl, isValidPingletBaseUrl } from '../pingletSettings'

describe('isValidPingletBaseUrl', () => {
  it('accepts a blank custom server URL (default server)', () => {
    expect(isValidPingletBaseUrl('')).toBe(true)
    expect(isValidPingletBaseUrl(undefined)).toBe(true)
    expect(isValidPingletBaseUrl('   ')).toBe(true)
  })

  it('accepts https URLs regardless of the private-network setting', () => {
    expect(isValidPingletBaseUrl('https://pinglet.example.com')).toBe(true)
    expect(isValidPingletBaseUrl('https://pinglet.example.com', true)).toBe(true)
    expect(isValidPingletBaseUrl('https://pinglet.example.com', false)).toBe(true)
  })

  it('rejects http URLs when the private-network setting is off (default)', () => {
    expect(isValidPingletBaseUrl('http://192.168.1.20:8080')).toBe(false)
    expect(isValidPingletBaseUrl('http://192.168.1.20:8080', false)).toBe(false)
  })

  it('accepts http URLs when the private-network setting is on', () => {
    expect(isValidPingletBaseUrl('http://192.168.1.20:8080', true)).toBe(true)
    expect(isValidPingletBaseUrl('http://pinglet:8080', true)).toBe(true)
  })

  it('rejects other schemes and unparseable values even when the setting is on', () => {
    expect(isValidPingletBaseUrl('ftp://pinglet.example.com', true)).toBe(false)
    expect(isValidPingletBaseUrl('not a url', true)).toBe(false)
    expect(isValidPingletBaseUrl('http://', true)).toBe(false)
  })
})

describe('isPlainHttpPingletBaseUrl', () => {
  it('detects a parseable http URL, ignoring surrounding whitespace', () => {
    expect(isPlainHttpPingletBaseUrl('  http://pinglet:8080 ')).toBe(true)
  })

  it('is false for https, blank and unparseable values', () => {
    expect(isPlainHttpPingletBaseUrl('https://pinglet.example.com')).toBe(false)
    expect(isPlainHttpPingletBaseUrl('')).toBe(false)
    expect(isPlainHttpPingletBaseUrl(undefined)).toBe(false)
    expect(isPlainHttpPingletBaseUrl('not a url')).toBe(false)
  })
})
