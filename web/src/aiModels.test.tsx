// @vitest-environment jsdom
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { App } from 'antd'
import i18n from 'i18next'
import { initReactI18next } from 'react-i18next'
import AiModels from './AiModels'
import {
  buildModelPayload,
  buildProviderPayload,
  emptyModelDraft,
  emptyProviderDraft,
  modelDraftFromRecord,
  normalizeCustomBaseUrl,
  providerDraftFromRecord,
  providerSummary,
  validateModelDraft,
  validateProviderDraft,
  type AiModelDraft,
  type AiModelRecord,
  type AiProviderDraft,
  type AiProviderRecord,
} from './aiProviders'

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

function mockApi(seed: { providers?: AiProviderRecord[]; models?: AiModelRecord[]; remoteModels?: string[] } = {}) {
  const calls: { url: string; method: string; body?: Record<string, unknown> }[] = []
  let providers: AiProviderRecord[] = seed.providers || []
  let models: AiModelRecord[] = seed.models || []
  const fetcher = vi.fn(async (url: string, init?: RequestInit) => {
    const method = init?.method || 'GET'
    const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined
    calls.push({ url, method, body })
    if (url === '/api/v1/records?kind=ai-providers' && method === 'GET') return Response.json(providers)
    if (url === '/api/v1/records?kind=ai-models' && method === 'GET') return Response.json(models)
    if (method === 'GET' && /^\/api\/v1\/ai\/providers\/[^/]+\/models$/.test(url)) {
      return Response.json({ models: seed.remoteModels ?? [] })
    }
    if (url === '/api/v1/records' && method === 'POST') {
      if (body?.kind === 'ai-providers') {
        const detail = JSON.parse(String(body?.detail)) as Record<string, unknown>
        const created: AiProviderRecord = {
          id: 'ai-provider-1',
          kind: 'ai-providers',
          name: String(body?.name || ''),
          detail: JSON.stringify({ ...detail, apiKey: undefined, apiKeyConfigured: Boolean(detail.apiKey) }),
          enabled: Boolean(body?.enabled),
        }
        providers = [created]
        return Response.json(created, { status: 201 })
      }
      if (body?.kind === 'ai-models') {
        const detail = JSON.parse(String(body?.detail)) as Record<string, unknown>
        const created: AiModelRecord = {
          id: 'ai-model-1',
          kind: 'ai-models',
          name: String(body?.name || ''),
          detail: JSON.stringify(detail),
          enabled: Boolean(body?.enabled),
        }
        models = [created]
        return Response.json(created, { status: 201 })
      }
    }
    if (method === 'PUT' && url.startsWith('/api/v1/records/ai-models/')) {
      const detail = JSON.parse(String(body?.detail)) as Record<string, unknown>
      const updated: AiModelRecord = {
        id: url.split('/').pop() || '',
        kind: 'ai-models',
        name: String(body?.name || ''),
        detail: JSON.stringify(detail),
        enabled: Boolean(body?.enabled),
      }
      models = models.map((item) => (item.id === updated.id ? updated : item))
      return Response.json(updated)
    }
    return Response.json({}, { status: 404 })
  })
  vi.stubGlobal('fetch', fetcher)
  return { calls, fetcher }
}

const providerRecord = (overrides: Partial<AiProviderRecord> = {}): AiProviderRecord => ({
  id: 'ai-provider-1',
  kind: 'ai-providers',
  name: 'OpenAI 官方账号',
  detail: JSON.stringify({
    provider: 'openrouter',
    baseUrl: 'https://openrouter.ai/api/v1',
    apiKeyConfigured: true,
  }),
  enabled: true,
  ...overrides,
})

const modelRecord = (overrides: Partial<AiModelRecord> = {}): AiModelRecord => ({
  id: 'ai-model-1',
  kind: 'ai-models',
  name: '运维模型',
  detail: JSON.stringify({
    providerId: 'ai-provider-1',
    model: 'gpt-4o-mini',
    systemPrompt: '你是运维助手',
    temperature: 0.4,
    topP: 0.9,
    topK: 40,
    presencePenalty: 0,
    frequencyPenalty: 0.1,
    stream: false,
    timeoutSeconds: 120,
    maxRetries: 3,
    noRetryStatusCodes: [429, 500],
    maxTokens: 2048,
  }),
  enabled: true,
  ...overrides,
})

