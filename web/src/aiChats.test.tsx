// @vitest-environment jsdom
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { App } from 'antd'
import i18n from 'i18next'
import { initReactI18next } from 'react-i18next'
import AiChats from './AiChats'
import type { AiModelRecord, AiProviderRecord } from './aiProviders'
import {
  aiSamplingDefaults,
  buildAiChatPayload,
  chatKey,
  draftFromChatRecord,
  emptyChatDraft,
  findChatConfig,
  inheritedSampling,
  validateAiChatDraft,
  withModel,
  type AiChatDraft,
  type AiChatRecord,
  type AiSkillRecord,
} from './aiChatConfig'

vi.setConfig({ testTimeout: 20000 })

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
  vi.restoreAllMocks()
})

const chatA = {
  adapterId: 'adapter-1',
  peerType: 'group',
  peerId: '10001',
  name: '测试一群',
  account: '机器人账号',
  platform: 'onebot11',
  online: true,
  serverIds: [],
}
const chatB = { ...chatA, peerId: '10002', name: '测试二群' }

const providerRecord: AiProviderRecord = {
  id: 'provider-1',
  kind: 'ai-providers',
  name: 'OpenAI 账号',
  enabled: true,
  detail: JSON.stringify({
    provider: 'openrouter',
    baseUrl: 'https://openrouter.ai/api/v1',
    apiKeyConfigured: true,
  }),
}

const modelRecord: AiModelRecord = {
  id: 'model-1',
  kind: 'ai-models',
  name: '通用模型',
  enabled: true,
  detail: JSON.stringify({
    providerId: 'provider-1',
    model: 'gpt-4o-mini',
    systemPrompt: '你是群内的通用助手。',
    temperature: 0.5,
    topP: 0.85,
    topK: 20,
    presencePenalty: 0,
    frequencyPenalty: 0,
    stream: true,
    timeoutSeconds: 60,
    maxRetries: 2,
    noRetryStatusCodes: [],
    maxTokens: 2048,
  }),
}

const skillRecord: AiSkillRecord = {
  id: 'skill-1',
  kind: 'ai-skills',
  name: '服务器状态',
  detail: '{}',
  enabled: true,
}

function existingRecord(detail: Record<string, unknown>, enabled = true): AiChatRecord {
  return {
    id: 'chat-rec-1',
    kind: 'ai-chats',
    name: '测试一群',
    detail: JSON.stringify({
      adapterId: 'adapter-1',
      peerType: 'group',
      peerId: '10001',
      modelId: 'model-1',
      ...detail,
    }),
    enabled,
  }
}

function mockApi(options?: {
  chats?: unknown[]
  models?: AiModelRecord[]
  providers?: AiProviderRecord[]
  records?: AiChatRecord[]
  skills?: AiSkillRecord[]
  putGate?: Promise<void>
}) {
  const calls: { url: string; method: string; body?: Record<string, unknown> }[] = []
  const chats = options?.chats ?? [chatA, chatB]
  const models = options?.models ?? [modelRecord]
  const providers = options?.providers ?? [providerRecord]
  const skills = options?.skills ?? [skillRecord]
  let records = options?.records ?? []
  let seq = 0
  const fetcher = vi.fn(async (url: string, init?: RequestInit) => {
    const method = init?.method || 'GET'
    const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined
    calls.push({ url, method, body })
    if (url === '/api/v1/chats' && method === 'GET') return Response.json(chats)
    if (url === '/api/v1/records?kind=ai-providers' && method === 'GET') return Response.json(providers)
    if (url === '/api/v1/records?kind=ai-models' && method === 'GET') return Response.json(models)
    if (url === '/api/v1/records?kind=ai-skills' && method === 'GET') return Response.json(skills)
    if (url === '/api/v1/records?kind=ai-chats' && method === 'GET') return Response.json(records)
    if (url === '/api/v1/records' && method === 'POST') {
      const created: AiChatRecord = {
        id: 'chat-rec-' + ++seq,
        kind: 'ai-chats',
        name: String(body?.name || ''),
        detail: String(body?.detail || '{}'),
        enabled: Boolean(body?.enabled),
      }
      records = [...records, created]
      return Response.json(created, { status: 201 })
    }
    const match = url.match(/^\/api\/v1\/records\/ai-chats\/(.+)$/)
    if (match && method === 'PUT') {
      if (options?.putGate) await options.putGate
      const recordId = decodeURIComponent(match[1])
      const updated: AiChatRecord = {
        id: recordId,
        kind: 'ai-chats',
        name: String(body?.name || ''),
        detail: String(body?.detail || '{}'),
        enabled: Boolean(body?.enabled),
      }
      records = records.map((item) => (item.id === recordId ? updated : item))
      return Response.json(updated)
    }
    if (match && method === 'DELETE') {
      const recordId = decodeURIComponent(match[1])
      records = records.filter((item) => item.id !== recordId)
      return new Response(null, { status: 204 })
    }
    return Response.json({}, { status: 404 })
  })
  vi.stubGlobal('fetch', fetcher)
  return { calls }
}

