import { useEffect, useRef, useState } from 'react'
import { Alert, App, Button, Input, InputNumber, Select, Switch, Tag } from 'antd'
import { CloudDownloadOutlined, DeleteOutlined, PlusOutlined, SaveOutlined } from '@ant-design/icons'
import { api, Blank, Confirm, id, Load, Panel, useAction, useData, useText } from './common'
import {
  aiModelParameters,
  aiProviders,
  buildModelPayload,
  buildProviderPayload,
  customProvider,
  emptyModelDraft,
  emptyProviderDraft,
  modelDetailOf,
  modelDraftFromRecord,
  ProviderLogo,
  providerDetailOf,
  providerDraftFromRecord,
  providerOption,
  providerSummary,
  validateModelDraft,
  validateProviderDraft,
  type AiModelDraft,
  type AiModelRecord,
  type AiParameterDraft,
  type AiParameterKey,
  type AiProviderDraft,
  type AiProviderRecord,
} from './aiProviders'

function useDirty(dirty: boolean) {
  const t = useText()
  useEffect(() => {
    if (!dirty) return
    const before = (e: BeforeUnloadEvent) => {
      e.preventDefault()
      e.returnValue = true
    }
    const current = location.href
    const change = (e: HashChangeEvent) => {
      if (!window.confirm(t('放弃未保存的修改？', 'Discard unsaved changes?'))) {
        e.stopImmediatePropagation()
        history.replaceState(null, '', current)
      }
    }
    window.addEventListener('beforeunload', before)
    window.addEventListener('hashchange', change, true)
    return () => {
      window.removeEventListener('beforeunload', before)
      window.removeEventListener('hashchange', change, true)
    }
  }, [dirty, t])
}

type Selection =
  | { kind: 'provider'; id: string }
  | { kind: 'new-provider' }
  | { kind: 'model'; id: string }
  | { kind: 'new-model'; providerId: string }

const sameSelection = (a: Selection | null, b: Selection | null) => JSON.stringify(a) === JSON.stringify(b)