test('custom API address must be an OpenAI-compatible endpoint up to /v1', () => {
  expect(normalizeCustomBaseUrl('https://api.example.com/v1')).toBe('https://api.example.com/v1')
  expect(normalizeCustomBaseUrl('https://api.example.com/custom/v1/')).toBe('https://api.example.com/custom/v1')
  expect(normalizeCustomBaseUrl('https://api.example.com')).toBeNull()
  expect(normalizeCustomBaseUrl('https://api.example.com/v1/chat/completions')).toBeNull()
  expect(normalizeCustomBaseUrl('https://api.example.com/v1?key=x')).toBeNull()
  expect(normalizeCustomBaseUrl('ftp://api.example.com/v1')).toBeNull()
  expect(normalizeCustomBaseUrl('not a url')).toBeNull()
})

test('provider draft validates name, custom address and key length', () => {
  const draft: AiProviderDraft = { ...emptyProviderDraft('openrouter'), name: '   ' }
  expect(validateProviderDraft(draft, t).name).toBe('请填写供应商名称')
  const tooLong = { ...draft, name: 'a'.repeat(81) }
  expect(validateProviderDraft(tooLong, t).name).toBe('供应商名称不能超过 80 个字符')
  const custom = { ...emptyProviderDraft('custom'), name: '自定义', baseUrl: 'https://api.example.com' }
  expect(validateProviderDraft(custom, t).baseUrl).toContain('/v1')
  const longKey = { ...emptyProviderDraft('openrouter'), name: 'OpenRouter', apiKey: 'k'.repeat(501) }
  expect(validateProviderDraft(longKey, t).apiKey).toBe('API 密钥不能超过 500 个字符')
  expect(validateProviderDraft({ ...emptyProviderDraft('openrouter'), name: 'OpenRouter' }, t)).toEqual({})
})

test('model draft validation checks each enabled parameter independently', () => {
  const base: AiModelDraft = {
    ...emptyModelDraft('ai-provider-1'),
    model: 'gpt-4o-mini',
    name: '运维模型',
    maxRetries: 0,
    noRetryStatusCodes: ['hello'],
    parameters: {
      ...emptyModelDraft('ai-provider-1').parameters,
      temperature: { enabled: false, value: 9 },
      topP: { enabled: false, value: 3 },
      topK: { enabled: false, value: 1.5 },
    },
  }
  expect(validateModelDraft(base, t)).toEqual({})
  const enabled: AiModelDraft = {
    ...base,
    parameters: {
      ...base.parameters,
      temperature: { enabled: true, value: 9 },
      topP: { enabled: true, value: 3 },
      topK: { enabled: true, value: 1.5 },
    },
  }
  const errors = validateModelDraft(enabled, t)
  expect(errors.temperature).toBe('温度需在 0 到 2 之间')
  expect(errors.topP).toBe('Top P 需在 0 到 1 之间')
  expect(errors.topK).toBe('Top K 需为 0 到 200 之间的整数')
  expect(errors).not.toHaveProperty('presencePenalty')
  expect(errors).not.toHaveProperty('frequencyPenalty')
  expect(errors.noRetryStatusCodes).toBeUndefined()
  expect(validateModelDraft({ ...base, maxRetries: 2 }, t).noRetryStatusCodes).toContain('100 到 599')
  expect(validateModelDraft({ ...base, providerId: '' }, t).providerId).toBe('请选择所属供应商')
  expect(validateModelDraft({ ...base, name: '' }, t).name).toBe('请填写显示名称')
  expect(validateModelDraft({ ...base, model: '' }, t).model).toBe('请填写模型名称')
})

test('provider payload keeps provider defaults and secret flags and trims values', () => {
  const off: AiProviderDraft = {
    ...emptyProviderDraft('openrouter'),
    name: '  官方账号  ',
    baseUrl: 'https://proxy.example.com/v1',
    clearApiKey: true,
  }
  const payload = buildProviderPayload(off)
  expect(payload.name).toBe('官方账号')
  const detail = JSON.parse(payload.detail) as Record<string, unknown>
  expect(detail.provider).toBe('openrouter')
  expect(detail.baseUrl).toBe('https://proxy.example.com/v1')
  expect(detail.clearApiKey).toBe(true)
  expect(detail).not.toHaveProperty('apiKey')

  const fallback: AiProviderDraft = {
    ...emptyProviderDraft('openrouter'),
    name: '官方账号',
    baseUrl: '',
  }
  expect((JSON.parse(buildProviderPayload(fallback).detail) as Record<string, unknown>).baseUrl).toBe(
    'https://openrouter.ai/api/v1',
  )

  const custom: AiProviderDraft = {
    ...emptyProviderDraft('custom'),
    name: '自建',
    baseUrl: 'https://api.example.com/v1/',
    apiKey: ' sk-test ',
  }
  const customDetail = JSON.parse(buildProviderPayload(custom).detail) as Record<string, unknown>
  expect(customDetail.baseUrl).toBe('https://api.example.com/v1')
  expect(customDetail.apiKey).toBe('sk-test')
})

