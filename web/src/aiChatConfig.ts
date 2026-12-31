import { modelDetailOf, type AiModelDetail, type AiModelRecord } from './aiProviders'
import type { AiSkillRecord } from './aiSkillConfig'

export type { AiSkillRecord }

export type AiChatDetail = {
  adapterId?: string
  peerType?: string
  peerId?: string
  modelId?: string
  systemPrompt?: string
  systemPromptMode?: 'override' | 'append'
  skills?: string[]
  messagePrefix?: string
  maxContextRounds?: number | null
  temperature?: number | null
  topP?: number | null
  topK?: number | null
  presencePenalty?: number | null
  frequencyPenalty?: number | null
}

export type AiChatRecord = {
  id: string
  kind: string
  name: string
  detail: string
  enabled: boolean
  updatedAt?: string
}

export type AiChatTarget = {
  adapterId: string
  peerType: string
  peerId: string
  name: string
  account?: string
  platform?: string
}

export type AiSamplingKey = 'temperature' | 'topP' | 'topK' | 'presencePenalty' | 'frequencyPenalty'
export type AiSamplingValues = Record<AiSamplingKey, number>
export type PromptMode = 'override' | 'append'

export type AiChatDraft = {
  enabled: boolean
  modelId: string
  systemPrompt: string
  systemPromptMode: PromptMode
  skills: string[]
  messagePrefix: string
  maxContextRounds: number
  overrides: Record<AiSamplingKey, boolean>
  values: AiSamplingValues
}

// 最大上下文轮数：0 表示每次对话都是新对话，-1 表示无上限，正整数为指定的最近轮数；未配置时默认保留 10 轮。
export const aiContextRounds = { min: -1, max: 100, default: 10 }

export type AiSamplingFieldMeta = {
  key: AiSamplingKey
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
}

export const aiSamplingKeys: AiSamplingKey[] = [
  'temperature',
  'topP',
  'topK',
  'presencePenalty',
  'frequencyPenalty',
]

export const aiSamplingFields: AiSamplingFieldMeta[] = [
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
  },
]

export const aiSamplingDefaults: AiSamplingValues = {
  temperature: 0.7,
  topP: 1,
  topK: 0,
  presencePenalty: 0,
  frequencyPenalty: 0,
}

export function chatKey(chat: Pick<AiChatTarget, 'adapterId' | 'peerType' | 'peerId'>): string {
  return chat.adapterId + '/' + chat.peerType + '/' + chat.peerId
}

export function parseChatDetail(record: AiChatRecord): AiChatDetail {
  try {
    return JSON.parse(record.detail) as AiChatDetail
  } catch {
    return {}
  }
}

export function modelDetail(record?: AiModelRecord): AiModelDetail {
  return modelDetailOf(record)
}

export function findChatConfig(records: AiChatRecord[], chat: AiChatTarget): AiChatRecord | undefined {
  return records.find((record) => {
    const detail = parseChatDetail(record)
    return detail.adapterId === chat.adapterId && detail.peerType === chat.peerType && detail.peerId === chat.peerId
  })
}

function isNumber(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value)
}

// 未覆盖的采样参数逐项跟随所选模型配置：模型启用的项取其值，未启用的项退回常用默认值。
export function inheritedSampling(model?: AiModelRecord): { values: AiSamplingValues; fromModel: boolean } {
  const detail = modelDetail(model)
  const values = { ...aiSamplingDefaults }
  for (const key of aiSamplingKeys) {
    if (isNumber(detail[key])) values[key] = detail[key]
  }
  const fromModel = aiSamplingKeys.every((key) => isNumber(detail[key]))
  return { values, fromModel }
}

const allOverridesOff = (): Record<AiSamplingKey, boolean> => ({
  temperature: false,
  topP: false,
  topK: false,
  presencePenalty: false,
  frequencyPenalty: false,
})

function normalizeContextRounds(value: unknown): number {
  if (
    typeof value === 'number' &&
    Number.isInteger(value) &&
    value >= aiContextRounds.min &&
    value <= aiContextRounds.max
  ) {
    return value
  }
  return aiContextRounds.default
}

export function emptyChatDraft(modelId = '', model?: AiModelRecord): AiChatDraft {
  return {
    enabled: false,
    modelId,
    systemPrompt: '',
    systemPromptMode: 'append',
    skills: [],
    messagePrefix: '',
    maxContextRounds: aiContextRounds.default,
    overrides: allOverridesOff(),
    values: inheritedSampling(model).values,
  }
}

