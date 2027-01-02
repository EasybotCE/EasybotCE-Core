// @vitest-environment jsdom
import { afterEach, beforeEach, test, vi, expect } from 'vitest'
import { render, screen, cleanup, fireEvent, waitFor, act } from '@testing-library/react'
import { App } from 'antd'
import Logs from './Logs'

const log = {
  id: 'log-1',
  level: 'info',
  source: 'bridge',
  message: 'hello needle world',
  requestId: 'req-1',
  time: '2026-12-31T10:00:00Z',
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
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

test('logs filter by keyword, highlight matches and offer quick time ranges and auto refresh', async () => {
  const fetcher = mock({ logs: { items: [log], total: 1, limit: 30, offset: 0 } })
  render(
    <App>
      <Logs servers={{ data: [], reload: vi.fn() }} />
    </App>,
  )
  expect(await screen.findByText('hello needle world')).toBeTruthy()
  expect(screen.getByRole('button', { name: /最近 15 分钟|Last 15 minutes/ })).toBeTruthy()
  expect(screen.getByRole('button', { name: /最近 1 小时|Last hour/ })).toBeTruthy()

  // 关键词提交后进入查询串，并在正文中高亮。
  const keyword = screen.getByLabelText(/关键词|Keyword/)
  fireEvent.change(keyword, { target: { value: 'needle' } })
  fireEvent.click(screen.getByRole('button', { name: /查询|Search/ }))
  await waitFor(() => expect(fetcher.mock.calls.some(([url]) => String(url).includes('q=needle'))).toBe(true))
  const mark = await screen.findByText('needle', { selector: 'mark' })
  expect(mark).toBeTruthy()

  // 快捷范围写入 from/to 并立即查询。
  fireEvent.click(screen.getByRole('button', { name: /最近 1 小时|Last hour/ }))
  await waitFor(() =>
    expect(fetcher.mock.calls.some(([url]) => String(url).includes('from=') && String(url).includes('to='))).toBe(true),
  )

  // 开启自动刷新会以 5 秒间隔进入轮询状态（切换时立即重新加载一次）。
  const before = fetcher.mock.calls.length
  fireEvent.click(screen.getByLabelText(/自动刷新|Auto refresh/))
  await waitFor(() => expect(fetcher.mock.calls.length).toBeGreaterThan(before))

  // 导出按钮调用后端 /logs/export 并触发浏览器下载。
  const createObjectURL = vi.fn(() => 'blob:mock')
  Object.defineProperty(URL, 'createObjectURL', { value: createObjectURL, configurable: true })
  Object.defineProperty(URL, 'revokeObjectURL', { value: vi.fn(), configurable: true })
  const anchorClick = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
  fireEvent.click(screen.getByRole('button', { name: /导出 CSV|Export CSV/ }))
  await waitFor(() => expect(fetcher.mock.calls.some(([url]) => String(url).includes('/api/v1/logs/export?'))).toBe(true))
  expect(createObjectURL).toHaveBeenCalled()
  expect(anchorClick).toHaveBeenCalled()
  anchorClick.mockRestore()
}, 15000)

test('logs save filter presets and render live SSE rows', async () => {
  mock({ logs: { items: [log], total: 1, limit: 30, offset: 0 } })
  class FakeEventSource {
    static instances: FakeEventSource[] = []
    url: string
    onmessage: ((event: { data: string }) => void) | null = null
    close = vi.fn()
    constructor(url: string) {
      this.url = url
      FakeEventSource.instances.push(this)
    }
  }
  vi.stubGlobal('EventSource', FakeEventSource)
  localStorage.clear()
  render(
    <App>
      <Logs servers={{ data: [], reload: vi.fn() }} />
    </App>,
  )
  expect(await screen.findByText('hello needle world')).toBeTruthy()
  fireEvent.change(screen.getByLabelText(/关键词|Keyword/), { target: { value: 'needle' } })
  fireEvent.click(screen.getByRole('button', { name: /保存预设|Save preset/ }))
  fireEvent.change(screen.getByLabelText(/预设名称|Preset name/), { target: { value: 'errors' } })
  fireEvent.click(screen.getByRole('button', { name: /^保存$|^Save$/ }))
  await waitFor(() => expect(localStorage.getItem('easybot_log_presets')).toContain('errors'))
  fireEvent.mouseDown(screen.getByLabelText(/筛选预设|Filter preset/))
  expect(await screen.findByRole('option', { name: /errors/ })).toBeTruthy()

  fireEvent.click(screen.getByLabelText(/实时流|Live stream/))
  await waitFor(() => expect(FakeEventSource.instances.length).toBe(1))
  const stream = FakeEventSource.instances[0]
  expect(stream.url).toContain('/api/v1/logs/stream?')
  await act(async () => {
    stream.onmessage?.({
      data: JSON.stringify({ id: 'live-1', level: 'error', source: 'api', message: 'live message', requestId: 'r-live', time: '2026-12-31T10:00:00Z' }),
    })
  })
  expect(await screen.findByText('live message')).toBeTruthy()
  await act(async () => {
    stream.onmessage?.({
      data: JSON.stringify({ id: 'live-1', level: 'error', source: 'api', message: 'live message', requestId: 'r-live', time: '2026-12-31T10:00:00Z' }),
    })
  })
  expect(screen.getAllByText('live message')).toHaveLength(1)
}, 15000)
