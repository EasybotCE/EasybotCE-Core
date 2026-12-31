import { useRef, useState } from 'react'
import { Alert, App, Button, Checkbox, Input, InputNumber, Radio, Select, Switch, Tag } from 'antd'
import { DeleteOutlined, SaveOutlined } from '@ant-design/icons'
import { api, Blank, Confirm, id, Load, Panel, useAction, useData, useText } from './common'
import type { Chat } from './Routes'
import {
  modelDetailOf,
  ProviderLogo,
  providerSummary,
  type AiModelRecord,
  type AiProviderRecord,
} from './aiProviders'
import {
  aiContextRounds,
  aiSamplingFields,
  buildAiChatPayload,
  chatKey,
  draftFromChatRecord,
  emptyChatDraft,
  findChatConfig,
  inheritedSampling,
  modelDetail,
  parseChatDetail,
  validateAiChatDraft,
  withModel,
  type AiChatDraft,
  type AiChatRecord,
  type AiSamplingKey,
  type AiSkillRecord,
  type PromptMode,
} from './aiChatConfig'

function Workspace({
  chatList,
  chatRecords,
  modelList,
  providerList,
  skillList,
  setChatRecords,
}: {
  chatList: Chat[]
  chatRecords: AiChatRecord[]
  modelList: AiModelRecord[]
  providerList: AiProviderRecord[]
  skillList: AiSkillRecord[]
  setChatRecords: (items: AiChatRecord[]) => void
}) {
  const t = useText()
  const { message } = App.useApp()
  const { run, busy } = useAction()
  const [search, setSearch] = useState('')
  const [selectedKey, setSelectedKey] = useState('')
  const selectedKeyRef = useRef(selectedKey)
  selectedKeyRef.current = selectedKey
  const savingRef = useRef(false)
  const [draft, setDraft] = useState<AiChatDraft>(() => emptyChatDraft())
  const [initial, setInitial] = useState<AiChatDraft>(() => emptyChatDraft())
  const [showErrors, setShowErrors] = useState(false)

  const selectedChat = chatList.find((chat) => chatKey(chat) === selectedKey)
  const selectedRecord = selectedChat ? findChatConfig(chatRecords, selectedChat) : undefined
  const model = modelList.find((item) => item.id === draft.modelId)
  const providerOf = (item?: AiModelRecord) => {
    const providerId = modelDetailOf(item).providerId || ''
    return providerList.find((entry) => entry.id === providerId)
  }
  const modelProvider = providerOf(model)
  const providerModel = modelProvider ? providerSummary(modelProvider) : undefined
  const modelDetailInfo = modelDetail(model)
  const genericPrompt = modelDetailInfo.systemPrompt || ''
  const inherited = inheritedSampling(model)
  const dirty = JSON.stringify(draft) !== JSON.stringify(initial)
  const errors = selectedChat ? validateAiChatDraft(draft, t) : {}
  const fieldError = (key: string) =>
    showErrors && errors[key] ? <small className="field-error">{errors[key]}</small> : null
  const text = search.trim().toLowerCase()
  const availableSkills = skillList.filter(
    (skill) => skill.enabled !== false || draft.skills.includes(skill.id),
  )
  const shownChats = chatList
    .filter((chat) => !text || (chat.name + ' ' + chat.peerId + ' ' + chat.account + ' ' + chat.platform).toLowerCase().includes(text))
    .sort((a, b) => (a.name || a.peerId).localeCompare(b.name || b.peerId))

  const defaultModelId = () => {
    const enabled = modelList.find((item) => item.enabled)
    return (enabled || modelList[0])?.id || ''
  }
  const loadChat = (chat: Chat) => {
    if (busy || savingRef.current) return
    if (chatKey(chat) === selectedKey) return
    if (selectedKey && dirty && !window.confirm(t('放弃未保存的修改？', 'Discard unsaved changes?'))) return
    const record = findChatConfig(chatRecords, chat)
    const modelId = record ? parseChatDetail(record).modelId || defaultModelId() : defaultModelId()
    const nextModel = modelList.find((item) => item.id === modelId)
    const next = record ? draftFromChatRecord(record, nextModel) : emptyChatDraft(modelId, nextModel)
    setSelectedKey(chatKey(chat))
    setDraft(next)
    setInitial(next)
    setShowErrors(false)
  }
  const update = (patch: Partial<AiChatDraft>) => setDraft((current) => ({ ...current, ...patch }))
  const changeModel = (modelId: string) => {
    const next = modelList.find((item) => item.id === modelId)
    setDraft((current) => withModel({ ...current, modelId }, next))
  }
  const toggleOverride = (key: AiSamplingKey, checked: boolean) =>
    setDraft((current) => ({ ...current, overrides: { ...current.overrides, [key]: checked } }))
  const setValue = (key: AiSamplingKey, value: number) =>
    setDraft((current) => ({ ...current, values: { ...current.values, [key]: value } }))

  const save = () => {
    if (!selectedChat || savingRef.current) return
    setShowErrors(true)
    if (Object.keys(errors).length) {
      void message.error(t('请先修正标出的配置项', 'Fix the highlighted fields first'))
      return
    }
    const targetKey = chatKey(selectedChat)
    const targetDraft = draft
    const payload = buildAiChatPayload(selectedChat, targetDraft)
    const existing = selectedRecord
    savingRef.current = true
    void run(async () => {
      try {
        const saved = existing
          ? await api<AiChatRecord>('records/ai-chats/' + id(existing.id), 'PUT', {
              kind: 'ai-chats',
              name: payload.name,
              detail: payload.detail,
              enabled: payload.enabled,
            })
          : await api<AiChatRecord>('records', 'POST', {
              kind: 'ai-chats',
              name: payload.name,
              detail: payload.detail,
              enabled: payload.enabled,
            })
        setChatRecords(
          existing ? chatRecords.map((item) => (item.id === saved.id ? saved : item)) : [...chatRecords, saved],
        )
        if (selectedKeyRef.current === targetKey) {
          setInitial(targetDraft)
          setShowErrors(false)
        }
        void message.success(t('已保存', 'Saved'))
      } finally {
        savingRef.current = false
      }
    })
  }

  return (
    <div className="ai-chat-layout">
      <Panel
        className="ai-chat-sidebar"
        title={t('群聊', 'Group chats')}
        extra={<Tag>{shownChats.length}</Tag>}
      >
        <Input
          allowClear
          value={search}
          disabled={busy}
          placeholder={t('搜索群名、群号或账号', 'Search name, ID or account')}
          aria-label={t('搜索群聊', 'Search group chats')}
          onChange={(e) => setSearch(e.target.value)}
        />
        {shownChats.length ? (
          <div className="ai-group-list">
            {shownChats.map((chat) => {
              const record = findChatConfig(chatRecords, chat)
              const active = chatKey(chat) === selectedKey
              return (
                <button
                  type="button"
                  key={chatKey(chat)}
                  className={'ai-group-item' + (active ? ' is-active' : '')}
                  aria-pressed={active}
                  disabled={busy}
                  onClick={() => loadChat(chat)}
                >
                  <span className="ai-group-main">
                    <b>{chat.name || chat.peerId}</b>
                    <small>
                      {chat.account} · {chat.platform} · {chat.peerId}
                    </small>
                  </span>
                  <Tag color={record ? (record.enabled ? 'green' : 'default') : 'default'}>
                    {record
                      ? record.enabled
                        ? t('已启用', 'Enabled')
                        : t('已停用', 'Disabled')
                      : t('未配置', 'Not set')}
                  </Tag>
                </button>
              )
            })}
          </div>
        ) : (
          <Blank
            text={
              chatList.length
                ? t('没有匹配的群聊', 'No matching group chats')
                : t(
                    '还没有群聊。请先在适配器 · 群聊管理中连接账号并发现群聊。',
                    'No group chats yet. Connect an account and discover chats under Adapters · Group chats first.',
                  )
            }
          />
        )}
        {!chatList.length && (
          <Button block href="#/groups">
            {t('前往群聊管理', 'Go to group chats')}
          </Button>
        )}
      </Panel>

      {!selectedChat ? (
        <Panel className="ai-chat-config" title={t('AI 对话', 'AI chat')}>
          <Alert
            type="info"
            showIcon
            title={t(
              '当前仅保存群聊 AI 对话配置，模型调用运行时尚未接入。',
              'Only per-chat AI configuration is stored for now; the model calling runtime is not wired up yet.',
            )}
          />
          <Blank
            text={t(
              '从左侧选择一个群聊后配置该群的 AI 对话。',
              'Select a group chat on the left to configure AI chat for it.',
            )}
          />
        </Panel>
      ) : (
        <Panel
          className="ai-chat-config"
          title={selectedChat.name || selectedChat.peerId}
          extra={
            <label className="ai-switch-label">
              <Switch
                checked={draft.enabled}
                disabled={busy}
                aria-label={t('启用该群聊的 AI 对话', 'Enable AI chat for this chat')}
                onChange={(enabled) => update({ enabled })}
              />
              <span>{draft.enabled ? t('已启用', 'Enabled') : t('未启用', 'Disabled')}</span>
            </label>
          }
        >
          <div className="ai-chat-meta">
            <Tag>{selectedChat.peerType}</Tag>
            <small>
              {selectedChat.account} · {selectedChat.platform} · {selectedChat.peerId}
            </small>
          </div>
          <Alert
            type="info"
            showIcon
            title={t(
              '当前仅保存群聊 AI 对话配置，模型调用运行时尚未接入。',
              'Only per-chat AI configuration is stored for now; the model calling runtime is not wired up yet.',
            )}
          />
          <div className="stack ai-chat-form">
            <div className="form-section">
              <h3>{t('模型', 'Model')}</h3>
              <label>
                {t('选择模型', 'Select a model')}
                <Select
                  value={draft.modelId || undefined}
                  disabled={busy || !modelList.length}
                  placeholder={
                    modelList.length
                      ? t('选择模型', 'Select a model')
                      : t('请先添加供应商和模型', 'Add a provider and model first')
                  }
                  aria-label={t('模型', 'Model')}
                  status={showErrors && errors.modelId ? 'error' : undefined}
                  onChange={(value: string) => changeModel(value)}
                  options={modelList.map((item) => {
                    const owner = providerOf(item)
                    const summary = owner ? providerSummary(owner) : undefined
                    return {
                      value: item.id,
                      label: (
                        <span className="provider-option">
                          <ProviderLogo provider={summary?.provider || 'custom'} />
                          <span>
                            {item.name} · {modelDetailOf(item).model || '—'}
                          </span>
                        </span>
                      ),
                    }
                  })}
                />
                {fieldError('modelId')}
                {model && providerModel ? (
                  <small className="field-help">
                    {providerModel.label} · {modelDetailInfo.model || '—'} · {providerModel.baseUrl || '—'}
                  </small>
                ) : (
                  <small className="field-help">
                    {t(
                      '模型来自“AI 模型配置”页（供应商下的模型）；每个群聊独立选择要使用的模型。',
                      'Models come from the AI model settings page (models under providers); each group chat chooses its own model.',
                    )}
                  </small>
                )}
                {draft.modelId && !model && (
                  <small className="field-error">
                    {t(
                      '引用的模型已不存在，请重新选择模型。',
                      'The referenced model no longer exists; choose another model.',
                    )}
                  </small>
                )}
              </label>
              {!modelList.length && (
                <Alert
                  type="warning"
                  showIcon
                  title={t(
                    '还没有模型，请先到 AI 模型配置添加供应商和模型。',
                    'No model configured yet. Add a provider and a model under AI model settings first.',
                  )}
                  action={<Button href="#/ai-models">{t('去配置', 'Configure')}</Button>}
                />
              )}
            </div>

            <div className="form-section">
              <h3>{t('系统提示词', 'System prompt')}</h3>
              <label>
                {t('本群系统提示词', 'Group system prompt')}
                <Input.TextArea
                  rows={5}
                  disabled={busy}
                  value={draft.systemPrompt}
                  placeholder={t(
                    '例如：你负责在本群内解答游戏相关问题，回答要简短友好。',
                    'e.g. You answer game-related questions in this group. Keep replies short and friendly.',
                  )}
                  aria-label={t('系统提示词', 'System prompt')}
                  onChange={(e) => update({ systemPrompt: e.target.value })}
                />
                {fieldError('systemPrompt')}
                <small className="field-help">
                  {t(
                    '本页的系统提示词按群聊独立保存；所选模型在“AI 模型配置”中的系统提示词作为通用提示词，可按下方方式覆盖或追加。',
                    'The prompt here is stored per group chat; the system prompt in the selected model configuration is the general prompt, overridden or appended below.',
                  )}
                </small>
              </label>
              <div className="ai-prompt-mode">
                <b>{t('与通用系统提示词的关系', 'Relation to the general system prompt')}</b>
                <Radio.Group
                  disabled={busy}
                  value={draft.systemPromptMode}
                  aria-label={t('系统提示词模式', 'System prompt mode')}
                  onChange={(e) => update({ systemPromptMode: e.target.value as PromptMode })}
                  options={[
                    { value: 'override', label: t('覆盖通用提示词', 'Override the general prompt') },
                    { value: 'append', label: t('追加到通用提示词之后', 'Append after the general prompt') },
                  ]}
                />
                <small className="field-help">
                  {draft.systemPromptMode === 'override'
                    ? t(
                        '覆盖：本群仅使用上方系统提示词，所选模型的通用系统提示词不生效。',
                        'Override: only the prompt above is used in this group; the selected model’s general system prompt is ignored.',
                      )
                    : t(
                        '追加：在所选模型的通用系统提示词之后追加上方内容；上方留空时等同于使用通用系统提示词。',
                        'Append: the prompt above is added after the selected model’s general system prompt; leave it empty to use the general prompt as-is.',
                      )}
                </small>
              </div>
              <div className="ai-prompt-source">
                <b>
                  {t(
                    '通用系统提示词（来自所选模型配置）',
                    'General system prompt (from the selected model configuration)',
                  )}
                </b>
                <p>
                  {!model
                    ? t('选择模型后显示其通用系统提示词。', 'Select a model to see its general system prompt.')
                    : genericPrompt
                      ? genericPrompt
                      : t('所选模型未配置通用系统提示词。', 'The selected model has no general system prompt.')}
                </p>
              </div>
            </div>

            <div className="form-section">
              <h3>{t('启用的 Skill', 'Enabled skills')}</h3>
              <label>
                {t('启用的 Skill', 'Enabled skills')}
                <Select
                  mode="multiple"
                  allowClear
                  disabled={busy || !availableSkills.length}
                  value={draft.skills}
                  placeholder={
                    availableSkills.length
                      ? t('选择该群启用的 Skill', 'Select skills enabled for this group')
                      : t('暂无可用 Skill', 'No skills available')
                  }
                  aria-label={t('启用的 Skill', 'Enabled skills')}
                  onChange={(skills: string[]) => update({ skills })}
                  options={availableSkills.map((skill) => ({
                    value: skill.id,
                    label:
                      skill.name +
                      (skill.enabled === false ? t('（未启用）', ' (disabled)') : ''),
                  }))}
                />
                {fieldError('skills')}
                <small className="field-help">
                  {availableSkills.length
                    ? t(
                        '仅在该群启用选中的 Skill；未选择则不启用任何 Skill。',
                        'Only the selected skills are enabled for this group; leave empty to enable none.',
                      )
                    : t(
                        '暂无可用 Skill，请先到 Skill 配置页添加并启用。',
                        'No skills available yet. Add and enable skills on the Skills page first.',
                      )}
                </small>
              </label>
            </div>

            <div className="form-section">
              <h3>{t('消息前缀', 'Message prefix')}</h3>
              <label>
                {t('触发前缀', 'Trigger prefix')}
                <Input
                  disabled={busy}
                  value={draft.messagePrefix}
                  maxLength={30}
                  placeholder={t('例如 ai 或 bot', 'e.g. ai or bot')}
                  aria-label={t('消息前缀', 'Message prefix')}
                  status={showErrors && errors.messagePrefix ? 'error' : undefined}
                  onChange={(e) => update({ messagePrefix: e.target.value })}
                />
                {fieldError('messagePrefix')}
                <small className="field-help">
                  {t(
                    '群消息以此前缀开头时触发 AI 对话，例如 ai 或 bot；不能包含空格。留空表示不使用消息前缀触发。',
                    'Messages starting with this prefix trigger AI chat, e.g. ai or bot; spaces are not allowed. Leave empty to not use a message prefix.',
                  )}
                </small>
              </label>
            </div>

            <div className="form-section">
              <h3>{t('上下文', 'Context')}</h3>
              <label>
                {t('最大上下文轮数', 'Max context rounds')}
                <InputNumber
                  controls
                  precision={0}
                  min={aiContextRounds.min}
                  max={aiContextRounds.max}
                  step={1}
                  disabled={busy}
                  value={draft.maxContextRounds}
                  aria-label={t('最大上下文轮数', 'Max context rounds')}
                  status={showErrors && errors.maxContextRounds ? 'error' : undefined}
                  onChange={(value) => update({ maxContextRounds: Number(value ?? 0) })}
                />
                {fieldError('maxContextRounds')}
                <small className="field-help">
                  {draft.maxContextRounds === 0
                    ? t(
                        '当前为 0：每次对话都是新对话，不携带历史上下文。',
                        'Currently 0: every message starts a new conversation without history.',
                      )
                    : draft.maxContextRounds === -1
                      ? t('当前为 -1：不限制上下文轮数。', 'Currently -1: unlimited context rounds.')
                      : t(
                          `当前保留最近 ${draft.maxContextRounds} 轮对话作为上下文。`,
                          `Currently keeps the latest ${draft.maxContextRounds} rounds as context.`,
                        )}{' '}
                  {t(
                    '0 为每次新对话，-1 为无上限，正整数为保留的最近轮数。',
                    '0 starts a new conversation each time, -1 is unlimited, and a positive integer keeps that many recent rounds.',
                  )}
                </small>
              </label>
            </div>

            <div className="form-section">
              <h3>{t('参数覆盖', 'Parameter overrides')}</h3>
              <small className="field-help">
                {t(
                  '默认沿用所选模型配置中的采样参数；勾选某项后，本群使用此处填写的数值覆盖全局设置。未勾选的参数不会随配置保存。',
                  'Sampling parameters from the selected model configuration are used by default; check an item to override it for this group only. Unchecked parameters are not stored with this configuration.',
                )}
              </small>
              <div className="ai-override-grid">
                {aiSamplingFields.map((meta) => {
                  const label = t(meta.zh, meta.en)
                  const on = draft.overrides[meta.key]
                  return (
                    <div className={'ai-override-field' + (on ? ' is-on' : '')} key={meta.key}>
                      <Checkbox
                        checked={on}
                        disabled={busy}
                        onChange={(e) => toggleOverride(meta.key, e.target.checked)}
                      >
                        {t('覆盖', 'Override')} {label}
                      </Checkbox>
                      <InputNumber
                        controls
                        disabled={busy || !on}
                        min={meta.min}
                        max={meta.max}
                        step={meta.step}
                        precision={meta.precision}
                        value={on ? draft.values[meta.key] : inherited.values[meta.key]}
                        aria-label={label}
                        status={showErrors && errors[meta.key] ? 'error' : undefined}
                        onChange={(value) => setValue(meta.key, Number(value ?? 0))}
                      />
                      {fieldError(meta.key)}
                      <small className="field-help">
                        {t(meta.zhHelp, meta.enHelp)}{' '}
                        {on
                          ? t('已对本群覆盖该参数。', 'Overridden for this group.')
                          : inherited.fromModel
                            ? t('未覆盖，沿用模型配置。', 'Not overridden; inherited from the model configuration.')
                            : t(
                                '未覆盖，沿用模型配置或提供商默认参数。',
                                'Not overridden; the model configuration or provider defaults apply.',
                              )}
                      </small>
                    </div>
                  )
                })}
              </div>
            </div>

            <div className="row ai-form-actions">
              <Button type="primary" icon={<SaveOutlined />} loading={busy} onClick={save}>
                {t('保存', 'Save')}
              </Button>
              <Button
                disabled={busy || !dirty}
                onClick={() => {
                  setDraft(initial)
                  setShowErrors(false)
                }}
              >
                {t('取消修改', 'Discard changes')}
              </Button>
              {selectedRecord && (
                <Confirm
                  icon={<DeleteOutlined />}
                  label={t('删除配置', 'Delete configuration') + ' ' + (selectedChat.name || selectedChat.peerId)}
                  question={t(
                    '删除该群聊的 AI 对话配置？删除后本群恢复为未配置状态。',
                    'Delete the AI chat configuration for this group? The group will return to the unconfigured state.',
                  )}
                  action={async () => {
                    await api('records/ai-chats/' + id(selectedRecord.id), 'DELETE')
                    setChatRecords(chatRecords.filter((item) => item.id !== selectedRecord.id))
                    const nextId = defaultModelId()
                    const next = emptyChatDraft(
                      nextId,
                      modelList.find((item) => item.id === nextId),
                    )
                    setDraft(next)
                    setInitial(next)
                    setShowErrors(false)
                    void message.success(t('已删除', 'Deleted'))
                  }}
                />
              )}
            </div>
          </div>
        </Panel>
      )}
    </div>
  )
}

export default function AiChats() {
  const chats = useData<Chat[]>('chats')
  const records = useData<AiChatRecord[]>('records?kind=ai-chats')
  const models = useData<AiModelRecord[]>('records?kind=ai-models')
  const providers = useData<AiProviderRecord[]>('records?kind=ai-providers')
  const skills = useData<AiSkillRecord[]>('records?kind=ai-skills')
  return (
    <Load query={chats}>
      {(chatList) => (
        <Load query={records}>
          {(chatRecords) => (
            <Load query={models}>
              {(modelList) => (
                <Load query={providers}>
                  {(providerList) => (
                    <Load query={skills}>
                      {(skillList) => (
                        <Workspace
                          chatList={chatList}
                          chatRecords={chatRecords}
                          modelList={modelList}
                          providerList={providerList}
                          skillList={skillList}
                          setChatRecords={(items) => records.setData(items)}
                        />
                      )}
                    </Load>
                  )}
                </Load>
              )}
            </Load>
          )}
        </Load>
      )}
    </Load>
  )
}
