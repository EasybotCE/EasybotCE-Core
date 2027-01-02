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

test('hosted server file panel opens a text config and saves it through the files API', async () => {
  const fetcher = vi.fn(async (url: string, init?: RequestInit) => {
    const parsed = url.replace('/api/v1/', '')
    const path = parsed.split('?')[0]
    const json = (value: unknown) => new Response(JSON.stringify(value), { headers: { 'Content-Type': 'application/json' } })
    if (init?.method === 'PUT' && path === 'managed-servers/srvM/files/content') {
      return json({ path: 'server.properties', size: 14, content: 'motd=changed\n', modifiedAt: '2026-12-31T00:00:00Z' })
    }
    if (path === 'managed-servers/srvM/files') {
      if (parsed.includes('path=config')) {
        return json({ path: 'config', entries: [] })
      }
      return json({
        path: '',
        entries: [
          { name: 'config', path: 'config', isDir: true, size: 0, modifiedAt: '2026-12-31T00:00:00Z' },
          { name: 'server.properties', path: 'server.properties', isDir: false, size: 11, modifiedAt: '2026-12-31T00:00:00Z' },
        ],
      })
    }
    if (path === 'managed-servers/srvM/files/content') {
      return json({ path: 'server.properties', size: 11, content: 'motd=hello\n', modifiedAt: '2026-12-31T00:00:00Z' })
    }
    if (path === 'managed-servers') {
      return json([{ serverId: 'srvM', mode: 'managed', state: 'stopped', directory: 'srv', core: 'paper', minecraftVersion: '1.21.4', console: [], eulaAccepted: true }])
    }
    if (path === 'managed-servers/srvM/modules/plugins') {
      return json([])
    }
    if (path === 'managed-servers/srvM/backups') {
      return json([])
    }
    if (path === 'servers/srvM/bridge') {
      return json({ connection: { state: 'offline' }, players: { summary: {} } })
    }
    return json([])
  })
  vi.stubGlobal('fetch', fetcher)
  render(
    <App>
      <ServersPage sid="srvM" servers={servers} />
    </App>,
  )
  // 点击文件打开编辑弹窗。
  fireEvent.click(await screen.findByText('server.properties'))
  const editor = (await screen.findByLabelText(/文件内容|File content/)) as HTMLTextAreaElement
  expect(editor.value).toBe('motd=hello\n')
  fireEvent.change(editor, { target: { value: 'motd=changed\n' } })
  fireEvent.click(screen.getByRole('button', { name: /^保存$|^Save$/ }))
  await waitFor(() => {
    const call = fetcher.mock.calls.find(
      ([url, init]) => String(url).endsWith('/managed-servers/srvM/files/content') && init?.method === 'PUT',
    )
    expect(call).toBeTruthy()
    expect(String(call?.[1]?.body)).toContain('"path":"server.properties"')
    expect(String(call?.[1]?.body)).toContain('motd=changed')
  })
  // 进入子目录后以 path 参数请求列表。
  fireEvent.click(screen.getByText('config'))
  await waitFor(() => expect(fetcher.mock.calls.some(([url]) => String(url).includes('/files?path=config'))).toBe(true))
  expect(await screen.findByText(/目录为空|Directory is empty/)).toBeTruthy()
}, 15000)

test.each(['failed', 'cancelled', 'missing'])('dismiss %s installation without removing files', async (state) => {
  const key = 'easybot_managed_install_job'
  localStorage.setItem(key, 'old-job')
  const fetcher = vi.fn(async (url: string, init?: RequestInit) => {
    if (init?.method !== 'GET') throw new Error('unexpected write')
    if (url.endsWith('managed-jobs/old-job')) {
      if (state === 'missing') return new Response('missing', { status: 404 })
      return Response.json({ id: 'old-job', serverId: 'srvM', state, progress: 10, stage: 'download' })
    }
    return Response.json([])
  })
  vi.stubGlobal('fetch', fetcher)
  render(<App><ServersPage servers={servers} /></App>)
  fireEvent.click(await screen.findByText(/添加服务器$|^Add server$/))
  fireEvent.click(await screen.findByText(/安装并托管|Install and manage/))
  fireEvent.click(await screen.findByText(/结束查看并新建|Start a new installation/))
  await waitFor(() => expect(localStorage.getItem(key)).toBeNull())
  expect(fetcher.mock.calls.every(([, init]) => init?.method === 'GET')).toBe(true)
})
