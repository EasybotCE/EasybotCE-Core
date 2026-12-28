// @vitest-environment jsdom
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { App } from 'antd'
import { Commands } from './ServerTools'
import Roles from './Roles'
import { pretty, type Server } from './common'

vi.setConfig({ testTimeout: 30000 })

const account = { id: 'bot', name: 'Robot', enabled: true, detail: '{"adapterType":"Onebot11"}' }
const command = {
  id: 'test',
  name: 'Greeting',
  enabled: true,
  detail: pretty({
    keyword: 'hello',
    match: 'exact',
    permission: 'all',
    perMinute: 30,
    reply: '%player_name%',
  }),
}
const role = {
  id: 'role',
  name: 'Members',
  enabled: true,
  detail: pretty({ members: [{ adapterId: 'bot', platform: 'qq', userId: '123' }] }),
}
function mock(
  records: Record<string, unknown> = {},
  write?: (url: string, init: RequestInit) => Response | Promise<Response>,
) {
  const fetcher = vi.fn(async (url: string, init?: RequestInit) => {
    if (init?.method && init.method !== 'GET' && write) return write(url, init)
    const key = url.replace('/api/v1/', '').split('?')[0]
    return new Response(
      JSON.stringify(
        {
          'adapter/list': [account],
          'servers/srv/commands': [],
          'servers/srv/records/command-identities': [],
          ...records,
        }[key] ?? [],
      ),
      { headers: { 'Content-Type': 'application/json' } },
    )
  })
  vi.stubGlobal('fetch', fetcher)
  return fetcher
}
beforeEach(() => {
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  )
  vi.stubGlobal('matchMedia', () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
  }))
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})
const saveButton = () => screen.getByRole('button', { name: /^保\s*存$|^Save$/ })
function setup(roles = false) {
  return render(<App>{roles ? <Roles base="servers/srv/" /> : <Commands base="servers/srv/" />}</App>)
}

test('command mode and PAPI are explicit, saving posts the actual action and permissions', async () => {
  let saved: Server | undefined
  const requests = mock({}, (url, init) => {
    const body = JSON.parse(String(init.body))
    if (url.endsWith('/validate')) return new Response('{}')
    saved = { ...body, id: 'new' }
    return new Response(JSON.stringify(saved))
  })
  setup()
  fireEvent.click(screen.getByRole('button', { name: /新建命令|New command/ }))
  fireEvent.change(screen.getByLabelText(/^名称$|^Name$/), { target: { value: 'Online' } })
  fireEvent.change(screen.getByLabelText(/^关键词$|^Keyword$/), { target: { value: 'online' } })
  fireEvent.change(screen.getByLabelText(/回复文本|Reply text/), {
    target: { value: 'Online %server_online%' },
  })
  const toggle = screen.getByRole('switch', { name: /PAPI 解析|Resolve PAPI/ })
  expect(toggle.getAttribute('aria-checked')).toBe('false')
  fireEvent.click(screen.getByRole('radio', { name: /^指令$|^Command$/ }))
  expect((saveButton() as HTMLButtonElement).disabled).toBe(true)
  expect(screen.getByText(/群聊命令暂不能执行游戏指令|Chat commands cannot execute/)).toBeTruthy()
  fireEvent.click(screen.getByRole('radio', { name: 'PAPI' }))
  expect((saveButton() as HTMLButtonElement).disabled).toBe(false)
  expect(screen.getByRole('switch', { name: /PAPI 解析|Resolve PAPI/ }).getAttribute('aria-checked')).toBe(
    'true',
  )
  fireEvent.click(screen.getByRole('radio', { name: /^绑定$|^Bound$/ }))
  expect(screen.getByText(/发送时由本服 Bridge|Bridge and PlaceholderAPI resolve/)).toBeTruthy()
  fireEvent.click(saveButton())
  await waitFor(() => expect(saved?.name).toBe('Online'))
  expect(JSON.parse(saved!.detail)).toMatchObject({
    permission: 'all',
    requireBinding: true,
    action: { type: 'papi', papiPlayer: 'auto' },
    reply: 'Online %server_online%',
  })
  expect(requests.mock.calls.filter(([, init]) => init?.method === 'POST').map(([url]) => url)).toEqual([
    '/api/v1/servers/srv/commands/validate',
    '/api/v1/servers/srv/commands',
  ])
}, 15000)