function renderPage() {
  render(
    <App>
      <AiChats />
    </App>,
  )
}

test('sampling defaults follow the selected model and drafts keep overrides', () => {
  expect(inheritedSampling(undefined)).toEqual({ values: aiSamplingDefaults, fromModel: false })
  const disabled: AiModelRecord = {
    ...modelRecord,
    detail: JSON.stringify({}),
  }
  expect(inheritedSampling(disabled)).toEqual({ values: aiSamplingDefaults, fromModel: false })
  const partial: AiModelRecord = {
    ...modelRecord,
    detail: JSON.stringify({ temperature: 0.1 }),
  }
  expect(inheritedSampling(partial)).toEqual({
    values: { ...aiSamplingDefaults, temperature: 0.1 },
    fromModel: false,
  })
  const inherited = inheritedSampling(modelRecord)
  expect(inherited.fromModel).toBe(true)
  expect(inherited.values).toEqual({ temperature: 0.5, topP: 0.85, topK: 20, presencePenalty: 0, frequencyPenalty: 0 })

  const record = existingRecord(
    {
      systemPrompt: '本群提示词',
      systemPromptMode: 'override',
      skills: ['skill-1'],
      messagePrefix: 'ai',
      topP: 0.4,
    },
    true,
  )
  const draft = draftFromChatRecord(record, modelRecord)
  expect(draft.enabled).toBe(true)
  expect(draft.systemPromptMode).toBe('override')
  expect(draft.skills).toEqual(['skill-1'])
  expect(draft.messagePrefix).toBe('ai')
  expect(draft.maxContextRounds).toBe(10)
  expect(draftFromChatRecord(existingRecord({ maxContextRounds: 0 }, true), modelRecord).maxContextRounds).toBe(0)
  expect(draftFromChatRecord(existingRecord({ maxContextRounds: -1 }, true), modelRecord).maxContextRounds).toBe(-1)
  expect(draftFromChatRecord(existingRecord({ maxContextRounds: 25 }, true), modelRecord).maxContextRounds).toBe(25)
  expect(draftFromChatRecord(existingRecord({ maxContextRounds: 101 }, true), modelRecord).maxContextRounds).toBe(10)
  expect(draft.overrides.topP).toBe(true)
  expect(draft.overrides.temperature).toBe(false)
  expect(draft.values.topP).toBe(0.4)
  expect(draft.values.temperature).toBe(0.5)

  const fresh = emptyChatDraft('model-1', modelRecord)
  expect(fresh.enabled).toBe(false)
  expect(fresh.systemPromptMode).toBe('append')
  expect(fresh.maxContextRounds).toBe(10)
  expect(fresh.overrides).toEqual({
    temperature: false,
    topP: false,
    topK: false,
    presencePenalty: false,
    frequencyPenalty: false,
  })

  const otherModel: AiModelRecord = {
    ...modelRecord,
    id: 'model-2',
    detail: JSON.stringify({
      ...JSON.parse(modelRecord.detail),
      temperature: 1.1,
      topP: 0.7,
      topK: 30,
    }),
  }
  const switched = withModel(draft, otherModel)
  expect(switched.values.temperature).toBe(1.1)
  expect(switched.values.topP).toBe(0.4)
  expect(switched.modelId).toBe('model-1')
})

