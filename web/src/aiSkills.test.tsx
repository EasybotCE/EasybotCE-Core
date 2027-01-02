// @vitest-environment jsdom
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { App } from 'antd'
import i18n from 'i18next'
import { initReactI18next } from 'react-i18next'
import AiSkills from './AiSkills'
import {
  buildSkillPayload,
  emptySkillDraft,
  filterSkills,
  readSkillFile,
  skillDraftFromRecord,
  validateSkillDraft,
  type AiSkillRecord,
} from './aiSkillConfig'

const t = (zh: string) => zh

beforeEach(async () => {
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
  if (!i18n.isInitialized) {
    void i18n.use(initReactI18next).init({
      lng: 'zh-CN',
      fallbackLng: 'zh-CN',
      resources: { 'zh-CN': { translation: {} }, 'en-US': { translation: {} } },
      initAsync: false,
    })
  }
  await i18n.changeLanguage('zh-CN')
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

function storedZip(entries: { name: string; content: string; method?: number; data?: Uint8Array }[]): Uint8Array {
  const encoder = new TextEncoder()
  const locals: Uint8Array[] = []
  const centrals: Uint8Array[] = []
  let offset = 0
  for (const entry of entries) {
    const name = encoder.encode(entry.name)
    const uncompressed = encoder.encode(entry.content)
    const data = entry.data || uncompressed
    const method = entry.method ?? 0
    const local = new Uint8Array(30 + name.length + data.length)
    const lv = new DataView(local.buffer)
    lv.setUint32(0, 0x04034b50, true)
    lv.setUint16(4, 20, true)
    lv.setUint16(6, 0x800, true)
    lv.setUint16(8, method, true)
    lv.setUint32(18, data.length, true)
    lv.setUint32(22, uncompressed.length, true)
    lv.setUint16(26, name.length, true)
    local.set(name, 30)
    local.set(data, 30 + name.length)
    locals.push(local)

    const central = new Uint8Array(46 + name.length)
    const cv = new DataView(central.buffer)
    cv.setUint32(0, 0x02014b50, true)
    cv.setUint16(4, 20, true)
    cv.setUint16(6, 20, true)
    cv.setUint16(8, 0x800, true)
    cv.setUint16(10, method, true)
    cv.setUint32(20, data.length, true)
    cv.setUint32(24, uncompressed.length, true)
    cv.setUint16(28, name.length, true)
    cv.setUint32(42, offset, true)
    central.set(name, 46)
    centrals.push(central)
    offset += local.length
  }
  const centralSize = centrals.reduce((sum, item) => sum + item.length, 0)
  const result = new Uint8Array(offset + centralSize + 22)
  let cursor = 0
  for (const item of locals) {
    result.set(item, cursor)
    cursor += item.length
  }
  for (const item of centrals) {
    result.set(item, cursor)
    cursor += item.length
  }
  const end = new DataView(result.buffer, cursor)
  end.setUint32(0, 0x06054b50, true)
  end.setUint16(8, entries.length, true)
  end.setUint16(10, entries.length, true)
  end.setUint32(12, centralSize, true)
  end.setUint32(16, offset, true)
  return result
}

test('readSkillFile reads markdown files and frontmatter', async () => {
  const file = new File(
    ['---\nname: 状态查询\ndescription: "查看服务器状态"\n---\n\n# 流程\n\n先查询在线人数。\n'],
    'status.md',
    { type: 'text/markdown' },
  )
  const imported = await readSkillFile(file)
  expect(imported.name).toBe('状态查询')
  expect(imported.description).toBe('查看服务器状态')
  expect(imported.content).toBe('# 流程\n\n先查询在线人数。\n')
  expect(imported.source).toBe('md')
  expect(imported.fileName).toBe('status.md')

  const plain = await readSkillFile(new File(['直接粘贴的说明'], 'my-skill.md'))
  expect(plain.name).toBe('my-skill')
  expect(plain.description).toBe('')
  expect(plain.content).toBe('直接粘贴的说明')
})

test('readSkillFile extracts SKILL.md from zip archives', async () => {
  const bytes = storedZip([
    { name: 'docs/readme.md', content: '# 无关文档' },
    { name: 'my-skill/SKILL.md', content: '---\nname: 压缩包技能\ndescription: 来自 zip\n---\n\n使用说明' },
  ])
  const file = new File([bytes as BlobPart], 'skill-pack.zip', { type: 'application/zip' })
  const imported = await readSkillFile(file)
  expect(imported.name).toBe('压缩包技能')
  expect(imported.description).toBe('来自 zip')
  expect(imported.content).toBe('使用说明')
  expect(imported.source).toBe('zip')
  expect(imported.fileName).toBe('skill-pack.zip')

  const noMarkdown = new File(
    [storedZip([{ name: 'readme.txt', content: 'no markdown' }]) as BlobPart],
    'empty.zip',
  )
  await expect(readSkillFile(noMarkdown)).rejects.toThrow('Markdown')
  await expect(readSkillFile(new File(['x'], 'notes.txt'))).rejects.toThrow('.md')
})

test('readSkillFile inflates deflated zip entries', async () => {
  // @ts-expect-error Node builtins are available in vitest.
  const zlib = await import('node:zlib')
  // @ts-expect-error Node builtin stream/web provides web streams in jsdom.
  const streams = await import('node:stream/web')
  vi.stubGlobal('DecompressionStream', streams.DecompressionStream)
  vi.stubGlobal('ReadableStream', streams.ReadableStream)
  const content = '# 压缩内容\n\n使用 deflate 压缩。'
  const compressed = new Uint8Array(zlib.deflateRawSync(new TextEncoder().encode(content)))
  const bytes = storedZip([{ name: 'SKILL.md', content, method: 8, data: compressed }])
  const imported = await readSkillFile(new File([bytes as BlobPart], 'deflate-skill.zip'))
  expect(imported.content).toBe(content)
  expect(imported.name).toBe('deflate-skill')
})

test('skill draft validation and payload build', () => {
  const draft = emptySkillDraft()
  expect(Object.keys(validateSkillDraft(draft, t))).toEqual(['name', 'content'])
  const filled = {
    name: '  状态查询  ',
    description: ' 描述 ',
    content: '# 标题\r\n内容\r\n',
    source: 'zip' as const,
    fileName: ' status.zip ',
  }
  expect(validateSkillDraft(filled, t)).toEqual({})
  const payload = buildSkillPayload(filled)
  expect(payload.name).toBe('状态查询')
  expect(JSON.parse(payload.detail)).toEqual({
    description: '描述',
    content: '# 标题\n内容\n',
    source: 'zip',
    fileName: 'status.zip',
  })
  const pasted = buildSkillPayload({ ...filled, source: 'text', fileName: 'ignored.zip' })
  expect(JSON.parse(pasted.detail).fileName).toBeUndefined()
  expect(JSON.parse(pasted.detail).source).toBe('text')

  const record: AiSkillRecord = {
    id: 'skill-1',
    kind: 'ai-skills',
    name: '旧技能',
    detail: JSON.stringify({ content: '旧内容', source: 'unknown' }),
    enabled: true,
  }
  expect(skillDraftFromRecord(record)).toMatchObject({
    name: '旧技能',
    content: '旧内容',
    source: 'text',
    fileName: '',
  })
  const skills: AiSkillRecord[] = [
    record,
    {
      id: 'skill-2',
      kind: 'ai-skills',
      name: '玩家查询',
      detail: JSON.stringify({ description: '查询在线玩家', source: 'zip', fileName: 'players.zip' }),
      enabled: true,
    },
  ]
  expect(filterSkills(skills, '')).toBe(skills)
  expect(filterSkills(skills, '玩家').map((item) => item.id)).toEqual(['skill-2'])
  expect(filterSkills(skills, 'players.ZIP').map((item) => item.id)).toEqual(['skill-2'])
  expect(filterSkills(skills, '不存在')).toEqual([])
})

function mockApi(seed: AiSkillRecord[] = []) {
  const calls: { url: string; method: string; body?: Record<string, unknown> }[] = []
  let skills = seed
  const fetcher = vi.fn(async (url: string, init?: RequestInit) => {
    const method = init?.method || 'GET'
    const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined
    calls.push({ url, method, body })
    if (url === '/api/v1/records?kind=ai-skills' && method === 'GET') return Response.json(skills)
    if (url === '/api/v1/records' && method === 'POST') {
      const created: AiSkillRecord = {
        id: 'skill-new',
        kind: 'ai-skills',
        name: String(body?.name || ''),
        detail: String(body?.detail || ''),
        enabled: Boolean(body?.enabled),
      }
      skills = [...skills, created]
      return Response.json(created, { status: 201 })
    }
    if (method === 'PUT' && url.startsWith('/api/v1/records/ai-skills/')) {
      const updated: AiSkillRecord = {
        id: url.split('/').pop() || '',
        kind: 'ai-skills',
        name: String(body?.name || ''),
        detail: String(body?.detail || ''),
        enabled: Boolean(body?.enabled),
      }
      skills = skills.map((item) => (item.id === updated.id ? updated : item))
      return Response.json(updated)
    }
    if (method === 'DELETE' && url.startsWith('/api/v1/records/ai-skills/')) {
      skills = skills.filter((item) => item.id !== url.split('/').pop())
      return Response.json({})
    }
    return Response.json({}, { status: 404 })
  })
  vi.stubGlobal('fetch', fetcher)
  return { calls }
}

test('AiSkills creates a skill from pasted text', async () => {
  const { calls } = mockApi()
  render(
    <App>
      <AiSkills />
    </App>,
  )
  fireEvent.click(await screen.findByRole('button', { name: /添加 Skill/ }))
  fireEvent.change(screen.getByLabelText('Skill 名称'), { target: { value: '群规助手' } })
  fireEvent.change(screen.getByLabelText('Skill 描述'), { target: { value: '解释群规' } })
  fireEvent.change(screen.getByLabelText('Skill 内容'), { target: { value: '# 群规\n禁止刷屏' } })
  fireEvent.click(screen.getByRole('button', { name: /保存/ }))
  await waitFor(() => expect(calls.some((call) => call.method === 'POST')).toBe(true), { timeout: 3000 })
  const post = calls.find((call) => call.method === 'POST')
  expect(post?.body?.kind).toBe('ai-skills')
  expect(post?.body?.name).toBe('群规助手')
  expect(JSON.parse(String(post?.body?.detail))).toEqual({
    description: '解释群规',
    content: '# 群规\n禁止刷屏',
    source: 'text',
  })
  expect((await screen.findAllByText('群规助手')).length).toBeGreaterThan(0)
})

test('AiSkills blocks switching skills while an import is still reading', async () => {
  const first: AiSkillRecord = {
    id: 'skill-1',
    kind: 'ai-skills',
    name: '服务器状态',
    detail: JSON.stringify({ content: '# 状态', source: 'md', fileName: 'status.md' }),
    enabled: true,
  }
  const second: AiSkillRecord = {
    id: 'skill-2',
    kind: 'ai-skills',
    name: '玩家查询',
    detail: JSON.stringify({ content: '# 玩家', source: 'text' }),
    enabled: true,
  }
  mockApi([first, second])
  render(
    <App>
      <AiSkills />
    </App>,
  )
  fireEvent.click(await screen.findByRole('button', { name: /服务器状态/ }))
  expect((screen.getByLabelText('Skill 内容') as HTMLTextAreaElement).value).toBe('# 状态')

  let release!: (value: string) => void
  const pending = new Promise<string>((resolve) => {
    release = resolve
  })
  const file = new File(['deferred'], 'slow.md', { type: 'text/markdown' })
  Object.defineProperty(file, 'text', { value: () => pending })
  const input = document.querySelector('input[type="file"]') as HTMLInputElement
  fireEvent.change(input, { target: { files: [file] } })
  const secondButton = () => screen.getByRole('button', { name: /玩家查询/ }) as HTMLButtonElement
  await waitFor(() => expect(secondButton().disabled).toBe(true), { timeout: 3000 })
  fireEvent.click(secondButton())
  expect((screen.getByLabelText('Skill 内容') as HTMLTextAreaElement).value).toBe('# 状态')

  release('---\nname: 延迟技能\n---\n\n延迟内容')
  await waitFor(
    () => expect((screen.getByLabelText('Skill 内容') as HTMLTextAreaElement).value).toBe('延迟内容'),
    { timeout: 3000 },
  )
  expect((screen.getByLabelText('Skill 名称') as HTMLInputElement).value).toBe('服务器状态')
})

test('AiSkills loads a markdown upload and toggles enabled state', async () => {
  const skill: AiSkillRecord = {
    id: 'skill-1',
    kind: 'ai-skills',
    name: '服务器状态',
    detail: JSON.stringify({ content: '# 状态', source: 'md', fileName: 'status.md', description: '' }),
    enabled: true,
  }
  const { calls } = mockApi([skill])
  render(
    <App>
      <AiSkills />
    </App>,
  )
  fireEvent.click(await screen.findByRole('button', { name: /服务器状态/ }))
  expect((screen.getByLabelText('Skill 内容') as HTMLTextAreaElement).value).toBe('# 状态')
  const input = document.querySelector('input[type="file"]') as HTMLInputElement
  expect(input).toBeTruthy()
  const file = new File(['---\nname: 新技能\n---\n\n上传内容'], 'new-skill.md', { type: 'text/markdown' })
  fireEvent.change(input, { target: { files: [file] } })
  await waitFor(
    () =>
      expect((screen.getByLabelText('Skill 内容') as HTMLTextAreaElement).value).toBe('上传内容'),
    { timeout: 3000 },
  )
  await waitFor(
    () => expect((input as HTMLInputElement).disabled).toBe(false),
    { timeout: 3000 },
  )
  expect((screen.getByLabelText('Skill 名称') as HTMLInputElement).value).toBe('服务器状态')
  fireEvent.click(screen.getByRole('button', { name: /保存/ }))
  await waitFor(() => expect(calls.some((call) => call.method === 'PUT')).toBe(true), { timeout: 3000 })
  const put = calls.find((call) => call.method === 'PUT')
  expect(put?.body?.enabled).toBe(true)
  expect(JSON.parse(String(put?.body?.detail))).toMatchObject({
    source: 'md',
    fileName: 'new-skill.md',
    content: '上传内容',
  })
  const before = calls.length
  fireEvent.click(screen.getByRole('switch', { name: '启用 Skill 服务器状态' }))
  await waitFor(() => expect(calls.length).toBeGreaterThan(before), { timeout: 3000 })
  const toggle = calls[calls.length - 1]
  expect(toggle.method).toBe('PUT')
  expect(toggle.body?.enabled).toBe(false)
})
