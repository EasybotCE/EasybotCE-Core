import { CodeOutlined } from '@ant-design/icons'

export type AiProviderOption = {
  key: string
  label: string
  baseUrl: string
  color: string
  mark: string
}

export const customProvider: AiProviderOption = {
  key: 'custom',
  label: '自定义',
  baseUrl: '',
  color: '#6b7280',
  mark: '',
}

export const aiProviders: AiProviderOption[] = [
  { key: 'openrouter', label: 'OpenRouter', baseUrl: 'https://openrouter.ai/api/v1', color: '#6467f2', mark: 'O' },
  { key: 'gemini', label: 'Google Gemini', baseUrl: 'https://generativelanguage.googleapis.com/v1beta/openai', color: '#4285f4', mark: 'G' },
  { key: 'xai', label: 'xAI Grok', baseUrl: 'https://api.x.ai/v1', color: '#1a1a1a', mark: 'X' },
  { key: 'groq', label: 'Groq', baseUrl: 'https://api.groq.com/openai/v1', color: '#f55036', mark: 'Q' },
  { key: 'mistral', label: 'Mistral', baseUrl: 'https://api.mistral.ai/v1', color: '#ff7000', mark: 'M' },
  { key: 'together', label: 'Together AI', baseUrl: 'https://api.together.xyz/v1', color: '#0f6fff', mark: 'T' },
  { key: 'volcengine', label: '火山方舟', baseUrl: 'https://ark.cn-beijing.volces.com/api/v3', color: '#1664ff', mark: 'V' },
  { key: 'minimax', label: 'MiniMax', baseUrl: 'https://api.minimax.cn/v1', color: '#e63946', mark: 'M' },
  { key: 'qianfan', label: '百度千帆', baseUrl: 'https://qianfan.baidubce.com/v2', color: '#2932e1', mark: 'Q' },
  { key: 'stepfun', label: '阶跃星辰', baseUrl: 'https://api.stepfun.com/v1', color: '#7c3aed', mark: 'S' },
  { key: 'baichuan', label: '百川智能', baseUrl: 'https://api.baichuan-ai.com/v1', color: '#059669', mark: 'B' },
  { key: 'fireworks', label: 'Fireworks AI', baseUrl: 'https://api.fireworks.ai/inference/v1', color: '#ff4d00', mark: 'F' },
  { key: 'deepinfra', label: 'DeepInfra', baseUrl: 'https://api.deepinfra.com/v1/openai', color: '#2563eb', mark: 'D' },
  { key: 'perplexity', label: 'Perplexity', baseUrl: 'https://api.perplexity.ai', color: '#20b8cd', mark: 'P' },
  { key: 'cerebras', label: 'Cerebras', baseUrl: 'https://api.cerebras.ai/v1', color: '#f97316', mark: 'C' }
]

export function providerOption(key: string): AiProviderOption | undefined {
  return aiProviders.find((p) => p.key === key)
}

export function findProviderOption(key: string): AiProviderOption {
  return providerOption(key) || customProvider
}

export function ProviderLogo({ provider }: { provider: string }) {
  const option = findProviderOption(provider)
  return (
    <span className="provider-logo" style={{ background: option.color }} aria-hidden="true">
      {option.key === 'custom' ? <CodeOutlined /> : option.mark}
    </span>
  )
}

export type AiProviderDetail = {
  provider?: string
  baseUrl?: string
  apiKey?: string
  apiKeyConfigured?: boolean
  clearApiKey?: boolean
}

export type AiProviderRecord = {
  id: string
  kind: string
  name: string
  detail: string
  enabled: boolean
  updatedAt?: string
}

export type AiModelDetail = {
  providerId?: string
  model?: string
  systemPrompt?: string
  temperature?: number | null
  topP?: number | null
  topK?: number | null
  presencePenalty?: number | null
  frequencyPenalty?: number | null
  stream?: boolean
  timeoutSeconds?: number
  maxRetries?: number
  noRetryStatusCodes?: number[] | null
  maxTokens?: number
}

export type AiModelRecord = {
  id: string
  kind: string
  name: string
  detail: string
  enabled: boolean
  updatedAt?: string
}

export type AiProviderDraft = {
  name: string
  provider: string
  baseUrl: string
  apiKey: string
  apiKeyConfigured: boolean
  clearApiKey: boolean
}

export type AiParameterKey = 'temperature' | 'topP' | 'topK' | 'presencePenalty' | 'frequencyPenalty'

export type AiParameterDraft = {
  enabled: boolean
  value: number
}

