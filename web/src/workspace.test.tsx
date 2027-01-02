// @vitest-environment jsdom
import { afterEach, beforeEach, test, vi, expect } from 'vitest'
import { render, screen, cleanup, fireEvent, waitFor } from '@testing-library/react'
import { App } from 'antd'
import { Commands } from './ServerTools'
import ServersPage from './Servers'
import { legacyServerPath } from './serverRoutes'
import Directory from './Directory'
import Routes from './Routes'
import { BindingForm } from './Policy'
import Chats from './Chats'
import Assets, { ScopedAssets } from './Assets'
const server = { id: 'srvA', name: 'Alpha', enabled: true, detail: '{}' }
const adapter = { ...server, id: 'bot', name: 'Bot', detail: JSON.stringify({ adapterType: 'Onebot11' }) }
const servers = { data: [server], reload: vi.fn() }
const group = {
  name: 'Main',
  account: 'Bot',
  platform: 'Onebot11',
  adapterId: 'bot',
  peerType: 'group',
  peerId: '100',
  serverIds: ['srvA'],
}
function mock(data: Record<string, unknown>) {
  const fetcher = vi.fn(async (url: string) => {
    const path = url.replace('/api/v1/', '')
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
  history.replaceState(null, '', '/#/')
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})
test('the overview links to standalone pages and settings do not load the console or poll instances', async () => {
  const requests = mock({
    'servers/srvA/bridge': { connection: { state: 'offline' }, players: { summary: {} } },
  })
  const view = render(<ServersPage sid="srvA" servers={servers} />)
  expect(screen.getByRole('log')).toBeTruthy()
  expect(screen.getAllByRole('heading', { level: 3 })).toHaveLength(3)
  const links = screen.getAllByRole('link').map((link) => link.getAttribute('href'))
  for (const page of ['players', 'bindings', 'lists', 'plugins', 'templates', 'commands', 'links', 'token', 'settings']) {
    expect(links).toContain('/servers/srvA/' + page)
  }
  expect(screen.queryByRole('tablist')).toBeNull()
  view.unmount()
  requests.mockClear()
  render(<ServersPage sid="srvA" servers={servers} section="settings" />)
  expect(screen.getByDisplayValue('Alpha')).toBeTruthy()
  expect(screen.queryByRole('log')).toBeNull()
  expect(screen.queryByRole('link', { name: /Players|玩家/ })).toBeNull()
  expect(screen.getByRole('link', { name: 'Alpha' }).getAttribute('href')).toBe('/servers/srvA/overview')
  expect(requests).not.toHaveBeenCalled()
})
test('old server bookmarks keep their target and player filters survive a direct page load', async () => {
  const target = legacyServerPath('#/servers/srvA/players?q=Alex%20J')
  expect(target).toBe('/servers/srvA/players?q=Alex%20J')
  history.replaceState(null, '', target)
  const requests = mock({
    'servers/srvA/bridge': { connection: { state: 'offline' }, players: { summary: {} } },
    'directory/players': { items: [], total: 0 },
  })
  render(<ServersPage sid="srvA" section="players" servers={servers} />)
  const search = await screen.findByDisplayValue('Alex J')
  expect(requests.mock.calls.some(([url]) => url === '/api/v1/directory/players?q=Alex+J&serverId=srvA')).toBe(true)
  fireEvent.change(search, { target: { value: 'Steve' } })
  expect(location.pathname + location.search + location.hash).toBe('/servers/srvA/players?q=Steve')
})
test.each(['players', 'people'] as const)(
  'bindings in %s point to the owning server and the precise binding',
  async (kind) => {
    mock({
      [kind === 'people' ? 'directory/accounts' : 'directory/players']: {
        items: [
          {
            key: 'b1',
            servers: { srvA: true },
            online: {},
            identity: kind === 'people' ? '123' : 'alex',
            bindings: [
              { id: 'b1', serverId: 'srvA', platformType: 'qq', accountId: '123', playerUuid: 'alex' },
            ],
          },
        ],
        total: 1,
      },
    })
    render(<Directory kind={kind} servers={servers} />)
    const target = await screen.findByRole('link')
    expect(target.getAttribute('href')).toBe('/servers/srvA/bindings?focus=b1')
    expect(target.closest('tr')?.textContent).toContain('Alpha')
    expect(target.textContent).toContain(kind === 'people' ? 'alex' : '123')
    fireEvent.click(screen.getByRole('button', { name: /Details|详情/ }))
    expect((await screen.findByRole('link', { name: /Manage|前往管理/ })).getAttribute('href')).toBe(
      target.getAttribute('href'),
    )
  },
)
test('each binding stays aligned with its own server, even when the two lists have different order', async () => {
  mock({
    'directory/accounts': {
      total: 1,
      items: [
        {
          key: 'qq/1',
          identity: '1',
          servers: { srvA: true, srvB: true },
          online: {},
          bindings: [
            { id: 'b2', serverId: 'srvB', playerName: 'Steve' },
            { id: 'b1', serverId: 'srvA', playerName: 'Alex' },
          ],
        },
      ],
    },
  })
  render(<Directory kind="people" servers={servers} />)
  expect((await screen.findByRole('link', { name: 'Steve' })).closest('tr')?.textContent).toContain('srvB')
  expect(screen.getByRole('link', { name: 'Alex' }).closest('tr')?.textContent).toContain('Alpha')
  expect(screen.getAllByRole('button', { name: /Details|详情/ })).toHaveLength(1)
})
test('changing binding policy writes only to the current server', async () => {
  const f = mock({
    'servers/srvA/bindings/settings': {
      requireBinding: false,
      maxPlayersPerAccount: 2,
      lifetimeSeconds: 300,
      maxAttempts: 5,
    },
  })
  render(
    <App>
      <BindingForm path="servers/srvA/bindings/settings" />
    </App>,
  )
  fireEvent.click(await screen.findByText(/Defaults|恢复默认值/))
  fireEvent.click(screen.getByRole('button', { name: /^Save$/ }))
  await waitFor(() =>
    expect(f).toHaveBeenCalledWith(
      '/api/v1/servers/srvA/bindings/settings',
      expect.objectContaining({ method: 'PUT', body: expect.stringContaining('"lifetimeSeconds":300') }),
    ),
  )
})
test('binding policy controls stay disabled while save is pending', async () => {
  let finish!: (response: Response) => void
  const fetcher = vi.fn((_url: string, init?: RequestInit) => {
    if (init?.method === 'PUT') {
      return new Promise<Response>((resolve) => {
        finish = resolve
      })
    }
    return Promise.resolve(
      new Response(
        JSON.stringify({ requireBinding: false, maxPlayersPerAccount: 2, lifetimeSeconds: 300, maxAttempts: 5 }),
        { headers: { 'Content-Type': 'application/json' } },
      ),
    )
  })
  vi.stubGlobal('fetch', fetcher)
  render(
    <App>
      <BindingForm path="servers/srvA/bindings/settings" />
    </App>,
  )
  fireEvent.click(await screen.findByText(/Defaults|恢复默认值/))
  fireEvent.click(screen.getByRole('button', { name: /^Save$/ }))
  await waitFor(() => expect(fetcher).toHaveBeenCalledWith(
    '/api/v1/servers/srvA/bindings/settings',
    expect.objectContaining({ method: 'PUT' }),
  ))
  expect(screen.getByRole('button', { name: /Defaults|恢复默认值/ }).hasAttribute('disabled')).toBe(true)
  expect(screen.getByRole('button', { name: /Discard changes|撤销修改/ }).hasAttribute('disabled')).toBe(true)
  finish(new Response('{}', { headers: { 'Content-Type': 'application/json' } }))
})
test('binding policy keeps its draft after a failed save', async () => {
  const fetcher = vi.fn((_url: string, init?: RequestInit) =>
    Promise.resolve(
      init?.method === 'PUT'
        ? new Response('{"message":"save failed"}', { status: 500, headers: { 'Content-Type': 'application/json' } })
        : new Response(
            JSON.stringify({ requireBinding: false, maxPlayersPerAccount: 2, lifetimeSeconds: 300, maxAttempts: 5 }),
            { headers: { 'Content-Type': 'application/json' } },
          ),
    ),
  )
  vi.stubGlobal('fetch', fetcher)
  render(
    <App>
      <BindingForm path="servers/srvA/bindings/settings" />
    </App>,
  )
  fireEvent.click(await screen.findByText(/Defaults|恢复默认值/))
  fireEvent.click(screen.getByText(/Save|保存/))
  await waitFor(() => expect(fetcher).toHaveBeenCalledWith(
    '/api/v1/servers/srvA/bindings/settings',
    expect.objectContaining({ method: 'PUT' }),
  ))
  await screen.findByText(/save failed/)
  expect(screen.getByRole('button', { name: /Defaults|恢复默认值/ }).hasAttribute('disabled')).toBe(false)
  expect(screen.getByRole('button', { name: /Save|保存/ }).hasAttribute('disabled')).toBe(false)
})
test('a second binding save uses the first PUT response while its refresh is pending', async () => {
  let gets = 0
  const writes: Record<string, unknown>[] = []
  const fetcher = vi.fn((_: string, init?: RequestInit) => {
    if (init?.method === 'PUT') {
      const saved = JSON.parse(String(init.body)) as Record<string, unknown>
      writes.push(saved)
      return Promise.resolve(new Response(JSON.stringify(saved), { headers: { 'Content-Type': 'application/json' } }))
    }
    gets++
    if (gets > 1) return new Promise<Response>(() => {})
    return Promise.resolve(
      new Response(
        JSON.stringify({ requireBinding: false, maxPlayersPerAccount: 2, lifetimeSeconds: 300, maxAttempts: 5 }),
        { headers: { 'Content-Type': 'application/json' } },
      ),
    )
  })
  vi.stubGlobal('fetch', fetcher)
  render(
    <App>
      <BindingForm path="servers/srvA/bindings/settings" />
    </App>,
  )
  await screen.findAllByRole('spinbutton')
  const inputFor = (index: number) => screen.getAllByRole('spinbutton')[index]
  const edit = (index: number, value: string) => {
    const input = inputFor(index)
    fireEvent.change(input, { target: { value } })
    fireEvent.keyDown(input, { key: 'Enter', code: 'Enter' })
  }

  edit(0, '4')
  fireEvent.click(screen.getByRole('button', { name: /^Save$/ }))
  await waitFor(() => expect(writes).toHaveLength(1))
  await waitFor(() => expect(gets).toBe(2))

  edit(1, '10')
  fireEvent.click(screen.getByRole('button', { name: /^Save$/ }))
  await waitFor(() => expect(writes).toHaveLength(2))
  expect(writes[1]).toMatchObject({ maxPlayersPerAccount: 4, lifetimeSeconds: 600 })
}, 15000)
test('chat relay renders the correct server and chat endpoints', async () => {
  mock({
    chats: [group],
    'routes/topology': {revision:0, policy:{}, routes: [
      {
        type:'message',enabled:true,id: 'relay',
        serverId: 'srvA',
        adapterId: 'bot',
        groupId: '100',
        state: 'offline',
        direction: 'social2mc',
      },
    ]},
  })
  // jsdom does not implement SVG text measurement used for edge labels.
  Object.defineProperty(SVGElement.prototype,'getBBox',{configurable:true,value:()=>new DOMRect(0,0,60,16)})
  history.replaceState(null,'','/#/routes?view=messages')
  const { container } = render(<Routes servers={servers} />)
  await screen.findByText(/Alpha ← Main/)
  expect(container.querySelector('[marker-start]')).toBeTruthy()
  expect(container.querySelector('[marker-end]')).toBeNull()
})
test('protected members cannot be selected and preview makes no removal request', async () => {
  history.replaceState(null, '', '#/groups/bot/group/100')
  const base = 'chats/bot/100/'
  const f = mock({
    chats: [group],
    [base + 'policy']: { rule: { op: 'any', servers: ['srvA'] }, version: 'a', graceHours: 0 },
    [base + 'preview']: {
      token: 'test',
      canRemove: true,
      items: [
        { id: '1', name: 'Owner', reason: 'protected', candidate: false, bound: {} },
        { id: '2', name: 'Alex', reason: 'candidate', candidate: true, bound: {} },
      ],
    },
  })
  render(
    <App>
      <Chats list={[adapter]} servers={servers} />
    </App>,
  )
  fireEvent.click(await screen.findByText(/Member cleanup|未绑定成员清理/))
  fireEvent.click(await screen.findByText(/Preview cleanup|生成清理预览/))
  const checks = await screen.findAllByRole('checkbox')
  expect(checks.map((c) => c.hasAttribute('disabled'))).toEqual([true, false])
  expect(f.mock.calls.some(([path]) => path.endsWith('/execute'))).toBe(false)
})

test('edited legacy command leaves the pending list and appears disabled on the target', async () => {
  const legacy = {
    id: 'old',
    name: 'Ping',
    detail: '{"keyword":"ping","reply":"pong"}',
    reason: 'match required',
  }
  let assigned: { detail: string; serverId: string } | undefined
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    if (url === '/api/v1/commands/unassigned/old/assign' && init?.method === 'POST') {
      assigned = JSON.parse(String(init.body))
    }
    let data: unknown = []
    if (url.startsWith('/api/v1/commands/unassigned?')) data = assigned ? [] : [legacy]
    if (url === '/api/v1/servers/a%20b/commands' && assigned)
      data = [{ ...legacy, ...assigned, enabled: false }]
    return new Response(JSON.stringify(data))
  })
  render(
    <App>
      <Commands base="servers/a%20b/" />
    </App>,
  )
  fireEvent.click(await screen.findByText(/Review and assign|查看并迁入/))
  expect(((await screen.findByDisplayValue(legacy.detail)) as HTMLTextAreaElement).readOnly).toBe(true)
  const editor = screen.getByLabelText(/Configuration to assign|迁入配置/)
  const draft = JSON.parse((editor as HTMLTextAreaElement).value)
  expect(draft).toEqual(JSON.parse(legacy.detail))
  const detail = JSON.stringify({ ...draft, reply: 'updated', match: 'exact', permission: 'owner', perMinute: 5 })
  fireEvent.change(editor, { target: { value: detail } })
  fireEvent.click(screen.getByText(/Assign disabled|确认迁入并停用/))
  const tag = await screen.findByText(/Disabled|停用/)
  expect(tag.closest('.line')?.textContent).toContain('Ping')
  expect(assigned).toEqual({ detail, serverId: 'a b' })
  expect(screen.queryByText(/Review and assign|查看并迁入/)).toBeNull()
}, 15000)

