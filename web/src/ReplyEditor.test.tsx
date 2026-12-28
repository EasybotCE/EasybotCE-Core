// @vitest-environment jsdom
import { useState } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { ReplyEditor } from './ReplyEditor'
import { byteLength, completion, example, gradient, replyVariables, stripFormat } from './replyText'

beforeEach(() => {
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  )
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

function Editor({ fallback = false }: { fallback?: boolean }) {
  const [value, set] = useState('abc')
  return <ReplyEditor value={value} change={set} fallback={fallback} />
}

function openComposer() {
  fireEvent.click(screen.getByRole('button', { name: /高级文本编辑器|Advanced text editor/ }))
  return screen.getByLabelText(/编辑回复文本|Edit reply text/) as HTMLTextAreaElement
}

test('completion replaces just the current variable and supports both prefixes', () => {
  const vars = replyVariables((zh) => zh)
  expect(completion('x%pla rest', 5, vars)?.choices[0].token).toBe('%player_name%')
  expect(completion('x%player_name%', 14, vars)).toBeUndefined()
  expect(completion('{sender}', 3, vars)).toMatchObject({ start: 0, end: 8 })
  expect(completion('{arg32', 6, vars)?.choices[0].token).toBe('{arg32}')
  expect(example('{sender} {arg1} {arg3} %server_online%', vars)).toBe('Alex Alex {arg3} %server_online%')
})

test('gradient preserves tokens, line breaks and joined emoji and measures UTF-8', () => {
  const text = '👩‍💻 {sender}\n%player_name%文'
  const result = gradient('§a' + text, [
    { color: '#112233', percent: 0 },
    { color: '#aabbcc', percent: 100 },
  ])
  expect(result.startsWith('§x§1§1§2§2§3§3👩‍💻')).toBe(true)
  expect(result.endsWith('§x§a§a§b§b§c§c文§r')).toBe(true)
  expect(result.match(/§x/g)).toHaveLength(4)
  expect(stripFormat(result)).toBe(text)
  expect(byteLength('中文😊')).toBe(10)
})

test('gradient respects additional stops, their positions and clamping outside the stops', () => {
  const result = gradient('ABCDE', [
    { color: '#0000ff', percent: 75 },
    { color: '#ff0000', percent: 25 },
    { color: '#00ff00', percent: 50 },
  ])
  expect(result).toBe('§x§f§f§0§0§0§0A§x§f§f§0§0§0§0B§x§0§0§f§f§0§0C§x§0§0§0§0§f§fD§x§0§0§0§0§f§fE§r')
})

test('keyboard completion at the caret, Escape dismissal and composition', () => {
  render(<Editor />)
  const field = screen.getByRole('textbox') as HTMLTextAreaElement
  fireEvent.change(field, { target: { value: 'a%pla bc', selectionStart: 5, selectionEnd: 5 } })
  fireEvent.keyDown(field, { key: 'ArrowDown' })
  fireEvent.keyDown(field, { key: 'Enter' })
  expect(field.value).toBe('a%player_uuid% bc')
  expect(field.selectionStart).toBe('a%player_uuid%'.length)
  fireEvent.change(field, { target: { value: '{sen' } })
  fireEvent.keyDown(field, { key: 'Escape' })
  expect(screen.queryByRole('listbox')).toBeNull()
  expect(field.value).toBe('{sen')
  fireEvent.compositionStart(field)
  fireEvent.change(field, { target: { value: '{send' } })
  expect(screen.queryByRole('listbox')).toBeNull()
  fireEvent.compositionEnd(field)
  fireEvent.keyDown(field, { key: 'Tab' })
  expect(field.value).toBe('{sender}')
})

test('advanced editing isolates the draft, formats a selection, undoes, redoes and inserts a search result', () => {
  render(<Editor />)
  const compact = screen.getByRole('textbox') as HTMLTextAreaElement
  const field = openComposer()
  fireEvent.select(field, { target: { selectionStart: 1, selectionEnd: 2 } })
  fireEvent.click(screen.getByRole('button', { name: '§a' }))
  expect(field.value).toBe('a§ab§rc')
  expect(screen.getByText('b').style.color).toBe('rgb(85, 255, 85)')
  fireEvent.keyDown(field, { key: 'z', ctrlKey: true })
  expect(field.value).toBe('abc')
  fireEvent.click(screen.getByRole('button', { name: /重做|Redo/ }))
  expect(field.value).toBe('a§ab§rc')
  expect(screen.queryByPlaceholderText(/搜索变量名|Search tokens/)).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: /插入变量|Insert variable/ }))
  fireEvent.change(screen.getByPlaceholderText(/搜索变量名|Search tokens/), {
    target: { value: 'server_online' },
  })
  fireEvent.click(screen.getByText('%server_online%'))
  expect(screen.getByText('PlaceholderAPI')).toBeTruthy()
  expect(field.value).toBe('a§ab§rc')
  fireEvent.click(screen.getByRole('button', { name: /插入到光标处|Insert at caret/ }))
  expect(field.value).toBe('a§ab§r%server_online%c')
  expect(compact.value).toBe('abc')
  fireEvent.click(screen.getByRole('button', { name: /应用到草稿|Apply to draft/ }))
  expect(compact.value).toBe('a§ab§r%server_online%c')
  expect(screen.getByText(/未开启 PAPI 解析|PAPI is off/)).toBeTruthy()
}, 12000)

test('picker can replace a partial token without appending it twice', () => {
  render(<Editor />)
  const field = openComposer()
  fireEvent.change(field, { target: { value: 'Hello %pla!', selectionStart: 10, selectionEnd: 10 } })
  fireEvent.blur(field)
  fireEvent.click(screen.getByRole('button', { name: /插入变量|Insert variable/ }))
  fireEvent.click(screen.getByText('%player_name%'))
  fireEvent.click(screen.getByRole('button', { name: /插入到光标处|Insert at caret/ }))
  expect(field.value).toBe('Hello %player_name%!')
  expect(field.selectionStart).toBe(19)
}, 12000)

test('fallback stays literal, over-limit drafts cannot apply, cancel preserves the original', () => {
  render(<Editor fallback />)
  const compact = screen.getByRole('textbox') as HTMLTextAreaElement
  const field = openComposer()
  fireEvent.change(field, { target: { value: '{sender}' } })
  const dialog = within(screen.getByRole('dialog'))
  expect(dialog.queryByText('Alex')).toBeNull()
  expect(dialog.getByText(/回退文本，所有变量|Fallback text is sent literally/)).toBeTruthy()
  fireEvent.change(field, { target: { value: '文'.repeat(1334) } })
  expect(dialog.getByRole('button', { name: /应用到草稿|Apply to draft/ }).hasAttribute('disabled')).toBe(
    true,
  )
  fireEvent.click(dialog.getByRole('button', { name: /取\s*消|Cancel/ }))
  expect(compact.value).toBe('abc')
  expect(screen.queryByRole('dialog')).toBeNull()
}, 12000)