export type AiParameterMeta = {
  key: AiParameterKey
  zh: string
  en: string
  zhHelp: string
  enHelp: string
  rangeZh: string
  rangeEn: string
  min: number
  max: number
  step: number
  precision?: number
  integer?: boolean
  defaultValue: number
}

export const aiModelParameters: AiParameterMeta[] = [
  {
    key: 'temperature',
    zh: '温度',
    en: 'Temperature',
    zhHelp: '控制回答的随机性：值越高越发散，越低越稳定。范围 0–2，常用 0.7。',
    enHelp: 'Controls randomness: higher is more varied, lower is steadier. Range 0–2, commonly 0.7.',
    rangeZh: '温度需在 0 到 2 之间',
    rangeEn: 'Temperature must be between 0 and 2',
    min: 0,
    max: 2,
    step: 0.1,
    defaultValue: 0.7,
  },
  {
    key: 'topP',
    zh: 'Top P',
    en: 'Top P',
    zhHelp: '核采样阈值：只从累计概率达到该值的候选词中生成。范围 0–1，常用 1。',
    enHelp: 'Nucleus sampling threshold: sample only from tokens whose cumulative probability reaches this value. Range 0–1, commonly 1.',
    rangeZh: 'Top P 需在 0 到 1 之间',
    rangeEn: 'Top P must be between 0 and 1',
    min: 0,
    max: 1,
    step: 0.05,
    defaultValue: 1,
  },
  {
    key: 'topK',
    zh: 'Top K',
    en: 'Top K',
    zhHelp: '每次只从概率最高的 K 个候选词中采样；0 表示不限制。范围 0–200，部分提供商不支持。',
    enHelp: 'Sample only from the top K tokens; 0 means unlimited. Range 0–200; some providers ignore it.',
    rangeZh: 'Top K 需为 0 到 200 之间的整数',
    rangeEn: 'Top K must be an integer between 0 and 200',
    min: 0,
    max: 200,
    step: 1,
    precision: 0,
    integer: true,
    defaultValue: 0,
  },
  {
    key: 'presencePenalty',
    zh: '出现惩罚',
    en: 'Presence penalty',
    zhHelp: '降低已经出现过的词再次出现的概率，减少重复；负值鼓励重复。范围 -2–2，常用 0。',
    enHelp: 'Reduces the chance of repeating tokens already used; negative values encourage repetition. Range -2–2, commonly 0.',
    rangeZh: '出现惩罚需在 -2 到 2 之间',
    rangeEn: 'Presence penalty must be between -2 and 2',
    min: -2,
    max: 2,
    step: 0.1,
    defaultValue: 0,
  },
  {
    key: 'frequencyPenalty',
    zh: '频率惩罚',
    en: 'Frequency penalty',
    zhHelp: '按词出现的频率降低重复；负值鼓励重复。范围 -2–2，常用 0。',
    enHelp: 'Reduces repetition in proportion to token frequency; negative values encourage repetition. Range -2–2, commonly 0.',
    rangeZh: '频率惩罚需在 -2 到 2 之间',
    rangeEn: 'Frequency penalty must be between -2 and 2',
    min: -2,
    max: 2,
    step: 0.1,
    defaultValue: 0,
  },
]

export type AiModelDraft = {
  providerId: string
  model: string
  name: string
  systemPrompt: string
  parameters: Record<AiParameterKey, AiParameterDraft>
  stream: boolean
  timeoutSeconds: number
  maxRetries: number
  noRetryStatusCodes: string[]
  maxTokens: number
}

export type AiText = (zh: string, en: string) => string

export const defaultNoRetryStatusCodes = [400, 401, 403, 404, 422]

function parseJSON<T>(raw: string, fallback: T): T {
  try {
    return JSON.parse(raw) as T
  } catch {
    return fallback
  }
}

export function providerDetailOf(record?: AiProviderRecord): AiProviderDetail {
  if (!record) return {}
  return parseJSON<AiProviderDetail>(record.detail, {})
}

export function modelDetailOf(record?: AiModelRecord): AiModelDetail {
  if (!record) return {}
  return parseJSON<AiModelDetail>(record.detail, {})
}

export function providerSummary(record: AiProviderRecord): { provider: string; label: string; baseUrl: string } {
  const detail = providerDetailOf(record)
  const rawProvider = (detail.provider || '').trim()
  const option = providerOption(rawProvider)
  return {
    provider: option ? option.key : rawProvider || customProvider.key,
    label: option ? option.label : rawProvider || customProvider.label,
    baseUrl: detail.baseUrl || '',
  }
}

