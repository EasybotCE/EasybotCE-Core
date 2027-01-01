// @vitest-environment jsdom
import { afterEach, beforeEach, test, vi, expect } from 'vitest'
import { render, screen, cleanup, fireEvent, waitFor } from '@testing-library/react'
import { App } from 'antd'
import ServersPage from './Servers'

const server = {
  id: 'srvM',
  name: 'Hosted',
  enabled: true,
  detail: JSON.stringify({ mode: 'managed', directory: 'srv', core: 'paper' }),
}
const servers = { data: [server], reload: vi.fn() }

function mock(data: Record<string, unknown>) {
  const fetcher = vi.fn(async (url: string, init?: RequestInit) => {
    const path = url.replace('/api/v1/', '')
    if (init?.method === 'PUT' || init?.method === 'DELETE') {
      return new Response('{}', { headers: { 'Content-Type': 'application/json' } })
    }
    return new Response(JSON.stringify(data[path] ?? data[path.split('?')[0]] ?? []), {
      headers: { 'Content-Type': 'application/json' },
    })
  })
  vi.stubGlobal('fetch', fetcher)
  return fetcher
}

beforeEach(() => {
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe = vi.fn()
      unobserve = vi.fn()
      disconnect = vi.fn()
    },
  )
  vi.stubGlobal('matchMedia', () => ({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    addListener: vi.fn(),
    removeListener: vi.fn(),
  }))
  history.replaceState(null, '', '/servers/srvM/overview')
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

test('hosted server overview lists plugins and toggles enable state through the managed modules API', async () => {
  const fetcher = mock({
    'managed-servers': [
      { serverId: 'srvM', mode: 'managed', state: 'stopped', directory: 'srv', core: 'paper', minecraftVersion: '1.21.4', console: [], eulaAccepted: true },
    ],
    'managed-servers/srvM/backups?details=1': [],
    'managed-servers/srvM/modules/plugins': [
      { name: 'Demo-1.0.jar', directory: 'plugins', enabled: true, size: 2048, modifiedAt: '2026-12-31T00:00:00Z' },
      { name: 'Old-1.0.jar.disabled', directory: 'plugins', enabled: false, size: 1024, modifiedAt: '2026-12-31T00:00:00Z' },
    ],
    'managed-servers/srvM/modules/mods': [],
    'managed-servers/srvM/files': { path: '', entries: [] },
    'servers/srvM/bridge': { connection: { state: 'offline' }, players: { summary: {} } },
  })
  render(
    <App>
      <ServersPage sid="srvM" servers={servers} />
    </App>,
  )
  expect(await screen.findByText('Demo-1.0.jar')).toBeTruthy()
  expect(screen.getByText('Old-1.0.jar.disabled')).toBeTruthy()
  expect(screen.getByRole('heading', { name: /插件与模组|Plugins and mods/ })).toBeTruthy()
  expect(fetcher.mock.calls.some(([url]) => String(url).endsWith('/managed-servers/srvM/modules/plugins'))).toBe(true)

  // 对启用中的插件点击“禁用”，应以 PUT 请求写入 enabled=false。
  const disable = screen.getAllByRole('button', { name: /^(禁用|Disable)$/ })[0]
  fireEvent.click(disable)
  await waitFor(() => {
    const call = fetcher.mock.calls.find(
      ([url, init]) => String(url).endsWith('/managed-servers/srvM/modules/plugins/Demo-1.0.jar/enabled') && init?.method === 'PUT',
    )
    expect(call).toBeTruthy()
    expect(String(call?.[1]?.body)).toContain('"enabled":false')
  })

  // 切换到 mods 目录后按新路径加载。
  fireEvent.mouseDown(screen.getByLabelText(/插件目录类型|Plugin directory/))
  const mods = await screen.findAllByText(/模组 \(mods\)|Mods \(mods\)/)
  fireEvent.click(mods.find((o) => o.closest('.ant-select-item'))!)
  expect(await screen.findByText(/目录为空，尚无插件或模组|No plugins or mods in this directory/)).toBeTruthy()
  expect(fetcher.mock.calls.some(([url]) => String(url).endsWith('/managed-servers/srvM/modules/mods'))).toBe(true)
}, 15000)