test('editing a legacy text command never enables PAPI implicitly', async () => {
  let saved: Server | undefined
  mock({ 'servers/srv/commands': [command] }, (url, init) => {
    if (!url.endsWith('/validate')) saved = { ...JSON.parse(String(init.body)), id: 'test' }
    return new Response('{}')
  })
  setup()
  fireEvent.click(await screen.findByRole('button', { name: /编\s*辑|Edit/ }))
  expect(screen.getByRole('switch', { name: /PAPI 解析|Resolve PAPI/ }).getAttribute('aria-checked')).toBe(
    'false',
  )
  await waitFor(() =>
    expect((screen.getByRole('radio', { name: /^文本$|^Text$/ }) as HTMLInputElement).checked).toBe(true),
  )
  fireEvent.click(saveButton())
  await waitFor(() => expect(saved).toBeTruthy())
  expect(JSON.parse(saved!.detail).action).toBeUndefined()
  expect(JSON.parse(saved!.detail).reply).toBe('%player_name%')
})

test('role rule editor creates a nested group using the server-owned endpoint', async () => {
  let saved: Server | undefined
  mock({}, (_url, init) => {
    saved = { ...JSON.parse(String(init.body)), id: 'new-role' }
    return new Response(JSON.stringify(saved))
  })
  setup(true)
  fireEvent.change(await screen.findByLabelText(/角色名称|Role name/), { target: { value: 'Nested' } })
  fireEvent.click(screen.getByRole('button', { name: /账号|Account/ }))
  fireEvent.click(await screen.findByRole('menuitem', { name: /逻辑组|Logic group/ }))
  expect(screen.getAllByLabelText(/逻辑模式|Match mode/)).toHaveLength(2)
  fireEvent.change(screen.getByLabelText(/^用户 ID$|^User ID$/), { target: { value: '123' } })
  fireEvent.mouseDown(screen.getByLabelText(/适配器账号|Adapter account/))
  fireEvent.click(await screen.findByText('Robot · qq'))
  fireEvent.click(saveButton())
  await waitFor(() => expect(saved?.name).toBe('Nested'))
  expect(JSON.parse(saved!.detail)).toEqual({
    rule: {
      type: 'all',
      children: [
        { type: 'all', children: [{ type: 'member', userId: '123', adapterId: 'bot', platform: 'qq' }] },
      ],
    },
  })
  expect(screen.queryByText(/未保存|Unsaved/)).toBeNull()
}, 15000)

test('legacy role rename preserves its original rules, failure keeps the draft and discard restores it', async () => {
  let body: { name: string; detail: string } | undefined
  mock({ 'servers/srv/records/command-identities': [role] }, (_url, init) => {
    body = JSON.parse(String(init.body))
    return new Response(JSON.stringify({ message: 'save rejected' }), { status: 400 })
  })
  setup(true)
  const name = await screen.findByLabelText(/角色名称|Role name/)
  expect((screen.getByLabelText(/^用户 ID$|^User ID$/) as HTMLInputElement).value).toBe('123')
  fireEvent.change(name, { target: { value: 'Renamed' } })
  fireEvent.click(saveButton())
  await screen.findByText('save rejected (400)')
  expect(body).toEqual({ name: 'Renamed', enabled: true, detail: role.detail })
  expect((name as HTMLInputElement).value).toBe('Renamed')
  expect(screen.getByText(/未保存|Unsaved/)).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: /撤\s*销|Discard/ }))
  expect((name as HTMLInputElement).value).toBe('Members')
  expect(screen.queryByText(/未保存|Unsaved/)).toBeNull()
}, 15000)

test('visual edits to a legacy flat role preserve OR membership semantics', async () => {
  let detail = ''
  mock({ 'servers/srv/records/command-identities': [role] }, (_url, init) => {
    const body = JSON.parse(String(init.body))
    detail = body.detail
    return new Response(JSON.stringify({ ...role, ...body }))
  })
  setup(true)
  const member = await screen.findByLabelText(/^用户 ID$|^User ID$/)
  fireEvent.change(member, { target: { value: '456' } })
  fireEvent.click(saveButton())
  await waitFor(() => expect(detail).not.toBe(''))
  expect(JSON.parse(detail)).toEqual({ members: [{ adapterId: 'bot', platform: 'qq', userId: '456' }] })
})

test('roles have a standalone route with a link back to commands', async () => {
  mock()
  const { default: Servers } = await import('./Servers')
  render(
    <App>
      <Servers
        sid="srv"
        section="roles"
        servers={{ data: [{ ...account, id: 'srv', name: 'Server' }], reload: vi.fn() }}
      />
    </App>,
  )
  expect(await screen.findByLabelText(/角色名称|Role name/)).toBeTruthy()
  expect(screen.getByRole('link', { name: /^命令$|^Commands$/ }).getAttribute('href')).toBe(
    '/servers/srv/commands',
  )
  expect(screen.queryByRole('tablist')).toBeNull()
  expect(screen.queryByRole('log')).toBeNull()
})
