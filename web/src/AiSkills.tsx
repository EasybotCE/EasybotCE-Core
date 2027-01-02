import { useEffect, useRef, useState } from 'react'
import { Alert, App, Button, Input, Switch, Tag, Upload } from 'antd'
import { DeleteOutlined, PlusOutlined, SaveOutlined, UploadOutlined } from '@ant-design/icons'
import { api, Blank, Confirm, id, Load, Panel, useAction, useData, useText } from './common'
import {
  buildSkillPayload,
  emptySkillDraft,
  filterSkills,
  readSkillFile,
  skillDraftFromRecord,
  skillSourceLabels,
  validateSkillDraft,
  type AiSkillDraft,
  type AiSkillRecord,
  type AiSkillSource,
} from './aiSkillConfig'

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

function Workspace({
  skills,
  setSkills,
}: {
  skills: AiSkillRecord[]
  setSkills: (items: AiSkillRecord[]) => void
}) {
  const t = useText()
  const { message } = App.useApp()
  const { run, busy } = useAction()
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [creating, setCreating] = useState(false)
  const [draft, setDraft] = useState<AiSkillDraft>(() => emptySkillDraft())
  const [initial, setInitial] = useState<AiSkillDraft>(() => emptySkillDraft())
  const [showErrors, setShowErrors] = useState(false)
  const [importing, setImporting] = useState(false)
  const [search, setSearch] = useState('')
  const importSeq = useRef(0)

  const editing = selectedId ? skills.find((item) => item.id === selectedId) : undefined
  const active = creating || !!editing
  const dirty = active && JSON.stringify(draft) !== JSON.stringify(initial)
  useDirty(dirty)
  const shownSkills = filterSkills(skills, search)
  const contentLength = [...draft.content].length

  const applySelection = (skillId: string | null) => {
    importSeq.current += 1
    setImporting(false)
    setSelectedId(skillId)
    setCreating(skillId === null)
    setShowErrors(false)
    if (skillId === null) {
      const next = emptySkillDraft()
      setDraft(next)
      setInitial(next)
      return
    }
    const record = skills.find((item) => item.id === skillId)
    if (!record) return
    const next = skillDraftFromRecord(record)
    setDraft(next)
    setInitial(next)
  }
  const select = (skillId: string | null) => {
    if (busy || importing) return
    if ((skillId === null && creating) || (skillId !== null && skillId === selectedId && !creating)) return
    if (dirty && !window.confirm(t('放弃未保存的修改？', 'Discard unsaved changes?'))) return
    applySelection(skillId)
  }
  const update = (patch: Partial<AiSkillDraft>) => setDraft((current) => ({ ...current, ...patch }))

  const errors = validateSkillDraft(draft, t)
  const fieldError = (key: string) =>
    showErrors && errors[key] ? <small className="field-error">{errors[key]}</small> : null

  const importFile = async (file: File) => {
    const token = ++importSeq.current
    setImporting(true)
    try {
      const imported = await readSkillFile(file)
      if (token !== importSeq.current) return
      setDraft((current) => ({
        ...current,
        name: current.name.trim() ? current.name : imported.name,
        description: imported.description || current.description,
        content: imported.content,
        source: imported.source,
        fileName: imported.fileName,
      }))
      void message.success(t('已读取 ', 'Loaded ') + imported.fileName)
    } catch (error) {
      if (token !== importSeq.current) return
      void message.error(error instanceof Error ? error.message : t('读取文件失败', 'Failed to read file'))
    } finally {
      if (token === importSeq.current) setImporting(false)
    }
  }

  const save = () => {
    setShowErrors(true)
    if (Object.keys(errors).length) {
      void message.error(t('请先修正标出的配置项', 'Fix the highlighted fields first'))
      return
    }
    const payload = buildSkillPayload(draft)
    const existing = editing
    void run(async () => {
      const saved = existing
        ? await api<AiSkillRecord>('records/ai-skills/' + id(existing.id), 'PUT', {
            kind: 'ai-skills',
            name: payload.name,
            detail: payload.detail,
            enabled: existing.enabled,
          })
        : await api<AiSkillRecord>('records', 'POST', {
            kind: 'ai-skills',
            name: payload.name,
            detail: payload.detail,
            enabled: true,
          })
      setSkills(existing ? skills.map((item) => (item.id === saved.id ? saved : item)) : [...skills, saved])
      const next = skillDraftFromRecord(saved)
      setDraft(next)
      setInitial(next)
      setSelectedId(saved.id)
      setCreating(false)
      setShowErrors(false)
      void message.success(t('已保存', 'Saved'))
    })
  }

  const toggleSkill = (skill: AiSkillRecord, enabled: boolean) =>
    run(async () => {
      const saved = await api<AiSkillRecord>('records/ai-skills/' + id(skill.id), 'PUT', {
        kind: 'ai-skills',
        name: skill.name,
        detail: skill.detail,
        enabled,
      })
      setSkills(skills.map((item) => (item.id === saved.id ? saved : item)))
    })

  const sourceLabel = (source: AiSkillSource) => {
    const label = skillSourceLabels[source]
    return t(label.zh, label.en)
  }

  return (
    <div className="ai-skills-layout">
      <Panel
        className="ai-skills-sidebar"
        title={t('Skill 列表', 'Skills')}
        extra={<Tag>{search.trim() ? shownSkills.length + '/' + skills.length : skills.length}</Tag>}
      >
        <Button
          type="primary"
          icon={<PlusOutlined />}
          block
          disabled={busy || importing}
          onClick={() => select(null)}
        >
          {t('添加 Skill', 'Add skill')}
        </Button>
        {skills.length > 0 && (
          <Input
            allowClear
            value={search}
            disabled={busy || importing}
            placeholder={t('搜索名称、描述或文件名', 'Search name, description or file')}
            aria-label={t('搜索 Skill', 'Search skills')}
            onChange={(e) => setSearch(e.target.value)}
          />
        )}
        {skills.length ? (
          shownSkills.length ? (
            <div className="ai-sidebar-list">
              {shownSkills.map((skill) => {
                const activeItem = skill.id === selectedId && !creating
                return (
                  <div
                    className={
                      'ai-skill-item' + (activeItem ? ' is-active' : '') + (skill.enabled ? '' : ' is-off')
                    }
                    key={skill.id}
                  >
                    <button
                      type="button"
                      className="ai-node-select"
                      aria-pressed={activeItem}
                      disabled={busy || importing}
                      onClick={() => select(skill.id)}
                    >
                      <span className="ai-node-main">
                        <b>{skill.name}</b>
                        <small>
                          {(() => {
                            const detail = skillDraftFromRecord(skill)
                            const count = [...detail.content].length
                            return (
                              sourceLabel(detail.source) +
                              ' · ' +
                              t(count + ' 字', count + ' chars')
                            )
                          })()}
                        </small>
                      </span>
                    </button>
                    <Switch
                      size="small"
                      checked={skill.enabled}
                      disabled={busy}
                      aria-label={t('启用 Skill', 'Enable skill') + ' ' + skill.name}
                      onChange={(checked) => toggleSkill(skill, checked)}
                    />
                  </div>
                )
              })}
            </div>
          ) : (
            <Blank text={t('没有匹配的 Skill，请调整搜索关键词。', 'No skills match. Try another search.')} />
          )
        ) : (
          <Blank
            text={t(
              '还没有 Skill，点击“添加 Skill”上传文件或粘贴文本。',
              'No skills yet. Click “Add skill” to upload a file or paste text.',
            )}
          />
        )}
      </Panel>

      {!active ? (
        <Panel className="ai-config-panel" title={t('Skill 配置', 'Skill settings')}>
          <Alert
            type="info"
            showIcon
            title={t(
              'Skill 是可复用的 Markdown 说明，可在 AI 对话中按群聊启用；当前仅保存配置，执行运行时尚未接入。',
              'Skills are reusable Markdown instructions enabled per group chat; only configuration is stored for now and the execution runtime is not wired up yet.',
            )}
          />
          <Blank
            text={t(
              '从左侧选择 Skill 进行编辑，或点击“添加 Skill”新建。',
              'Select a skill on the left to edit, or click “Add skill” to create one.',
            )}
          />
        </Panel>
      ) : (
        <Panel
          className="ai-config-panel"
          title={editing ? editing.name : t('添加 Skill', 'Add skill')}
        >
          <div className="stack ai-config-form">
            <Alert
              type="info"
              showIcon
              title={t(
                '可上传 .md 或 .zip 文件（压缩包会自动读取其中的 SKILL.md 或 Markdown 文件），也可以在下方直接粘贴文本作为内容。',
                'Upload a .md or .zip file (Markdown files such as SKILL.md are extracted automatically), or paste text directly below as the content.',
              )}
            />
            <div className="form-section">
              <h3>{t('基本信息', 'Basic information')}</h3>
              <label>
                {t('Skill 名称', 'Skill name')}
                <Input
                  disabled={busy || importing}
                  value={draft.name}
                  maxLength={80}
                  placeholder={t('例如：服务器状态查询', 'e.g. Server status lookup')}
                  aria-label={t('Skill 名称', 'Skill name')}
                  status={showErrors && errors.name ? 'error' : undefined}
                  onChange={(e) => update({ name: e.target.value })}
                />
                {fieldError('name')}
                <small className="field-help">
                  {t(
                    '在 Skill 列表与 AI 对话的启用列表中显示；上传文件时可从文件内容或文件名自动填写。',
                    'Shown in the skill list and in the AI chat skill selector; uploads fill it from the file name or content.',
                  )}
                </small>
              </label>
              <label>
                {t('描述（可选）', 'Description (optional)')}
                <Input
                  disabled={busy || importing}
                  value={draft.description}
                  maxLength={500}
                  placeholder={t('简要说明这个 Skill 用于什么场景', 'Briefly describe what this skill is for')}
                  aria-label={t('Skill 描述', 'Skill description')}
                  status={showErrors && errors.description ? 'error' : undefined}
                  onChange={(e) => update({ description: e.target.value })}
                />
                {fieldError('description')}
              </label>
            </div>

            <div className="form-section">
              <h3>{t('Skill 内容', 'Skill content')}</h3>
              <div className="ai-skill-import">
                <Upload.Dragger
                  accept=".md,.markdown,.zip"
                  showUploadList={false}
                  disabled={busy || importing}
                  beforeUpload={(file) => {
                    void importFile(file)
                    return false
                  }}
                >
                  <p className="ant-upload-drag-icon">
                    <UploadOutlined />
                  </p>
                  <p className="ant-upload-text">
                    {importing
                      ? t('正在读取文件…', 'Reading file…')
                      : t('点击或拖拽 .md / .zip 文件到此处', 'Click or drag a .md / .zip file here')}
                  </p>
                  <p className="ant-upload-hint">
                    {t(
                      '压缩包会自动读取其中的 SKILL.md 或 Markdown 文件',
                      'ZIP archives automatically read their SKILL.md or Markdown file',
                    )}
                  </p>
                </Upload.Dragger>
                <div className="ai-skill-meta">
                  <Tag color={draft.source === 'text' ? 'default' : 'processing'}>
                    {sourceLabel(draft.source)}
                  </Tag>
                  {draft.fileName && <span className="ai-skill-file">{draft.fileName}</span>}
                  <span
                    className={'field-help ai-skill-count' + (contentLength > 200000 ? ' is-over' : '')}
                  >
                    {t(
                      `当前 ${contentLength} / 200000 字符`,
                      `Current ${contentLength} / 200000 characters`,
                    )}
                  </span>
                </div>
              </div>
              <label>
                {t('内容（Markdown）', 'Content (Markdown)')}
                <Input.TextArea
                  disabled={busy || importing}
                  value={draft.content}
                  rows={16}
                  placeholder={t(
                    '在此粘贴 Markdown 文本，或先上传 .md / .zip 文件。',
                    'Paste Markdown text here, or upload a .md / .zip file first.',
                  )}
                  aria-label={t('Skill 内容', 'Skill content')}
                  status={showErrors && errors.content ? 'error' : undefined}
                  onChange={(e) => update({ content: e.target.value, source: 'text', fileName: '' })}
                />
                {fieldError('content')}
                <small className="field-help">
                  {t(
                    '上传文件会替换当前内容；手动修改内容后将按“粘贴文本”保存。',
                    'Uploading replaces the current content; editing the text directly saves it as pasted text.',
                  )}
                </small>
              </label>
            </div>

            <div className="row ai-form-actions">
              <Button type="primary" icon={<SaveOutlined />} loading={busy || importing} onClick={save}>
                {t('保存', 'Save')}
              </Button>
              <Button
                disabled={busy || importing || !dirty}
                onClick={() => {
                  setDraft(initial)
                  setShowErrors(false)
                }}
              >
                {t('取消修改', 'Discard changes')}
              </Button>
              {editing && (
                <Confirm
                  icon={<DeleteOutlined />}
                  danger
                  disabled={busy || importing}
                  label={t('删除 Skill', 'Delete skill') + ' ' + editing.name}
                  question={t(
                    '删除该 Skill？被 AI 对话启用时需先在 AI 对话中停用。',
                    'Delete this skill? If an AI chat enables it, disable it in AI chat first.',
                  )}
                  action={async () => {
                    await api('records/ai-skills/' + id(editing.id), 'DELETE')
                    setSkills(skills.filter((item) => item.id !== editing.id))
                    applySelection(null)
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

export default function AiSkills() {
  const skills = useData<AiSkillRecord[]>('records?kind=ai-skills')
  return (
    <Load query={skills}>
      {(skillList) => <Workspace skills={skillList} setSkills={(items) => skills.setData(items)} />}
    </Load>
  )
}