test('draft validation and payload assembly respect override state', () => {
  const base: AiChatDraft = {
    ...emptyChatDraft('model-1', modelRecord),
    overrides: { temperature: true, topP: false, topK: true, presencePenalty: false, frequencyPenalty: false },
    values: { temperature: 2.5, topP: 9, topK: 1.5, presencePenalty: 9, frequencyPenalty: 9 },
  }
  const errors = validateAiChatDraft(base, t)
  expect(errors.temperature).toBe('温度需在 0 到 2 之间')
  expect(errors.topK).toBe('Top K 需为 0 到 200 之间的整数')
  expect(errors.topP).toBeUndefined()
  expect(errors.presencePenalty).toBeUndefined()
  expect(errors.frequencyPenalty).toBeUndefined()

  const clean: AiChatDraft = {
    ...emptyChatDraft('model-1', modelRecord),
    enabled: true,
    systemPrompt: '仅本群提示词',
    systemPromptMode: 'override',
    skills: ['skill-1', 'skill-1'],
    messagePrefix: '  ai ',
    overrides: { temperature: false, topP: true, topK: false, presencePenalty: true, frequencyPenalty: false },
    values: { temperature: 0.5, topP: 0.6000000000000001, topK: 20, presencePenalty: -0.3, frequencyPenalty: 0 },
  }
  expect(validateAiChatDraft(clean, t)).toEqual({})
  expect(validateAiChatDraft(clean, t).modelId).toBeUndefined()

  expect(validateAiChatDraft({ ...clean, modelId: '' }, t).modelId).toBe('请选择模型')
  expect(validateAiChatDraft({ ...clean, messagePrefix: 'a b' }, t).messagePrefix).toBe('消息前缀不能包含空白或控制字符')
  expect(validateAiChatDraft({ ...clean, messagePrefix: 'x'.repeat(31) }, t).messagePrefix).toBe(
    '消息前缀不能超过 30 个字符',
  )
  expect(validateAiChatDraft({ ...clean, maxContextRounds: -2 }, t).maxContextRounds).toBe(
    '最大上下文轮数需为 -1（无上限）或 0 到 100 之间的整数',
  )
  expect(validateAiChatDraft({ ...clean, maxContextRounds: 101 }, t).maxContextRounds).toBe(
    '最大上下文轮数需为 -1（无上限）或 0 到 100 之间的整数',
  )
  expect(validateAiChatDraft({ ...clean, maxContextRounds: 1.5 }, t).maxContextRounds).toBe(
    '最大上下文轮数需为 -1（无上限）或 0 到 100 之间的整数',
  )
  expect(validateAiChatDraft({ ...clean, maxContextRounds: 0 }, t).maxContextRounds).toBeUndefined()
  expect(validateAiChatDraft({ ...clean, maxContextRounds: -1 }, t).maxContextRounds).toBeUndefined()

  const payload = buildAiChatPayload(chatA, clean)
  expect(payload.enabled).toBe(true)
  expect(payload.name).toBe('测试一群')
  const detail = JSON.parse(payload.detail) as Record<string, unknown>
  expect(detail).toMatchObject({
    adapterId: 'adapter-1',
    peerType: 'group',
    peerId: '10001',
    modelId: 'model-1',
    systemPrompt: '仅本群提示词',
    systemPromptMode: 'override',
    skills: ['skill-1'],
    messagePrefix: 'ai',
    maxContextRounds: 10,
  })
  expect(detail.topP).toBe(0.6)
  expect(detail.presencePenalty).toBe(-0.3)
  expect(detail).not.toHaveProperty('temperature')
  expect(detail).not.toHaveProperty('topK')
  expect(detail).not.toHaveProperty('frequencyPenalty')

  const longName = buildAiChatPayload({ ...chatA, name: '群'.repeat(90) }, clean)
  expect([...longName.name]).toHaveLength(80)
})