test('model payload stores null for disabled parameters and sorts status codes', () => {
  const off: AiModelDraft = {
    ...emptyModelDraft('ai-provider-1'),
    model: ' gpt-4o-mini ',
    name: '  运维模型  ',
    maxRetries: 0,
    noRetryStatusCodes: ['500'],
  }
  const payload = buildModelPayload(off)
  expect(payload.name).toBe('运维模型')
  const detail = JSON.parse(payload.detail) as Record<string, unknown>
  expect(detail.providerId).toBe('ai-provider-1')
  expect(detail.model).toBe('gpt-4o-mini')
  expect(detail).not.toHaveProperty('parametersEnabled')
  for (const key of ['temperature', 'topP', 'topK', 'presencePenalty', 'frequencyPenalty']) {
    expect(detail[key]).toBeNull()
  }
  expect(detail.noRetryStatusCodes).toEqual([])

  const on: AiModelDraft = {
    ...off,
    name: '运维模型',
    maxRetries: 2,
    noRetryStatusCodes: ['500', '429', '500', '401'],
    parameters: {
      ...off.parameters,
      temperature: { enabled: true, value: 0.699999988079071 },
      topK: { enabled: true, value: 40 },
      presencePenalty: { enabled: true, value: 0.30000000000000004 },
    },
  }
  const onDetail = JSON.parse(buildModelPayload(on).detail) as Record<string, unknown>
  expect(onDetail.temperature).toBe(0.7)
  expect(onDetail.topK).toBe(40)
  expect(onDetail.presencePenalty).toBe(0.3)
  expect(onDetail.topP).toBeNull()
  expect(onDetail.frequencyPenalty).toBeNull()
  expect(onDetail.noRetryStatusCodes).toEqual([401, 429, 500])
})

test('drafts preserve configured key, custom address and model details', () => {
  const provider = providerDraftFromRecord(
    providerRecord({
      detail: JSON.stringify({
        provider: 'custom',
        baseUrl: 'http://127.0.0.1:11434/v1',
        apiKeyConfigured: true,
      }),
    }),
  )
  expect(provider.provider).toBe('custom')
  expect(provider.baseUrl).toBe('http://127.0.0.1:11434/v1')
  expect(provider.apiKey).toBe('')
  expect(provider.apiKeyConfigured).toBe(true)

  const model = modelDraftFromRecord(modelRecord())
  expect(model.providerId).toBe('ai-provider-1')
  expect(model.model).toBe('gpt-4o-mini')
  expect(model.parameters.temperature).toEqual({ enabled: true, value: 0.4 })
  expect(model.parameters.topK).toEqual({ enabled: true, value: 40 })
  expect(model.stream).toBe(false)
  expect(model.timeoutSeconds).toBe(120)
  expect(model.noRetryStatusCodes).toEqual(['429', '500'])

  const partial = modelDraftFromRecord(
    modelRecord({
      detail: JSON.stringify({ providerId: 'ai-provider-1', model: 'gpt-4o-mini', temperature: 0.3, topP: null }),
    }),
  )
  expect(partial.parameters.temperature).toEqual({ enabled: true, value: 0.3 })
  expect(partial.parameters.topP).toEqual({ enabled: false, value: 1 })
  expect(partial.parameters.topK).toEqual({ enabled: false, value: 0 })
})

test('provider drafts preserve stored provider id and baseUrl on edit', () => {
  const storedPreset = providerRecord({
    detail: JSON.stringify({
      provider: 'openrouter',
      baseUrl: 'https://proxy.example.com/v1',
      apiKeyConfigured: true,
    }),
  })
  const presetDraft = providerDraftFromRecord(storedPreset)
  expect(presetDraft.provider).toBe('openrouter')
  expect(presetDraft.baseUrl).toBe('https://proxy.example.com/v1')
  const presetDetail = JSON.parse(buildProviderPayload(presetDraft).detail) as Record<string, unknown>
  expect(presetDetail.provider).toBe('openrouter')
  expect(presetDetail.baseUrl).toBe('https://proxy.example.com/v1')
  expect(providerSummary(storedPreset).baseUrl).toBe('https://proxy.example.com/v1')

  const storedUnknown = providerRecord({
    detail: JSON.stringify({ provider: 'my-gateway', baseUrl: 'https://gateway.example.com/v1' }),
  })
  const unknownDraft = providerDraftFromRecord(storedUnknown)
  expect(unknownDraft.provider).toBe('my-gateway')
  expect(unknownDraft.baseUrl).toBe('https://gateway.example.com/v1')
  const unknownDetail = JSON.parse(
    buildProviderPayload({ ...unknownDraft, name: '内部网关' }).detail,
  ) as Record<string, unknown>
  expect(unknownDetail.provider).toBe('my-gateway')
  expect(unknownDetail.baseUrl).toBe('https://gateway.example.com/v1')
  expect(providerSummary(storedUnknown).label).toBe('my-gateway')
})