export function draftFromChatRecord(record: AiChatRecord, model?: AiModelRecord): AiChatDraft {
  const detail = parseChatDetail(record)
  const values = inheritedSampling(model).values
  const overrides = allOverridesOff()
  for (const key of aiSamplingKeys) {
    if (isNumber(detail[key])) {
      overrides[key] = true
      values[key] = detail[key]
    }
  }
  return {
    enabled: record.enabled === true,
    modelId: detail.modelId || '',
    systemPrompt: detail.systemPrompt || '',
    systemPromptMode: detail.systemPromptMode === 'override' ? 'override' : 'append',
    skills: Array.isArray(detail.skills) ? detail.skills.filter((skill): skill is string => typeof skill === 'string') : [],
    messagePrefix: detail.messagePrefix || '',
    maxContextRounds: normalizeContextRounds(detail.maxContextRounds),
    overrides,
    values,
  }
}

// 切换模型后，未覆盖的参数同步为新模型的继承值；已覆盖的数值保持不变。
export function withModel(draft: AiChatDraft, model?: AiModelRecord): AiChatDraft {
  const inherited = inheritedSampling(model).values
  const values = { ...draft.values }
  for (const key of aiSamplingKeys) {
    if (!draft.overrides[key]) values[key] = inherited[key]
  }
  return { ...draft, values }
}

export type AiText = (zh: string, en: string) => string

function hasWhitespaceOrControl(value: string): boolean {
  return Array.from(value).some((ch) => {
    const code = ch.charCodeAt(0)
    return /\s/.test(ch) || code < 0x20 || code === 0x7f
  })
}

export function validateAiChatDraft(draft: AiChatDraft, t: AiText): Record<string, string> {
  const errors: Record<string, string> = {}
  if (!draft.modelId) errors.modelId = t('请选择模型', 'Select a model')
  if ([...draft.systemPrompt].length > 32000)
    errors.systemPrompt = t('系统提示词不能超过 32000 个字符', 'System prompt must be at most 32000 characters')
  const prefix = draft.messagePrefix.trim()
  if ([...prefix].length > 30)
    errors.messagePrefix = t('消息前缀不能超过 30 个字符', 'Message prefix must be at most 30 characters')
  else if (hasWhitespaceOrControl(prefix))
    errors.messagePrefix = t('消息前缀不能包含空白或控制字符', 'Message prefix cannot contain whitespace or control characters')
  if (new Set(draft.skills).size > 50) errors.skills = t('最多启用 50 个 Skill', 'At most 50 skills can be enabled')
  if (
    !Number.isInteger(draft.maxContextRounds) ||
    draft.maxContextRounds < aiContextRounds.min ||
    draft.maxContextRounds > aiContextRounds.max
  )
    errors.maxContextRounds = t(
      '最大上下文轮数需为 -1（无上限）或 0 到 100 之间的整数',
      'Max context rounds must be -1 (unlimited) or an integer between 0 and 100',
    )
  for (const meta of aiSamplingFields) {
    if (!draft.overrides[meta.key]) continue
    const value = draft.values[meta.key]
    if (!Number.isFinite(value) || value < meta.min || value > meta.max || (meta.integer && !Number.isInteger(value))) {
      errors[meta.key] = t(meta.rangeZh, meta.rangeEn)
    }
  }
  return errors
}

// InputNumber 的 step 运算会产生二进制浮点尾差，保存前收敛到 6 位小数。
function tidyNumber(value: number): number {
  return Math.round(value * 1e6) / 1e6
}

export function buildAiChatPayload(chat: AiChatTarget, draft: AiChatDraft): { name: string; enabled: boolean; detail: string } {
  const detail: Record<string, unknown> = {
    adapterId: chat.adapterId,
    peerType: chat.peerType,
    peerId: chat.peerId,
    modelId: draft.modelId,
    systemPrompt: draft.systemPrompt,
    systemPromptMode: draft.systemPromptMode,
    skills: Array.from(new Set(draft.skills)),
    messagePrefix: draft.messagePrefix.trim(),
    maxContextRounds: draft.maxContextRounds,
  }
  for (const meta of aiSamplingFields) {
    if (draft.overrides[meta.key]) detail[meta.key] = tidyNumber(draft.values[meta.key])
  }
  return {
    name: [...(chat.name || chat.peerId)].slice(0, 80).join(''),
    enabled: draft.enabled,
    detail: JSON.stringify(detail),
  }
}