test('server plugin logs request only the active server', async () => {
  const fetcher = mock({
    plugins: [{ id: 'demo', name: 'Demo' }],
    'plugins/demo/logs': [{ scope: 'server', serverId: 'srvA', message: 'started' }],
  })
  render(<App><ScopedAssets server={server} plugins /></App>)
  fireEvent.click(await screen.findByRole('button', { name: /Logs|日\s*志/ }))
  expect(await screen.findByText('started')).toBeTruthy()
  expect(fetcher.mock.calls.filter(([url]) => url.includes('/logs'))).toEqual([
    ['/api/v1/plugins/demo/logs?serverId=srvA', expect.anything()],
  ])
})

test('installation log scope excludes server events', async () => {
  const resource = { id: 'demo', name: 'Demo' }
  const fetcher = mock({
    plugins: [resource],
    'plugins/demo': resource,
    'plugins/demo/logs': [
      { scope: 'server', serverId: 'srvA', message: 'started' },
      { scope: 'install', message: 'install failed' },
    ],
    'plugins/demo/logs?scope=install': [{ scope: 'install', message: 'install failed' }],
    'plugins/demo/logs?scope=server': [{ scope: 'server', serverId: 'srvA', message: 'instance only' }],
  })
  render(<App><Assets servers={servers} plugins /></App>)
  fireEvent.click(await screen.findByRole('button', { name: /Details|详\s*情/ }))
  expect(await screen.findByText('started')).toBeTruthy()
  fireEvent.mouseDown(screen.getByLabelText(/Log scope|日志范围/))
  const options = await screen.findAllByText(/Installation logs|安装日志/)
  fireEvent.click(options.find((o) => o.closest('.ant-select-item'))!)
  await waitFor(() => expect(screen.queryByText('started')).toBeNull())
  expect(await screen.findByText('install failed')).toBeTruthy()
  expect(fetcher.mock.calls.some(([url]) => url === '/api/v1/plugins/demo/logs?scope=install')).toBe(true)
  fireEvent.mouseDown(screen.getByLabelText(/Log scope|日志范围/))
  const instances = await screen.findAllByText(/All server instances|全部服务器实例/)
  fireEvent.click(instances.find((o) => o.closest('.ant-select-item'))!)
  const row = await screen.findByText('instance only')
  expect(screen.queryByText('install failed')).toBeNull()
  expect(row.textContent).toContain('Alpha')
})