test('page adds a provider first then adds a model under it with full configuration', async () => {
  const { calls } = mockApi()
  render(
    <App>
      <AiModels />
    </App>,
  )
  fireEvent.click(await screen.findByRole('button', { name: /添加供应商/ }))
  expect(screen.getByLabelText('供应商名称')).toBeTruthy()

  fireEvent.change(screen.getByLabelText('供应商名称'), { target: { value: '我的 OpenAI' } })
  const providerSelect = screen.getByLabelText('提供商类型')
  fireEvent.mouseDown(providerSelect)
  fireEvent.change(providerSelect, { target: { value: '自定义' } })
  const customOption = await screen.findByText('自定义')
  fireEvent.click(customOption.closest('.ant-select-item-option') || customOption)
  const address = (await screen.findByLabelText('自定义 API 地址')) as HTMLInputElement
  fireEvent.change(address, { target: { value: 'https://api.example.com' } })
  fireEvent.change(screen.getByLabelText('API 密钥'), { target: { value: 'sk-test' } })
  fireEvent.click(screen.getByRole('button', { name: /保存/ }))
  await screen.findByText(/仅支持填写至 \/v1 路径/)
  expect(calls.some((call) => call.method === 'POST')).toBe(false)

  fireEvent.change(address, { target: { value: 'https://api.example.com/v1' } })
  fireEvent.click(screen.getByRole('button', { name: /保存/ }))
  await waitFor(() => expect(calls.some((call) => call.method === 'POST')).toBe(true))
  const providerPost = calls.find((call) => call.method === 'POST')!
  expect(providerPost.body?.kind).toBe('ai-providers')
  expect(providerPost.body?.name).toBe('我的 OpenAI')
  const providerDetail = JSON.parse(String(providerPost.body?.detail)) as Record<string, unknown>
  expect(providerDetail.provider).toBe('custom')
  expect(providerDetail.baseUrl).toBe('https://api.example.com/v1')
  expect(providerDetail.apiKey).toBe('sk-test')

  fireEvent.click(await screen.findByRole('button', { name: '为供应商添加模型 我的 OpenAI' }))
  expect(await screen.findByRole('heading', { name: '基本信息' })).toBeTruthy()
  expect(screen.getByText('所属供应商')).toBeTruthy()
  expect(screen.getAllByText('我的 OpenAI').length).toBeGreaterThan(0)
  const temperature = screen.getByLabelText('温度') as HTMLInputElement
  expect(temperature.disabled).toBe(true)
  expect(screen.getByText(/每项采样参数可单独启用/)).toBeTruthy()
  expect(screen.getByLabelText('Top P')).toBeTruthy()
  fireEvent.click(screen.getByRole('switch', { name: '启用 温度' }))
  expect(temperature.disabled).toBe(false)
  expect(temperature.value).toBe('0.7')
  expect(screen.getAllByText(/已启用，会随请求发送/).length).toBe(1)
  expect((screen.getByLabelText('Top P') as HTMLInputElement).disabled).toBe(true)

  fireEvent.change(screen.getByLabelText('模型名称'), { target: { value: 'gpt-4o-mini' } })
  fireEvent.change(temperature, { target: { value: '0.8' } })
  fireEvent.click(screen.getByRole('button', { name: /保存/ }))
  await screen.findByText('请填写显示名称')
  expect(calls.filter((call) => call.method === 'POST')).toHaveLength(1)

  fireEvent.change(screen.getByLabelText('显示名称'), { target: { value: '运维模型' } })
  const retries = screen.getByLabelText('最大重试次数') as HTMLInputElement
  fireEvent.change(retries, { target: { value: '0' } })
  await screen.findByText(/最大重试次数为 0/)
  expect((screen.getByLabelText('禁止重试的 HTTP 状态码') as HTMLInputElement).disabled).toBe(true)

  fireEvent.click(screen.getByRole('button', { name: /保存/ }))
  await waitFor(() => expect(calls.filter((call) => call.method === 'POST')).toHaveLength(2))
  const modelPost = calls.filter((call) => call.method === 'POST')[1]
  expect(modelPost.url).toBe('/api/v1/records')
  expect(modelPost.body?.kind).toBe('ai-models')
  expect(modelPost.body?.name).toBe('运维模型')
  const detail = JSON.parse(String(modelPost.body?.detail)) as Record<string, unknown>
  expect(detail.providerId).toBe('ai-provider-1')
  expect(detail.model).toBe('gpt-4o-mini')
  expect(detail).not.toHaveProperty('parametersEnabled')
  expect(detail.temperature).toBe(0.8)
  expect(detail.topP).toBeNull()
  expect(detail.topK).toBeNull()
  expect(detail.presencePenalty).toBeNull()
  expect(detail.frequencyPenalty).toBeNull()
  expect(detail.maxRetries).toBe(0)
  expect(detail.noRetryStatusCodes).toEqual([])
  expect(detail.timeoutSeconds).toBe(60)
  expect(detail.stream).toBe(true)
  expect(detail.maxTokens).toBe(4096)
  expect(await screen.findAllByText('运维模型')).toBeTruthy()
}, 20000)

