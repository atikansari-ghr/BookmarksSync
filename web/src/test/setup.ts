import '@testing-library/jest-dom/vitest'
import { afterEach, beforeEach, expect, vi } from 'vitest'
import { cleanup } from '@testing-library/react'
import { REMEMBERED_KEY, REMEMBER_INTENT_KEY } from '../remembered'
import { viewCache } from '../viewCache'

// The UI must never put anything (least of all auth secrets) into browser storage. The
// only exception is the opt-in remembered-account picker (spec §6): its display list in
// localStorage and its one-flag intent in sessionStorage. Those two keys are backed by
// an in-memory map per test; any other key fails the test.
const allowed = new Set([REMEMBERED_KEY, REMEMBER_INTENT_KEY])
let storageCalls: string[] = []
export const memoryStorage = new Map<string, string>()

beforeEach(() => {
  // Each test is a fresh page: no saved views from an earlier test.
  viewCache.bind('')
  storageCalls = []
  memoryStorage.clear()
  vi.spyOn(Storage.prototype, 'getItem').mockImplementation(function (this: Storage, key: string) {
    if (allowed.has(key)) return memoryStorage.get(scope(this, key)) ?? null
    storageCalls.push(`getItem(${key})`)
    return null
  })
  vi.spyOn(Storage.prototype, 'setItem').mockImplementation(function (this: Storage, key: string, value: string) {
    if (allowed.has(key)) memoryStorage.set(scope(this, key), String(value))
    else storageCalls.push(`setItem(${key},${value})`)
  })
  vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(function (this: Storage, key: string) {
    if (allowed.has(key)) memoryStorage.delete(scope(this, key))
    else storageCalls.push(`removeItem(${key})`)
  })
  for (const method of ['clear', 'key'] as const) {
    vi.spyOn(Storage.prototype, method).mockImplementation(function (this: Storage, ...args: unknown[]) {
      storageCalls.push(`${method}(${args.map(String).join(',')})`)
      return null as never
    })
  }
})

/** Keys are kept per storage area: "local:<key>" or "session:<key>". */
function scope(area: Storage, key: string) {
  return `${area === window.sessionStorage ? 'session' : 'local'}:${key}`
}

afterEach(() => {
  cleanup()
  expect(storageCalls, 'browser storage must not be used').toEqual([])
})