test('group list selects a chat, edits overrides and saves the per-chat config', async () => {
  const { calls } = mockApi()
  renderPage()

  expect(await screen.findByRole('button', { name: /测试一群/ })).toBeTruthy()
  expect(screen.getByRole('button', { name: /测试二群/ })).toBeTruthy()
  expect(screen.getByText('从左侧选择一个群聊后配置该群的 AI 对话。')).toBeTruthy()

  fireEvent.click(screen.getByRole('button', { name: /测试一群/ }))
  const prompt = (await screen.findByLabelText('系统提示词')) as HTMLTextAreaElement
  expect(screen.getByText('你是群内的通用助手。')).toBeTruthy()
  expect((screen.getByRole('radio', { name: '追加到通用提示词之后' }) as HTMLInputElement).checked).toBe(true)

  const topPInput = screen.getByLabelText('Top P') as HTMLInputElement
  expect(topPInput.disabled).toBe(true)
  const topPCheckbox = screen.getByRole('checkbox', { name: /覆盖\s*Top P/ })
  fireEvent.click(topPCheckbox)
  expect((screen.getByLabelText('Top P') as HTMLInputElement).disabled).toBe(false)
  fireEvent.change(screen.getByLabelText('Top P'), { target: { value: '0.6' } })

  fireEvent.change(prompt, { target: { value: '本群自定义提示词' } })
  fireEvent.click(screen.getByRole('radio', { name: '覆盖通用提示词' }))

  fireEvent.mouseDown(screen.getByLabelText('启用的 Skill'))
  const skillOption = await screen.findByText('服务器状态')
  fireEvent.click(skillOption.closest('.ant-select-item') || skillOption)

  fireEvent.change(screen.getByLabelText('消息前缀'), { target: { value: 'ai' } })
  fireEvent.change(screen.getByLabelText('最大上下文轮数'), { target: { value: '0' } })
  const enableSwitch = screen.getByRole('switch', { name: '启用该群聊的 AI 对话' }) as HTMLInputElement
  expect(enableSwitch.getAttribute('aria-checked')).toBe('false')
  fireEvent.click(enableSwitch)

  fireEvent.click(screen.getByRole('button', { name: /保存/ }))
  await waitFor(() => expect(calls.some((call) => call.method === 'POST')).toBe(true))
  const post = calls.find((call) => call.method === 'POST')!
  expect(post.url).toBe('/api/v1/records')
  expect(post.body?.kind).toBe('ai-chats')
  expect(post.body?.name).toBe('测试一群')
  expect(post.body?.enabled).toBe(true)
  const detail = JSON.parse(String(post.body?.detail)) as Record<string, unknown>
  expect(detail).toMatchObject({
    adapterId: 'adapter-1',
    peerType: 'group',
    peerId: '10001',
    modelId: 'model-1',
    systemPrompt: '本群自定义提示词',
    systemPromptMode: 'override',
    skills: ['skill-1'],
    messagePrefix: 'ai',
    maxContextRounds: 0,
    topP: 0.6,
  })
  expect(detail).not.toHaveProperty('temperature')
  expect(detail).not.toHaveProperty('topK')
  expect(detail).not.toHaveProperty('presencePenalty')
  expect(detail).not.toHaveProperty('frequencyPenalty')

  expect(await screen.findByRole('button', { name: /删除配置 测试一群/ })).toBeTruthy()
  expect(screen.getAllByText('已启用').length).toBeGreaterThan(0)
})

test('existing chat config loads into the form and updates with PUT', async () => {
  const record = existingRecord(
    {
      modelId: 'model-1',
      systemPrompt: '旧提示词',
      systemPromptMode: 'override',
      skills: ['skill-1'],
      messagePrefix: 'bot',
      maxContextRounds: -1,
      temperature: 1.1,
      topP: 0.4,
    },
    true,
  )
  const { calls } = mockApi({ records: [record] })
  renderPage()

  const groupButton = await screen.findByRole('button', { name: /测试一群/ })
  expect(groupButton.textContent).toContain('已启用')
  fireEvent.click(groupButton)

  expect(((await screen.findByLabelText('系统提示词')) as HTMLTextAreaElement).value).toBe('旧提示词')
  expect((screen.getByRole('radio', { name: '覆盖通用提示词' }) as HTMLInputElement).checked).toBe(true)
  expect((screen.getByLabelText('消息前缀') as HTMLInputElement).value).toBe('bot')
  expect((screen.getByLabelText('最大上下文轮数') as HTMLInputElement).value).toBe('-1')
  expect((screen.getByRole('checkbox', { name: /覆盖\s*Top P/ }) as HTMLInputElement).checked).toBe(true)
  expect((screen.getByRole('checkbox', { name: /覆盖\s*温度/ }) as HTMLInputElement).checked).toBe(true)
  expect((screen.getByRole('checkbox', { name: /覆盖\s*Top K/ }) as HTMLInputElement).checked).toBe(false)
  expect((screen.getByLabelText('Top K') as HTMLInputElement).disabled).toBe(true)

  fireEvent.change(screen.getByLabelText('消息前缀'), { target: { value: 'bot2' } })
  fireEvent.click(screen.getByRole('checkbox', { name: /覆盖\s*温度/ }))
  fireEvent.click(screen.getByRole('button', { name: /保存/ }))
  await waitFor(() => expect(calls.some((call) => call.method === 'PUT')).toBe(true))
  const put = calls.find((call) => call.method === 'PUT')!
  expect(put.url).toBe('/api/v1/records/ai-chats/chat-rec-1')
  expect(put.body?.kind).toBe('ai-chats')
  expect(put.body?.enabled).toBe(true)
  const detail = JSON.parse(String(put.body?.detail)) as Record<string, unknown>
  expect(detail).toMatchObject({
    modelId: 'model-1',
    systemPrompt: '旧提示词',
    systemPromptMode: 'override',
    skills: ['skill-1'],
    messagePrefix: 'bot2',
    maxContextRounds: -1,
    topP: 0.4,
  })
  expect(detail).not.toHaveProperty('temperature')
  expect(detail).not.toHaveProperty('topK')
})

