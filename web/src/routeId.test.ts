import { afterEach, expect, test, vi } from 'vitest'
import { newRouteId } from './routeId'

afterEach(() => { vi.unstubAllGlobals() })

test('route drafts on LAN HTTP have a valid v4 UUID without randomUUID', () => {
  vi.stubGlobal('crypto', { getRandomValues: (bytes: Uint8Array) => bytes.fill(255) })
  expect(newRouteId()).toBe('ffffffff-ffff-4fff-bfff-ffffffffffff')
})

test('prefer native randomUUID when available', () => {
  const id = '30be0875-f8f4-4b5a-b90d-57fef33aedda'
  vi.stubGlobal('crypto', { randomUUID: () => id })
  expect(newRouteId()).toBe(id)
})