test('sidebar lists providers with their models and edits a model configuration', async () => {
  const { calls } = mockApi({ providers: [providerRecord()], models: [modelRecord()] })
  render(
    <App>
      <AiModels />
    </App>,
  )
  expect((await screen.findAllByText('OpenAI 官方账号')).length).toBeGreaterThan(0)
  expect(screen.getByText('gpt-4o-mini')).toBeTruthy()
  expect(screen.getAllByText('运维模型').length).toBeGreaterThan(0)

  fireEvent.click(screen.getByRole('button', { name: /运维模型/ }))
  expect(await screen.findByRole('heading', { name: '参数配置' })).toBeTruthy()
  expect((screen.getByLabelText('模型名称') as HTMLInputElement).value).toBe('gpt-4o-mini')
  expect((screen.getByLabelText('显示名称') as HTMLInputElement).value).toBe('运维模型')
  expect((screen.getByLabelText('系统提示词') as HTMLTextAreaElement).value).toBe('你是运维助手')
  expect((screen.getByLabelText('温度') as HTMLInputElement).value).toBe('0.4')
  expect((screen.getByLabelText('最大等待时间（秒）') as HTMLInputElement).value).toBe('120')
  expect((screen.getByLabelText('最大重试次数') as HTMLInputElement).value).toBe('3')
  expect(screen.getByRole('switch', { name: '启用流式输出' }).getAttribute('aria-checked')).toBe('false')

  fireEvent.change(screen.getByLabelText('温度'), { target: { value: '0.5' } })
  fireEvent.click(screen.getByRole('button', { name: /保存/ }))
  await waitFor(() => expect(calls.some((call) => call.method === 'PUT')).toBe(true))
  const put = calls.find((call) => call.method === 'PUT')!
  expect(put.url).toBe('/api/v1/records/ai-models/ai-model-1')
  const detail = JSON.parse(String(put.body?.detail)) as Record<string, unknown>
  expect(detail.providerId).toBe('ai-provider-1')
  expect(detail.temperature).toBe(0.5)
  expect(detail.noRetryStatusCodes).toEqual([429, 500])
}, 20000)

test('fetches available models from the provider and fills the model name', async () => {
  const { calls } = mockApi({
    providers: [providerRecord()],
    remoteModels: ['gpt-4o', 'gpt-4o-mini'],
  })
  render(
    <App>
      <AiModels />
    </App>,
  )
  expect((await screen.findAllByText('OpenAI 官方账号')).length).toBeGreaterThan(0)
  fireEvent.click(screen.getByRole('button', { name: '为供应商添加模型 OpenAI 官方账号' }))
  expect(await screen.findByRole('heading', { name: '基本信息' })).toBeTruthy()

  fireEvent.click(screen.getByRole('button', { name: /获取模型/ }))
  await waitFor(() =>
    expect(
      calls.some((call) => call.method === 'GET' && call.url === '/api/v1/ai/providers/ai-provider-1/models'),
    ).toBe(true),
  )

  fireEvent.mouseDown(await screen.findByLabelText('可用模型列表'))
  const matches = await screen.findAllByText('gpt-4o')
  const option = matches.map((item) => item.closest('.ant-select-item-option')).find(Boolean)
  expect(option).toBeTruthy()
  fireEvent.click(option!)
  await waitFor(() => expect((screen.getByLabelText('模型名称') as HTMLInputElement).value).toBe('gpt-4o'))
}, 20000)