test('switching chats asks before discarding unsaved edits and deletion resets the chat', async () => {
  const record = existingRecord({ systemPrompt: '旧提示词', systemPromptMode: 'override' }, true)
  const { calls } = mockApi({ records: [record] })
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
  renderPage()

  fireEvent.click(await screen.findByRole('button', { name: /测试一群/ }))
  await screen.findByLabelText('系统提示词')
  fireEvent.change(screen.getByLabelText('消息前缀'), { target: { value: 'dirty' } })

  fireEvent.click(screen.getByRole('button', { name: /测试二群/ }))
  expect(confirm).toHaveBeenCalledTimes(1)
  expect((screen.getByLabelText('消息前缀') as HTMLInputElement).value).toBe('dirty')
  expect(screen.getByRole('heading', { name: '测试一群' })).toBeTruthy()

  confirm.mockReturnValue(true)
  fireEvent.click(screen.getByRole('button', { name: /测试二群/ }))
  expect((screen.getByLabelText('消息前缀') as HTMLInputElement).value).toBe('')
  expect(screen.getByRole('heading', { name: '测试二群' })).toBeTruthy()

  fireEvent.click(screen.getByRole('button', { name: /测试一群/ }))
  fireEvent.click(await screen.findByRole('button', { name: /删除配置 测试一群/ }))
  fireEvent.click(await screen.findByRole('button', { name: /OK|确\s*定/ }))
  await waitFor(() => expect(calls.some((call) => call.method === 'DELETE')).toBe(true))
  expect(calls.find((call) => call.method === 'DELETE')!.url).toBe('/api/v1/records/ai-chats/chat-rec-1')
  expect((screen.getByRole('button', { name: /测试一群/ }).textContent || '')).toContain('未配置')
  expect(screen.queryByRole('button', { name: /删除配置/ })).toBeNull()
})

test('missing model list blocks saving with a clear validation message', async () => {
  const { calls } = mockApi({
    chats: [chatA],
    models: [],
    records: [],
    skills: [],
  })
  renderPage()

  fireEvent.click(await screen.findByRole('button', { name: /测试一群/ }))
  expect(await screen.findByText('还没有模型，请先到 AI 模型配置添加供应商和模型。')).toBeTruthy()
  expect(screen.getByText('暂无可用 Skill，请先到 Skill 配置页添加并启用。')).toBeTruthy()
  expect((screen.getByLabelText('启用的 Skill') as HTMLInputElement).disabled).toBe(true)

  fireEvent.click(screen.getByRole('button', { name: /保存/ }))
  expect(await screen.findByText('请选择模型')).toBeTruthy()
  expect(calls.some((call) => call.method === 'POST')).toBe(false)
})

test('chat helpers match configs by chat identity', () => {
  const record = existingRecord({ systemPrompt: 'x' })
  const records = [record]
  expect(findChatConfig(records, chatA)?.id).toBe('chat-rec-1')
  expect(findChatConfig(records, chatB)).toBeUndefined()
  expect(chatKey(chatA)).toBe('adapter-1/group/10001')
})

test('switching groups is blocked while saving and does not overwrite another group draft', async () => {
  let release!: () => void
  const putGate = new Promise<void>((resolve) => {
    release = resolve
  })
  const record = existingRecord({ systemPrompt: '群 A 旧提示词', systemPromptMode: 'override' }, true)
  const { calls } = mockApi({ records: [record], putGate })
  renderPage()

  fireEvent.click(await screen.findByRole('button', { name: /测试一群/ }))
  await screen.findByLabelText('系统提示词')
  fireEvent.change(screen.getByLabelText('系统提示词'), { target: { value: '群 A 新提示词' } })
  fireEvent.click(screen.getByRole('button', { name: /保存/ }))
  await waitFor(() => expect(calls.some((call) => call.method === 'PUT')).toBe(true))

  const groupB = screen.getByRole('button', { name: /测试二群/ }) as HTMLButtonElement
  expect(groupB.disabled).toBe(true)
  fireEvent.click(groupB)
  expect(screen.getByRole('heading', { name: '测试一群' })).toBeTruthy()

  release()
  await waitFor(() => expect(groupB.disabled).toBe(false))
  fireEvent.click(groupB)
  await waitFor(() => expect(screen.getByRole('heading', { name: '测试二群' })).toBeTruthy())
  expect((screen.getByLabelText('系统提示词') as HTMLTextAreaElement).value).toBe('')
  expect((screen.getByLabelText('消息前缀') as HTMLInputElement).value).toBe('')
  expect((screen.getByRole('button', { name: /取消修改/ }) as HTMLButtonElement).disabled).toBe(true)
})