// 自定义地址只允许填写到 /v1 的基础路径；非 http(s)、带查询参数或具体端点的地址会被拒绝。
export function normalizeCustomBaseUrl(value: string): string | null {
  const raw = value.trim()
  if (!raw || /\s/.test(raw)) return null
  try {
    const url = new URL(raw)
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return null
    if (!url.hostname || url.username || url.password || url.search || url.hash) return null
    const path = url.pathname.replace(/\/+$/, '')
    if (!path.endsWith('/v1')) return null
    return url.origin + path
  } catch {
    return null
  }
}

export function emptyProviderDraft(providerKey = aiProviders[0].key): AiProviderDraft {
  const option = providerKey === 'custom' ? customProvider : providerOption(providerKey) || aiProviders[0]
  return {
    name: '',
    provider: option.key,
    baseUrl: option.baseUrl,
    apiKey: '',
    apiKeyConfigured: false,
    clearApiKey: false,
  }
}

export function providerDraftFromRecord(record: AiProviderRecord): AiProviderDraft {
  const detail = providerDetailOf(record)
  const rawProvider = (detail.provider || '').trim()
  const known = providerOption(rawProvider)
  return {
    name: record.name || '',
    provider: known ? known.key : rawProvider || 'custom',
    baseUrl: detail.baseUrl || (known ? known.baseUrl : ''),
    apiKey: '',
    apiKeyConfigured: detail.apiKeyConfigured === true,
    clearApiKey: false,
  }
}

export function validateProviderDraft(draft: AiProviderDraft, t: AiText): Record<string, string> {
  const errors: Record<string, string> = {}
  const name = draft.name.trim()
  if (!name) errors.name = t('请填写供应商名称', 'Provider name is required')
  else if ([...name].length > 80) errors.name = t('供应商名称不能超过 80 个字符', 'Provider name must be at most 80 characters')
  if (draft.provider === 'custom') {
    if (!draft.baseUrl.trim()) errors.baseUrl = t('请填写 API 地址', 'API URL is required')
    else if (!normalizeCustomBaseUrl(draft.baseUrl))
      errors.baseUrl = t(
        '仅支持填写至 /v1 路径的 OpenAI 兼容 API 地址，例如 https://api.example.com/v1',
        'Only OpenAI-compatible API endpoints up to the /v1 path are supported, e.g. https://api.example.com/v1',
      )
  }
  if ([...draft.apiKey].length > 500) errors.apiKey = t('API 密钥不能超过 500 个字符', 'API key must be at most 500 characters')
  return errors
}

export function buildProviderPayload(draft: AiProviderDraft): { name: string; detail: string } {
  const preset = providerOption(draft.provider)
  const trimmedUrl = draft.baseUrl.trim()
  const baseUrl =
    draft.provider === 'custom'
      ? normalizeCustomBaseUrl(trimmedUrl) || trimmedUrl
      : trimmedUrl || preset?.baseUrl || ''
  const detail: AiProviderDetail & Record<string, unknown> = {
    provider: draft.provider,
    baseUrl,
  }
  if (draft.clearApiKey) detail.clearApiKey = true
  else if (draft.apiKey.trim()) detail.apiKey = draft.apiKey.trim()
  return { name: draft.name.trim(), detail: JSON.stringify(detail) }
}

export function emptyModelParameters(): Record<AiParameterKey, AiParameterDraft> {
  const parameters = {} as Record<AiParameterKey, AiParameterDraft>
  for (const meta of aiModelParameters) {
    parameters[meta.key] = { enabled: false, value: meta.defaultValue }
  }
  return parameters
}

export function emptyModelDraft(providerId = ''): AiModelDraft {
  return {
    providerId,
    model: '',
    name: '',
    systemPrompt: '',
    parameters: emptyModelParameters(),
    stream: true,
    timeoutSeconds: 60,
    maxRetries: 2,
    noRetryStatusCodes: defaultNoRetryStatusCodes.map(String),
    maxTokens: 4096,
  }
}

