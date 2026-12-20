// @vitest-environment jsdom
import { afterEach, expect, test, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import MinecraftText from './MinecraftText'
import { Console } from './Servers'
import { api, bytes, Load, useData } from './common'

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})
function respond(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}
test('Minecraft colors, styles, resets and escaped text', () => {
  const { container } = render(
    <MinecraftText
      text={
        '§a§lGreen§n§mBoth§cRed§rPlain\n§x§1§2§3§4§5§6RGB§#FF00FFHex§r<img> §z &b&lAqua https://x/?a=b&c=d'
      }
    />,
  )
  expect(screen.getByText('Green').style.color).toBe('rgb(85, 255, 85)')
  expect(screen.getByText('Green').style.fontWeight).toBe('bold')
  expect(screen.getByText('Both').style.textDecorationLine).toBe('underline line-through')
  expect(screen.getByText('Red').style.fontWeight).toBe('')
  expect(screen.getByText('Plain').style.color).toBe('')
  expect(screen.getByText('RGB').style.color).toBe('rgb(18, 52, 86)')
  expect(screen.getByText('Hex').style.color).toBe('rgb(255, 0, 255)')
  expect(screen.getByText(/Aqua/).style.fontWeight).toBe('bold')
  expect(container.querySelector('img')).toBeNull()
  expect(container.textContent).toBe('GreenBothRedPlain\nRGBHex<img> §z Aqua https://x/?a=b&c=d')
})
test('offline console is read-only', () => {
  render(<Console base="servers/A/" online={false} />)
  expect(screen.getByRole('textbox').hasAttribute('disabled')).toBe(true)
})
test('executes a single command with a cookie, shows result and recalls history', async () => {
  const request = vi.fn().mockResolvedValue(respond({ output: '§a1/20 online' }))
  vi.stubGlobal('fetch', request)
  render(<Console base="servers/A/" online />)
  const input = screen.getByRole('textbox') as HTMLInputElement
  fireEvent.change(input, { target: { value: ' list ' } })
  fireEvent.submit(input.form!)
  expect((await screen.findByText('1/20 online')).style.color).toBe('rgb(85, 255, 85)')
  expect(request).toHaveBeenCalledWith(
    '/api/v1/servers/A/console',
    expect.objectContaining({ method: 'POST', body: '{"command":"list"}', credentials: 'same-origin' }),
  )
  fireEvent.keyDown(input, { key: 'ArrowUp' })
  expect(input.value).toBe('list')
  fireEvent.keyDown(input, { key: 'ArrowDown' })
  expect(input.value).toBe('')
  fireEvent.change(input, { target: { value: 'unsent command' } })
  fireEvent.keyDown(input, { key: 'ArrowUp' })
  expect(input.value).toBe('list')
  fireEvent.keyDown(input, { key: 'ArrowDown' })
  expect(input.value).toBe('unsent command')
  fireEvent.click(screen.getByText(/Clear|清屏/))
  expect(screen.queryByText('1/20 online')).toBeNull()
})
test('console history restores a draft and leaves it alone when history is empty', async () => {
  const request = vi.fn().mockResolvedValue(respond({ output: 'ok' }))
  vi.stubGlobal('fetch', request)
  const { unmount } = render(<Console base="servers/A/" online />)
  const input = screen.getByRole('textbox') as HTMLInputElement
  fireEvent.change(input, { target: { value: 'draft' } })
  fireEvent.keyDown(input, { key: 'ArrowUp' })
  expect(input.value).toBe('draft')
  unmount()

  render(<Console base="servers/A/" online />)
  const secondInput = screen.getByRole('textbox') as HTMLInputElement
  fireEvent.change(secondInput, { target: { value: 'first' } })
  fireEvent.submit(secondInput.form!)
  await screen.findByText('ok')
  fireEvent.change(secondInput, { target: { value: 'second' } })
  fireEvent.submit(secondInput.form!)
  await waitFor(() => expect(request).toHaveBeenCalledTimes(2))
  fireEvent.change(secondInput, { target: { value: 'current draft' } })
  fireEvent.keyDown(secondInput, { key: 'ArrowUp' })
  expect(secondInput.value).toBe('second')
  fireEvent.keyDown(secondInput, { key: 'ArrowUp' })
  expect(secondInput.value).toBe('first')
  fireEvent.keyDown(secondInput, { key: 'ArrowDown' })
  expect(secondInput.value).toBe('second')
  fireEvent.keyDown(secondInput, { key: 'ArrowDown' })
  expect(secondInput.value).toBe('current draft')
  fireEvent.submit(secondInput.form!)
  await waitFor(() => expect(request).toHaveBeenCalledTimes(3))
  fireEvent.keyDown(secondInput, { key: 'ArrowUp' })
  expect(secondInput.value).toBe('current draft')
  fireEvent.keyDown(secondInput, { key: 'ArrowDown' })
  expect(secondInput.value).toBe('')
})
test('surfaces bridge timeouts without retrying writes', async () => {
  const request = vi.fn().mockResolvedValue(respond({ message: 'Bridge timeout' }, 504))
  vi.stubGlobal('fetch', request)
  render(<Console base="servers/A/" online />)
  const input = screen.getByRole('textbox') as HTMLInputElement
  fireEvent.change(input, { target: { value: 'list' } })
  fireEvent.submit(input.form!)
  await screen.findByText(/Bridge timeout/)
  expect(request).toHaveBeenCalledTimes(1)
})
test('a late result from another server cannot overwrite the current view', async () => {
  let release!: (value: Response) => void
  const req = vi
    .fn()
    .mockImplementationOnce(
      () =>
        new Promise<Response>((resolve) => {
          release = resolve
        }),
    )
    .mockResolvedValueOnce(respond({ name: 'current' }))
  vi.stubGlobal('fetch', req)
  function Snapshot({ path }: { path: string }) {
    const q = useData<{ name: string }>(path)
    return <Load query={q}>{(s) => <div>{s.name}</div>}</Load>
  }
  const ui = render(<Snapshot path="servers/A" />)
  ui.rerender(<Snapshot path="servers/B" />)
  await screen.findByText('current')
  expect(req.mock.calls[0][1].signal.aborted).toBe(true)
  release(respond({ name: 'stale' }))
  await waitFor(() => expect(screen.queryByText('stale')).toBeNull())
})
test('only a lost management session redirects to login', async () => {
  const expire = vi.fn()
  window.addEventListener('expired', expire)
  const req = vi
    .fn()
    .mockResolvedValueOnce(respond({ message: 'platform unauthorized' }, 401))
    .mockResolvedValueOnce(respond({ authenticated: true }))
    .mockResolvedValueOnce(respond({ message: 'authentication required' }, 401))
  vi.stubGlobal('fetch', req)
  try {
    await expect(api('adapter/A/test', 'POST')).rejects.toThrow(/platform/)
    expect(expire).not.toHaveBeenCalled()
    await expect(api('servers')).rejects.toThrow(/authentication required/)
    expect(expire).toHaveBeenCalledOnce()
  } finally {
    window.removeEventListener('expired', expire)
  }
})
test('missing metrics are distinct from zero', () => {
  expect(bytes(undefined)).toBe('—')
  expect(bytes(0)).toBe('0 B')
  expect(bytes(2048)).toBe('2.0 KiB')
})
