// @vitest-environment jsdom
import { afterEach, expect, test, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { Renderer } from './Assets'
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})
test('installation requires a click and reports progress, pause and retry', async () => {
  let state = 'idle'
  const methods: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init: RequestInit) => {
      if (url.endsWith('/runtime')) return Response.json({ available: false })
      expect(url).toBe('/api/v1/templates/runtime/download')
      if (init.method !== 'GET') methods.push(init.method!)
      if (init.method === 'POST') state = state === 'paused' ? 'failed' : 'downloading'
      if (init.method === 'DELETE') state = 'paused'
      return Response.json({
        state,
        total: 1024,
        bytes: state === 'idle' ? 0 : 512,
        speed: 100,
        error: state === 'failed' ? 'verification failed' : '',
      })
    }),
  )
  render(<Renderer />)
  const button = await screen.findByText(/下载 Chromium|Download Chromium/)
  expect(methods).toEqual([])
  fireEvent.click(button)
  await screen.findByText(/512 B .*1.0 KiB/)
  fireEvent.click(await screen.findByText(/Cancel|取消/))
  fireEvent.click(await screen.findByText(/Resume|继续下载/))
  await screen.findByText('verification failed')
  expect(screen.getByText(/重试|Retry/)).toBeTruthy()
  expect(methods).toEqual(['POST', 'DELETE', 'POST'])
})

test('an installed browser is probed once and never downloaded automatically', async () => {
  const fetch = vi.fn(async (url: string, init: RequestInit) => {
    expect(init.method).toBe('GET')
    return Response.json(
      url.endsWith('/runtime')
        ? { available: true, executable: 'local-chromium' }
        : { state: 'ready', total: 1024, bytes: 1024, speed: 0 },
    )
  })
  vi.stubGlobal('fetch', fetch)
  render(<Renderer />)
  await screen.findByText('local-chromium')
  expect(screen.queryByText(/下载 Chromium|Download Chromium/)).toBeNull()
  expect(fetch).toHaveBeenCalledTimes(2)
})

test('only an unavailable managed browser offers explicit repair', async () => {
  let runtimeChecks = 0
  const fetch = vi.fn(async (url: string, init: RequestInit) => {
    if (url.endsWith('/runtime')) {
      runtimeChecks++
      return Response.json({ available: false, executable: 'managed-chromium', source: 'managed', error: 'launch failed' })
    }
    if (init.method === 'POST') return Response.json({ state: 'ready', total: 1024, bytes: 1024, speed: 0 })
    return Response.json({ state: 'ready', total: 1024, bytes: 1024, speed: 0 })
  })
  vi.stubGlobal('fetch', fetch)
  render(<Renderer />)
  fireEvent.click(await screen.findByRole('button', { name: /修复托管 Chromium|Repair managed Chromium/ }))
  await waitFor(() =>
    expect(fetch).toHaveBeenCalledWith(
      '/api/v1/templates/runtime/download',
      expect.objectContaining({ method: 'POST', body: '{"repair":true}' }),
    ),
  )
  await waitFor(() => expect(runtimeChecks).toBeGreaterThan(1))
})

test('a failing configured or system browser does not offer managed repair', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) =>
      Response.json(
        url.endsWith('/runtime')
          ? { available: false, executable: 'system-chromium', source: 'system', error: 'launch failed' }
          : { state: 'idle', total: 1024, bytes: 0, speed: 0 },
      ),
    ),
  )
  render(<Renderer />)
  await screen.findByText('system-chromium')
  expect(screen.queryByRole('button', { name: /修复托管 Chromium|Repair managed Chromium/ })).toBeNull()
  expect(screen.getByText(/Check the browser path|请检查已配置的浏览器路径/)).toBeTruthy()
})