export function modelDraftFromRecord(record: AiModelRecord): AiModelDraft {
  const detail = modelDetailOf(record)
  const base = emptyModelDraft(detail.providerId || '')
  const parameters = emptyModelParameters()
  for (const meta of aiModelParameters) {
    const value = detail[meta.key]
    if (typeof value === 'number' && Number.isFinite(value)) {
      parameters[meta.key] = { enabled: true, value }
    }
  }
  return {
    ...base,
    model: detail.model || '',
    name: record.name || '',
    systemPrompt: detail.systemPrompt || '',
    parameters,
    stream: detail.stream !== false,
    timeoutSeconds: detail.timeoutSeconds ?? base.timeoutSeconds,
    maxRetries: detail.maxRetries ?? base.maxRetries,
    noRetryStatusCodes: (detail.noRetryStatusCodes ?? defaultNoRetryStatusCodes).map(String),
    maxTokens: detail.maxTokens ?? base.maxTokens,
  }
}

export function validateModelDraft(draft: AiModelDraft, t: AiText): Record<string, string> {
  const errors: Record<string, string> = {}
  const name = draft.name.trim()
  if (!name) errors.name = t('请填写显示名称', 'Display name is required')
  else if ([...name].length > 80) errors.name = t('显示名称不能超过 80 个字符', 'Display name must be at most 80 characters')
  if (!draft.providerId.trim()) errors.providerId = t('请选择所属供应商', 'Select a provider')
  const model = draft.model.trim()
  if (!model) errors.model = t('请填写模型名称', 'Model name is required')
  else if ([...model].length > 120) errors.model = t('模型名称不能超过 120 个字符', 'Model name must be at most 120 characters')
  if ([...draft.systemPrompt].length > 32000)
    errors.systemPrompt = t('系统提示词不能超过 32000 个字符', 'System prompt must be at most 32000 characters')
  for (const meta of aiModelParameters) {
    const current = draft.parameters[meta.key]
    if (!current.enabled) continue
    if (
      !Number.isFinite(current.value) ||
      current.value < meta.min ||
      current.value > meta.max ||
      (meta.integer === true && !Number.isInteger(current.value))
    ) {
      errors[meta.key] = t(meta.rangeZh, meta.rangeEn)
    }
  }
  if (!Number.isInteger(draft.timeoutSeconds) || draft.timeoutSeconds < 1 || draft.timeoutSeconds > 600)
    errors.timeoutSeconds = t('最大等待时间需在 1 到 600 秒之间', 'Timeout must be an integer between 1 and 600 seconds')
  if (!Number.isInteger(draft.maxRetries) || draft.maxRetries < 0 || draft.maxRetries > 10)
    errors.maxRetries = t('最大重试次数需在 0 到 10 之间', 'Max retries must be an integer between 0 and 10')
  if (draft.maxRetries > 0) {
    if (draft.noRetryStatusCodes.length > 50)
      errors.noRetryStatusCodes = t('禁止重试的状态码不能超过 50 个', 'At most 50 status codes can be listed')
    else if (draft.noRetryStatusCodes.some((code) => !/^\d{1,3}$/.test(code.trim()) || Number(code) < 100 || Number(code) > 599))
      errors.noRetryStatusCodes = t(
        '禁止重试的状态码需为 100 到 599 之间的整数',
        'Non-retry status codes must be integers between 100 and 599',
      )
  }
  if (!Number.isInteger(draft.maxTokens) || draft.maxTokens < 1 || draft.maxTokens > 1000000)
    errors.maxTokens = t('最大输出长度需在 1 到 1000000 之间', 'Max output length must be an integer between 1 and 1000000')
  return errors
}

// InputNumber 的 step 运算会产生二进制浮点尾差，保存前收敛到 6 位小数。
function tidyNumber(value: number): number {
  return Math.round(value * 1e6) / 1e6
}

export function buildModelPayload(draft: AiModelDraft): { name: string; detail: string } {
  const codes = Array.from(new Set(draft.noRetryStatusCodes.map((code) => Number(code.trim())))).sort((a, b) => a - b)
  const detail: Record<string, unknown> = {
    providerId: draft.providerId.trim(),
    model: draft.model.trim(),
    systemPrompt: draft.systemPrompt,
    temperature: null,
    topP: null,
    topK: null,
    presencePenalty: null,
    frequencyPenalty: null,
    stream: draft.stream,
    timeoutSeconds: draft.timeoutSeconds,
    maxRetries: draft.maxRetries,
    noRetryStatusCodes: draft.maxRetries > 0 ? codes : [],
    maxTokens: draft.maxTokens,
  }
  for (const meta of aiModelParameters) {
    const current = draft.parameters[meta.key]
    if (!current.enabled) continue
    detail[meta.key] = meta.integer === true ? Math.trunc(current.value) : tidyNumber(current.value)
  }
  return { name: draft.name.trim(), detail: JSON.stringify(detail) }
}