function Workspace({
  providers,
  models,
  setProviders,
  setModels,
}: {
  providers: AiProviderRecord[]
  models: AiModelRecord[]
  setProviders: (items: AiProviderRecord[]) => void
  setModels: (items: AiModelRecord[]) => void
}) {
  const t = useText()
  const { message } = App.useApp()
  const { run, busy } = useAction()
  const [selection, setSelection] = useState<Selection | null>(null)
  const [providerDraft, setProviderDraft] = useState<AiProviderDraft>(() => emptyProviderDraft())
  const [providerInitial, setProviderInitial] = useState<AiProviderDraft>(() => emptyProviderDraft())
  const [modelDraft, setModelDraft] = useState<AiModelDraft>(() => emptyModelDraft())
  const [modelInitial, setModelInitial] = useState<AiModelDraft>(() => emptyModelDraft())
  const [modelOptions, setModelOptions] = useState<string[]>([])
  const [fetchingModels, setFetchingModels] = useState(false)
  const modelFetchVersion = useRef(0)
  const [showErrors, setShowErrors] = useState(false)

  const providerForm = selection?.kind === 'provider' || selection?.kind === 'new-provider'
  const modelForm = selection?.kind === 'model' || selection?.kind === 'new-model'
  const activeProvider = selection?.kind === 'provider' ? providers.find((item) => item.id === selection.id) : undefined
  const activeModel = selection?.kind === 'model' ? models.find((item) => item.id === selection.id) : undefined
  const dirty = providerForm
    ? JSON.stringify(providerDraft) !== JSON.stringify(providerInitial)
    : modelForm
      ? JSON.stringify(modelDraft) !== JSON.stringify(modelInitial)
      : false
  useDirty(dirty)

  const applySelection = (next: Selection | null) => {
    setSelection(next)
    setShowErrors(false)
    modelFetchVersion.current++
    setModelOptions([])
    setFetchingModels(false)
    if (!next) return
    if (next.kind === 'new-provider') {
      const nextDraft = emptyProviderDraft()
      setProviderDraft(nextDraft)
      setProviderInitial(nextDraft)
    } else if (next.kind === 'provider') {
      const record = providers.find((item) => item.id === next.id)
      if (!record) return
      const nextDraft = providerDraftFromRecord(record)
      setProviderDraft(nextDraft)
      setProviderInitial(nextDraft)
    } else if (next.kind === 'new-model') {
      const nextDraft = emptyModelDraft(next.providerId)
      setModelDraft(nextDraft)
      setModelInitial(nextDraft)
    } else {
      const record = models.find((item) => item.id === next.id)
      if (!record) return
      const nextDraft = modelDraftFromRecord(record)
      setModelDraft(nextDraft)
      setModelInitial(nextDraft)
    }
  }
  const select = (next: Selection | null) => {
    if (sameSelection(selection, next)) return
    if (dirty && !window.confirm(t('放弃未保存的修改？', 'Discard unsaved changes?'))) return
    applySelection(next)
  }
  const updateProvider = (patch: Partial<AiProviderDraft>) =>
    setProviderDraft((current) => ({ ...current, ...patch }))
  const updateModel = (patch: Partial<AiModelDraft>) => setModelDraft((current) => ({ ...current, ...patch }))
  const updateParameter = (key: AiParameterKey, patch: Partial<AiParameterDraft>) =>
    setModelDraft((current) => ({
      ...current,
      parameters: { ...current.parameters, [key]: { ...current.parameters[key], ...patch } },
    }))

  const fetchModels = () => {
    const providerId = modelDraft.providerId
    if (!providerId || fetchingModels) return
    const version = ++modelFetchVersion.current
    setFetchingModels(true)
    void (async () => {
      try {
        const result = await api<{ models?: unknown }>('ai/providers/' + id(providerId) + '/models')
        if (version !== modelFetchVersion.current) return
        const items = Array.isArray(result?.models)
          ? result.models.filter((value): value is string => typeof value === 'string')
          : []
        setModelOptions(items)
        if (items.length === 0) {
          void message.warning(t('未获取到可用模型', 'No models returned'))
        } else {
          void message.success(t(`已获取 ${items.length} 个模型`, `Fetched ${items.length} model(s)`))
        }
      } catch (e) {
        if (version !== modelFetchVersion.current) return
        void message.error(e instanceof Error ? e.message : t('获取模型失败', 'Failed to fetch models'))
      } finally {
        if (version === modelFetchVersion.current) setFetchingModels(false)
      }
    })()
  }

  const toggleModel = (model: AiModelRecord, enabled: boolean) =>
    run(async () => {
      const saved = await api<AiModelRecord>('records/ai-models/' + id(model.id), 'PUT', {
        kind: 'ai-models',
        name: model.name,
        detail: model.detail,
        enabled,
      })
      setModels(models.map((item) => (item.id === saved.id ? saved : item)))
    })

  const providerErrors = validateProviderDraft(providerDraft, t)
  const modelErrors = validateModelDraft(modelDraft, t)
  const providerFieldError = (key: string) =>
    showErrors && providerErrors[key] ? <small className="field-error">{providerErrors[key]}</small> : null
  const modelFieldError = (key: string) =>
    showErrors && modelErrors[key] ? <small className="field-error">{modelErrors[key]}</small> : null

  const saveProvider = () => {
    setShowErrors(true)
    if (Object.keys(providerErrors).length) {
      void message.error(t('请先修正标出的配置项', 'Fix the highlighted fields first'))
      return
    }
    const payload = buildProviderPayload(providerDraft)
    const existing = selection?.kind === 'provider' ? providers.find((item) => item.id === selection.id) : undefined
    void run(async () => {
      const saved = existing
        ? await api<AiProviderRecord>('records/ai-providers/' + id(existing.id), 'PUT', {
            kind: 'ai-providers',
            name: payload.name,
            detail: payload.detail,
            enabled: existing.enabled,
          })
        : await api<AiProviderRecord>('records', 'POST', {
            kind: 'ai-providers',
            name: payload.name,
            detail: payload.detail,
            enabled: true,
          })
      setProviders(existing ? providers.map((item) => (item.id === saved.id ? saved : item)) : [...providers, saved])
      const nextDraft: AiProviderDraft = {
        ...providerDraft,
        name: payload.name,
        apiKey: '',
        clearApiKey: false,
        apiKeyConfigured: providerDetailOf(saved).apiKeyConfigured === true,
      }
      setProviderDraft(nextDraft)
      setProviderInitial(nextDraft)
      setSelection({ kind: 'provider', id: saved.id })
      setShowErrors(false)
      void message.success(t('已保存', 'Saved'))
    })
  }

  const saveModel = () => {
    setShowErrors(true)
    if (Object.keys(modelErrors).length) {
      void message.error(t('请先修正标出的配置项', 'Fix the highlighted fields first'))
      return
    }
    const payload = buildModelPayload(modelDraft)
    const existing = selection?.kind === 'model' ? models.find((item) => item.id === selection.id) : undefined
    void run(async () => {
      const saved = existing
        ? await api<AiModelRecord>('records/ai-models/' + id(existing.id), 'PUT', {
            kind: 'ai-models',
            name: payload.name,
            detail: payload.detail,
            enabled: existing.enabled,
          })
        : await api<AiModelRecord>('records', 'POST', {
            kind: 'ai-models',
            name: payload.name,
            detail: payload.detail,
            enabled: true,
          })
      setModels(existing ? models.map((item) => (item.id === saved.id ? saved : item)) : [...models, saved])
      const nextDraft: AiModelDraft = { ...modelDraft, name: payload.name, model: modelDraft.model.trim() }
      setModelDraft(nextDraft)
      setModelInitial(nextDraft)
      setSelection({ kind: 'model', id: saved.id })
      setShowErrors(false)
      void message.success(t('已保存', 'Saved'))
    })
  }

  const providerIsCustom = providerDraft.provider === 'custom'
  const providerPreset = providerOption(providerDraft.provider)
  const providerOptions = [...aiProviders, customProvider]
  const providerSelectOptions =
    providerIsCustom || providerPreset
      ? providerOptions
      : [
          ...providerOptions.slice(0, -1),
          {
            key: providerDraft.provider,
            label: providerDraft.provider,
            baseUrl: '',
            color: '#6b7280',
            mark: '',
          },
          customProvider,
        ]
  const editingProvider = selection?.kind === 'provider' ? activeProvider : undefined
  const linkedModels = editingProvider
    ? models.filter((item) => modelDetailOf(item).providerId === editingProvider.id)
    : []

  const modelProvider =
    selection?.kind === 'model' || selection?.kind === 'new-model'
      ? providers.find((item) => item.id === modelDraft.providerId)
      : undefined
  const modelProviderInfo = modelProvider ? providerSummary(modelProvider) : undefined
  const editingModel = selection?.kind === 'model' ? activeModel : undefined

  return (
    <div className="ai-models-layout">
      <Panel
        className="ai-models-sidebar"
        title={t('供应商与模型', 'Providers & models')}
        extra={<Tag>{providers.length}</Tag>}
      >
        <Button
          type="primary"
          icon={<PlusOutlined />}
          block
          disabled={busy}
          onClick={() => select({ kind: 'new-provider' })}
        >
          {t('添加供应商', 'Add provider')}
        </Button>
        {providers.length ? (
          <div className="ai-sidebar-list">
            {providers.map((provider) => {
              const summary = providerSummary(provider)
              const providerModels = models.filter((item) => modelDetailOf(item).providerId === provider.id)
              const active = selection?.kind === 'provider' && selection.id === provider.id
              const creatingModel = selection?.kind === 'new-model' && selection.providerId === provider.id
              return (
                <div className="ai-provider-group" key={provider.id}>
                  <div className={'ai-provider-row' + (active ? ' is-active' : '')}>
                    <button
                      type="button"
                      className="ai-node-select"
                      aria-pressed={active}
                      onClick={() => select({ kind: 'provider', id: provider.id })}
                    >
                      <ProviderLogo provider={summary.provider} />
                      <span className="ai-node-main">
                        <b>{provider.name}</b>
                        <small>
                          {summary.label} · {summary.baseUrl || '—'}
                        </small>
                      </span>
                    </button>
                    <Button
                      type="text"
                      size="small"
                      icon={<PlusOutlined />}
                      disabled={busy}
                      aria-label={t('为供应商添加模型', 'Add model for provider') + ' ' + provider.name}
                      title={t('添加模型', 'Add model')}
                      onClick={() => select({ kind: 'new-model', providerId: provider.id })}
                    />
                  </div>
                  {providerModels.length > 0 || creatingModel ? (
                    <div className="ai-model-list">
                      {providerModels.map((model) => {
                        const detail = modelDetailOf(model)
                        const selected = selection?.kind === 'model' && selection.id === model.id
                        return (
                          <div className={'ai-model-item' + (selected ? ' is-active' : '')} key={model.id}>
                            <button
                              type="button"
                              className="ai-node-select ai-model-select"
                              aria-pressed={selected}
                              onClick={() => select({ kind: 'model', id: model.id })}
                            >
                              <span className="ai-node-main">
                                <b>{model.name}</b>
                                <small>{detail.model || '—'}</small>
                              </span>
                            </button>
                            <Switch
                              size="small"
                              checked={model.enabled}
                              disabled={busy}
                              aria-label={t('启用模型', 'Enable model') + ' ' + model.name}
                              onChange={(checked) => toggleModel(model, checked)}
                            />
                          </div>
                        )
                      })}
                      {creatingModel && (
                        <div className="ai-model-item is-active is-placeholder">
                          <span className="ai-node-main">
                            <b>{t('新模型', 'New model')}</b>
                            <small>{t('正在配置', 'Editing')}</small>
                          </span>
                        </div>
                      )}
                    </div>
                  ) : null}
                </div>
              )
            })}
          </div>
        ) : (
          <Blank
            text={t(
              '还没有供应商，点击“添加供应商”开始配置。',
              'No providers yet. Click “Add provider” to start.',
            )}
          />
        )}
      </Panel>

      {!selection ? (
        <Panel className="ai-config-panel" title={t('AI 模型配置', 'AI model settings')}>
          <Alert
            type="info"
            showIcon
            title={t(
              '当前仅保存供应商与模型配置，模型调用运行时尚未接入。',
              'Only provider and model configuration is stored for now; the model calling runtime is not wired up yet.',
            )}
          />
          <Blank
            text={t(
              '从左侧选择供应商或模型进行配置，或先添加供应商。',
              'Select a provider or model on the left, or add a provider first.',
            )}
          />
        </Panel>
      ) : providerForm ? (
        <Panel
          className="ai-config-panel"
          title={editingProvider ? editingProvider.name : t('添加供应商', 'Add provider')}
        >
          <div className="stack ai-config-form">
            <Alert
              type="info"
              showIcon
              title={t(
                '先配置供应商的名称、API 地址与密钥，再为其添加模型。',
                'Configure the provider name, API URL and key first, then add models under it.',
              )}
            />
            <div className="form-section">
              <h3>{t('基本信息', 'Basic information')}</h3>
              <label>
                {t('供应商名称', 'Provider name')}
                <Input
                  disabled={busy}
                  value={providerDraft.name}
                  placeholder={t('例如：OpenAI 官方账号', 'e.g. OpenAI account')}
                  aria-label={t('供应商名称', 'Provider name')}
                  onChange={(e) => updateProvider({ name: e.target.value })}
                />
                {providerFieldError('name')}
                <small className="field-help">
                  {t(
                    '在左侧列表与模型的所属供应商中显示。',
                    'Shown in the sidebar and as the model’s provider.',
                  )}
                </small>
              </label>
            </div>

            <div className="form-section">
              <h3>{t('API 接入', 'API access')}</h3>
              <label>
                {t('API 地址', 'API address')}
                <div className="ai-address-row">
                  <Select
                    showSearch
                    disabled={busy}
                    value={providerDraft.provider}
                    aria-label={t('提供商类型', 'Provider type')}
                    filterOption={(input, option) => {
                      const preset = providerSelectOptions.find((item) => item.key === option?.value)
                      return (preset?.label || '').toLowerCase().includes(input.trim().toLowerCase())
                    }}
                    onChange={(key: string) =>
                      updateProvider({ provider: key, baseUrl: providerOption(key)?.baseUrl || '' })
                    }
                    options={providerSelectOptions.map((item) => ({
                      value: item.key,
                      label: (
                        <span className="provider-option">
                          <ProviderLogo provider={item.key} />
                          <span>{item.label}</span>
                        </span>
                      ),
                    }))}
                  />
                  {providerIsCustom ? (
                    <Input
                      disabled={busy}
                      value={providerDraft.baseUrl}
                      status={showErrors && providerErrors.baseUrl ? 'error' : undefined}
                      placeholder="https://api.example.com/v1"
                      aria-label={t('自定义 API 地址', 'Custom API address')}
                      onChange={(e) => updateProvider({ baseUrl: e.target.value })}
                    />
                  ) : (
                    <Input
                      readOnly
                      value={providerDraft.baseUrl || providerPreset?.baseUrl || ''}
                      aria-label={t('API 地址', 'API address')}
                      className="ai-address-readonly"
                    />
                  )}
                </div>
                {providerFieldError('baseUrl')}
                <small className="field-help">
                  {providerIsCustom
                    ? t(
                        '仅支持 OpenAI 兼容 API，地址只填写到 /v1 路径，例如 https://api.example.com/v1。',
                        'Only OpenAI-compatible APIs are supported; enter the address up to the /v1 path, e.g. https://api.example.com/v1.',
                      )
                    : t(
                        '预置提供商的 OpenAI 兼容基础地址；如需其他地址请选择“自定义”。',
                        'OpenAI-compatible base URL for the preset provider; choose “Custom” for another address.',
                      )}
                </small>
              </label>
              <label>
                {t('API 密钥', 'API key')}
                {providerDraft.apiKeyConfigured && !providerDraft.clearApiKey && (
                  <Tag color="green" className="ai-key-tag">
                    {t('已配置', 'Configured')}
                  </Tag>
                )}
                <Input.Password
                  disabled={busy || providerDraft.clearApiKey}
                  value={providerDraft.apiKey}
                  autoComplete="new-password"
                  placeholder={
                    providerDraft.clearApiKey
                      ? t('保存后将清除已保存的密钥', 'The saved key will be cleared on save')
                      : providerDraft.apiKeyConfigured
                        ? t('已保存密钥，留空保持不变', 'Key saved; leave blank to keep it')
                        : t('粘贴 API 密钥（可选）', 'Paste API key (optional)')
                  }
                  aria-label={t('API 密钥', 'API key')}
                  onChange={(e) => updateProvider({ apiKey: e.target.value })}
                />
                {providerFieldError('apiKey')}
              </label>
              {providerDraft.apiKeyConfigured && (
                <Button
                  type="link"
                  size="small"
                  className="ai-key-clear"
                  disabled={busy}
                  onClick={() =>
                    updateProvider(
                      providerDraft.clearApiKey
                        ? { clearApiKey: false }
                        : { clearApiKey: true, apiKey: '' },
                    )
                  }
                >
                  {providerDraft.clearApiKey
                    ? t('撤销清除', 'Keep saved key')
                    : t('清除已保存的密钥', 'Clear saved key')}
                </Button>
              )}
              <small className="field-help">
                {t(
                  '密钥只保存在 Core 后端，保存后不再回显；无需密钥的兼容服务可以留空。',
                  'The key is stored on the Core server and is never returned again; leave blank for compatible services without auth.',
                )}
              </small>
            </div>

            <div className="row ai-form-actions">
              <Button type="primary" icon={<SaveOutlined />} loading={busy} onClick={saveProvider}>
                {t('保存', 'Save')}
              </Button>
              <Button
                disabled={busy || !dirty}
                onClick={() => {
                  setProviderDraft(providerInitial)
                  setShowErrors(false)
                }}
              >
                {t('取消修改', 'Discard changes')}
              </Button>
              {editingProvider && (
                <Confirm
                  icon={<DeleteOutlined />}
                  danger
                  disabled={busy || linkedModels.length > 0}
                  label={t('删除供应商', 'Delete provider') + ' ' + editingProvider.name}
                  question={t(
                    '删除该供应商？删除后无法恢复。',
                    'Delete this provider? This cannot be undone.',
                  )}
                  action={async () => {
                    await api('records/ai-providers/' + id(editingProvider.id), 'DELETE')
                    setProviders(providers.filter((item) => item.id !== editingProvider.id))
                    applySelection(null)
                    void message.success(t('已删除', 'Deleted'))
                  }}
                />
              )}
            </div>
            {editingProvider && linkedModels.length > 0 && (
              <small className="field-help">
                {t(
                  '该供应商下还有模型，删除前请先删除这些模型。',
                  'This provider still has models; delete them before removing the provider.',
                )}
              </small>
            )}
          </div>
        </Panel>
      ) : (
        <Panel
          className="ai-config-panel"
          title={editingModel ? modelDraft.name || editingModel.name : t('添加模型', 'Add model')}
        >
          <div className="stack ai-config-form">
            <Alert
              type="info"
              showIcon
              title={t(
                '当前仅保存模型配置，AI 对话与 AI 运维的调用运行时尚未接入。',
                'Only model configuration is stored for now; AI chat and AI operations runtime is not wired up yet.',
              )}
            />
            <div className="ai-model-provider">
              {modelProvider && modelProviderInfo ? (
                <>
                  <ProviderLogo provider={modelProviderInfo.provider} />
                  <div className="ai-node-main">
                    <b>{modelProvider.name}</b>
                    <small>
                      {modelProviderInfo.label} · {modelProviderInfo.baseUrl || '—'}
                    </small>
                  </div>
                  <Tag>{t('所属供应商', 'Provider')}</Tag>
                </>
              ) : (
                <small className="field-error">
                  {t(
                    '所属供应商不存在，请返回供应商列表重新添加模型。',
                    'The provider no longer exists; go back and add the model under an existing provider.',
                  )}
                </small>
              )}
            </div>

            <div className="form-section">
              <h3>{t('基本信息', 'Basic information')}</h3>
              <div className="fields">
                <label>
                  {t('模型名称', 'Model name')}
                  <div className="ai-model-name-row">
                    <Input
                      disabled={busy}
                      value={modelDraft.model}
                      placeholder="gpt-4o-mini"
                      aria-label={t('模型名称', 'Model name')}
                      onChange={(e) => updateModel({ model: e.target.value })}
                    />
                    <Button
                      icon={<CloudDownloadOutlined />}
                      loading={fetchingModels}
                      disabled={busy || !modelProvider}
                      onClick={fetchModels}
                    >
                      {t('获取模型', 'Fetch models')}
                    </Button>
                  </div>
                  {modelOptions.length > 0 && (
                    <Select
                      showSearch
                      allowClear
                      className="ai-model-option-select"
                      placeholder={t('选择获取到的模型', 'Choose a fetched model')}
                      aria-label={t('可用模型列表', 'Available models')}
                      value={modelOptions.includes(modelDraft.model.trim()) ? modelDraft.model.trim() : undefined}
                      options={modelOptions.map((name) => ({ value: name, label: name }))}
                      onChange={(value) => updateModel({ model: typeof value === 'string' ? value : '' })}
                    />
                  )}
                  {modelFieldError('model')}
                  <small className="field-help">
                    {t(
                      '发送给模型 API 的模型标识，例如 gpt-4o-mini。',
                      'The model identifier sent to the API, for example gpt-4o-mini.',
                    )}
                  </small>
                </label>
                <label>
                  {t('显示名称', 'Display name')}
                  <Input
                    disabled={busy}
                    value={modelDraft.name}
                    placeholder={t('在模型列表中显示的名称', 'Shown in the model list')}
                    aria-label={t('显示名称', 'Display name')}
                    onChange={(e) => updateModel({ name: e.target.value })}
                  />
                  {modelFieldError('name')}
                  <small className="field-help">
                    {t(
                      '在模型列表与 AI 对话的模型选择中显示的名称。',
                      'Name shown in the model list and AI chat model pickers.',
                    )}
                  </small>
                </label>
              </div>
            </div>

            <div className="form-section">
              <h3>{t('系统提示词', 'System prompt')}</h3>
              <label>
                {t('通用系统提示词', 'General system prompt')}
                <Input.TextArea
                  rows={5}
                  disabled={busy}
                  value={modelDraft.systemPrompt}
                  placeholder={t(
                    '例如：你是一名 Minecraft 服务器运维助手，回答要简洁并且先确认影响范围。',
                    'e.g. You are a Minecraft server operations assistant. Keep answers concise and confirm impact first.',
                  )}
                  aria-label={t('系统提示词', 'System prompt')}
                  onChange={(e) => updateModel({ systemPrompt: e.target.value })}
                />
                {modelFieldError('systemPrompt')}
                <small className="field-help">
                  {t(
                    '作为该模型的通用提示词；AI 对话中可为每个群聊独立设置系统提示词并选择覆盖或追加。',
                    'Used as the general prompt for this model; each group chat in AI chat can set its own prompt and override or append to it.',
                  )}
                </small>
              </label>
            </div>

            <div className="form-section">
              <h3>{t('参数配置', 'Parameters')}</h3>
              <small className="field-help">
                {t(
                  '每项采样参数可单独启用；未启用的参数不会随请求发送，使用提供商默认参数；重新启用后会恢复上次填写的数值。',
                  'Each sampling parameter can be enabled on its own; disabled parameters are not sent and provider defaults apply; enabling again restores the previous value.',
                )}
              </small>
              <div className="fields ai-parameter-grid">
                {aiModelParameters.map((meta) => {
                  const current = modelDraft.parameters[meta.key]
                  const label = t(meta.zh, meta.en)
                  return (
                    <div className={'ai-parameter-field' + (current.enabled ? '' : ' is-off')} key={meta.key}>
                      <div className="ai-parameter-head">
                        <b>{label}</b>
                        <Switch
                          size="small"
                          checked={current.enabled}
                          disabled={busy}
                          aria-label={t('启用 ' + label, 'Enable ' + meta.en)}
                          onChange={(enabled) => updateParameter(meta.key, { enabled })}
                        />
                      </div>
                      <InputNumber
                        controls
                        disabled={busy || !current.enabled}
                        min={meta.min}
                        max={meta.max}
                        step={meta.step}
                        precision={meta.precision}
                        value={current.enabled ? current.value : null}
                        placeholder={t('使用提供商默认', 'Provider default')}
                        aria-label={label}
                        status={showErrors && modelErrors[meta.key] ? 'error' : undefined}
                        onChange={(value) => updateParameter(meta.key, { value: Number(value ?? 0) })}
                      />
                      {modelFieldError(meta.key)}
                      <small className="field-help">
                        {t(meta.zhHelp, meta.enHelp)}{' '}
                        {current.enabled
                          ? t('已启用，会随请求发送。', 'Enabled and sent with requests.')
                          : t('未启用，使用提供商默认值。', 'Not enabled; the provider default applies.')}
                      </small>
                    </div>
                  )
                })}
              </div>
            </div>

            <div className="form-section">
              <h3>{t('请求控制', 'Request control')}</h3>
              <div className="ai-switch-row">
                <Switch
                  checked={modelDraft.stream}
                  disabled={busy}
                  aria-label={t('启用流式输出', 'Enable streaming')}
                  onChange={(stream) => updateModel({ stream })}
                />
                <div>
                  <b>{t('启用流式输出', 'Enable streaming')}</b>
                  <small className="field-help">
                    {t(
                      '开启后边生成边返回，避免长回答因等待超时中断；关闭后一次性返回完整结果。',
                      'Streams the reply as it is generated to avoid timeouts on long answers; turn off to receive the full reply at once.',
                    )}
                  </small>
                </div>
              </div>
              <div className="fields">
                <label>
                  {t('最大等待时间（秒）', 'Max wait time (seconds)')}
                  <InputNumber
                    controls
                    disabled={busy}
                    min={1}
                    max={600}
                    step={1}
                    precision={0}
                    value={modelDraft.timeoutSeconds}
                    aria-label={t('最大等待时间（秒）', 'Max wait time (seconds)')}
                    onChange={(value) => updateModel({ timeoutSeconds: Number(value ?? 0) })}
                  />
                  {modelFieldError('timeoutSeconds')}
                  <small className="field-help">
                    {t(
                      '单次请求的最长等待时间，超时后中断请求并按重试设置处理。范围 1–600 秒。',
                      'Longest wait for a single request; on timeout it aborts and follows the retry policy. Range 1–600 seconds.',
                    )}
                  </small>
                </label>
                <label>
                  {t('最大重试次数', 'Max retries')}
                  <InputNumber
                    controls
                    disabled={busy}
                    min={0}
                    max={10}
                    step={1}
                    precision={0}
                    value={modelDraft.maxRetries}
                    aria-label={t('最大重试次数', 'Max retries')}
                    onChange={(value) => updateModel({ maxRetries: Number(value ?? 0) })}
                  />
                  {modelFieldError('maxRetries')}
                  <small className="field-help">
                    {t(
                      '请求失败后的重试次数，0 表示不重试。范围 0–10。',
                      'Retries after a failed request; 0 means no retries. Range 0–10.',
                    )}
                  </small>
                </label>
              </div>
              <label>
                {t('禁止重试的 HTTP 状态码', 'HTTP status codes to never retry')}
                <Select
                  mode="tags"
                  disabled={busy || modelDraft.maxRetries === 0}
                  value={modelDraft.noRetryStatusCodes}
                  tokenSeparators={[',', ' ']}
                  placeholder={t('输入状态码后回车，例如 400', 'Type a status code and press Enter, e.g. 400')}
                  aria-label={t('禁止重试的 HTTP 状态码', 'HTTP status codes to never retry')}
                  onChange={(codes) => updateModel({ noRetryStatusCodes: codes.map(String) })}
                />
                {modelFieldError('noRetryStatusCodes')}
                <small className="field-help">
                  {modelDraft.maxRetries === 0
                    ? t(
                        '最大重试次数为 0，不会重试，状态码列表不生效。',
                        'Max retries is 0, so no retries happen and this list has no effect.',
                      )
                    : t(
                        '命中这些状态码时立即失败、不再重试（例如 400、401、403、404、422）。',
                        'Fail immediately without retrying on these status codes (e.g. 400, 401, 403, 404, 422).',
                      )}
                </small>
              </label>
            </div>

            <div className="form-section">
              <h3>{t('输出控制', 'Output control')}</h3>
              <div className="fields">
                <label>
                  {t('最大输出长度（Token）', 'Max output length (tokens)')}
                  <InputNumber
                    controls
                    disabled={busy}
                    min={1}
                    max={1000000}
                    step={1}
                    precision={0}
                    value={modelDraft.maxTokens}
                    aria-label={t('最大输出长度（Token）', 'Max output length (tokens)')}
                    onChange={(value) => updateModel({ maxTokens: Number(value ?? 0) })}
                  />
                  {modelFieldError('maxTokens')}
                  <small className="field-help">
                    {t(
                      '限制模型单次回复的最大 Token 数，不应超过所选模型的输出上限。范围 1–1000000，默认 4096。',
                      'Caps the tokens in a single model reply; must not exceed the model output limit. Range 1–1000000, default 4096.',
                    )}
                  </small>
                </label>
              </div>
            </div>

            <div className="row ai-form-actions">
              <Button type="primary" icon={<SaveOutlined />} loading={busy} onClick={saveModel}>
                {t('保存', 'Save')}
              </Button>
              <Button
                disabled={busy || !dirty}
                onClick={() => {
                  setModelDraft(modelInitial)
                  setShowErrors(false)
                }}
              >
                {t('取消修改', 'Discard changes')}
              </Button>
              {editingModel && (
                <Confirm
                  icon={<DeleteOutlined />}
                  danger
                  disabled={busy}
                  label={t('删除模型', 'Delete model') + ' ' + editingModel.name}
                  question={t(
                    '删除该模型配置？被 AI 对话引用时需先在 AI 对话中更换模型。',
                    'Delete this model configuration? If AI chat references it, switch to another model first.',
                  )}
                  action={async () => {
                    await api('records/ai-models/' + id(editingModel.id), 'DELETE')
                    setModels(models.filter((item) => item.id !== editingModel.id))
                    if (providers.some((item) => item.id === modelDraft.providerId)) {
                      applySelection({ kind: 'provider', id: modelDraft.providerId })
                    } else {
                      applySelection(null)
                    }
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

export default function AiModels() {
  const providers = useData<AiProviderRecord[]>('records?kind=ai-providers')
  const models = useData<AiModelRecord[]>('records?kind=ai-models')
  return (
    <Load query={providers}>
      {(providerList) => (
        <Load query={models}>
          {(modelList) => (
            <Workspace
              providers={providerList}
              models={modelList}
              setProviders={(items) => providers.setData(items)}
              setModels={(items) => models.setData(items)}
            />
          )}
        </Load>
      )}
    </Load>
  )
}
