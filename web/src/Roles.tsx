import { useEffect, useState } from 'react'
import { Alert, Button, Dropdown, Input, Select, Switch } from 'antd'
import {
  ApartmentOutlined,
  BranchesOutlined,
  DeleteOutlined,
  DownOutlined,
  LinkOutlined,
  MessageOutlined,
  PlusOutlined,
  RightOutlined,
  SaveOutlined,
  UndoOutlined,
  UserOutlined,
} from '@ant-design/icons'
import { api, Confirm, id, Load, pretty, useAction, useData, useText, type Server } from './common'

type Group = 'all' | 'any' | 'none'
type Leaf = 'member' | 'conversation' | 'bound'
type Rule = {
  type: Group | Leaf
  children?: Rule[]
  adapterId?: string
  platform?: string
  userId?: string
  role?: string
  peerType?: string
  peerId?: string
}
type Chat = { adapterId: string; peerType: string; peerId: string; linked: boolean; name: string }
type Sources = { accounts: Server[]; chats: Chat[]; total: number }
const isGroup = (type: string) => ['all', 'any', 'none'].includes(type)
const newGroup = (): Rule => ({ type: 'all', children: [{ type: 'member' }] })
const fresh: Server = { id: '', name: '', enabled: true, detail: pretty({ rule: newGroup() }) }
const chatKey = (r: Rule | Chat) => r.adapterId && JSON.stringify([r.adapterId, r.peerType, r.peerId])

// Legacy member lists use OR. Only write a rule tree after an explicit visual edit.
function readRule(detail: string) {
  try {
    const { rule, members } = JSON.parse(detail)
    if (rule && members?.length) return
    const legacy = !rule && Array.isArray(members) && members.length <= 1000
    const root: Rule = rule ?? { type: 'any', children: members.map((m: Rule) => ({ ...m, type: 'member' })) }
    let total = 0
    function check(r: Rule, depth: number): boolean {
      if (!r || depth > 5 || ++total > (legacy ? 1001 : 1000)) return false
      if (isGroup(r.type)) return Array.isArray(r.children) && r.children.every((v) => check(v, depth + 1))
      return ['member', 'conversation', 'bound'].includes(r.type) && !r.children?.length
    }
    if (check(root, 1)) return { root, total, legacy }
  } catch {
    return
  }
}
function platformOf(a: Server) {
  try {
    const kind = JSON.parse(a.detail).adapterType?.toLowerCase()
    return kind === 'qqbot' ? 'qqbot' : kind === 'onebot11' ? 'qq' : undefined
  } catch {
    return undefined
  }
}

function RuleEditor({
  rule,
  depth,
  sources,
  change,
  remove,
}: {
  rule: Rule
  depth: number
  sources: Sources
  change: (v: Rule) => void
  remove?: () => void
}) {
  const t = useText()
  const [fold, toggle] = useState(false)
  const { accounts, chats, total } = sources
  const children = rule.children ?? []
  const kind = isGroup(rule.type) ? 'logic' : (rule.type as Leaf)
  const choices = [
    { key: 'logic', label: t('逻辑组', 'Logic group'), icon: <ApartmentOutlined />, disabled: depth >= 5 },
    { key: 'member', label: t('账号', 'Account'), icon: <UserOutlined /> },
    { key: 'conversation', label: t('会话', 'Conversation'), icon: <MessageOutlined /> },
    { key: 'bound', label: t('已绑定', 'Bound'), icon: <LinkOutlined /> },
  ]
  const selected = choices.find((v) => v.key === kind)!
  const update = (part: Partial<Rule>) => change({ ...rule, ...part })
  const account = accounts.find((a) => a.id === rule.adapterId)
  const missingAccount = rule.adapterId && (!account || platformOf(account) !== rule.platform)
  const missingChat = rule.adapterId && !chats.some((v) => chatKey(v) === chatKey(rule))
  return (
    <section className={'role-node role-' + kind}>
      <header>
        <Dropdown
          trigger={['click']}
          menu={{
            items: choices.map((v) => ({
              ...v,
              disabled: v.disabled || v.key === kind || (v.key === 'logic' && total >= 1000),
            })),
            onClick: ({ key }) => {
              toggle(false)
              change(key === 'logic' ? newGroup() : { type: key as Leaf })
            },
          }}
        >
          <Button type="text" size="small" icon={selected.icon}>
            {selected.label}
            <DownOutlined />
          </Button>
        </Dropdown>
        {kind === 'logic' && <small>{children.length}</small>}
        <div className="role-actions">
          <Button
            type="text"
            size="small"
            aria-label={fold ? t('展开', 'Expand') : t('折叠', 'Collapse')}
            aria-expanded={!fold}
            onClick={() => toggle(!fold)}
            icon={fold ? <RightOutlined /> : <DownOutlined />}
          />
          {remove && (
            <Button
              type="text"
              size="small"
              danger
              aria-label={t('删除规则', 'Remove rule')}
              icon={<DeleteOutlined />}
              onClick={remove}
            />
          )}
        </div>
      </header>
      {!fold && (
        <div className="role-body">
          {kind === 'logic' && (
            <>
              <div className="role-mode">
                <small>MODE</small>
                <Select
                  size="small"
                  aria-label={t('逻辑模式', 'Match mode')}
                  value={rule.type}
                  options={[
                    { value: 'all', label: t('所有 (AND)', 'All (AND)') },
                    { value: 'any', label: t('任一 (OR)', 'Any (OR)') },
                    { value: 'none', label: t('均不 (NOR)', 'None (NOR)') },
                  ]}
                  onChange={(type) => update({ type })}
                />
              </div>
              <div className="role-branches">
                {children.map((child, i) => (
                  <RuleEditor
                    key={i}
                    depth={depth + 1}
                    sources={sources}
                    rule={child}
                    change={(next) => update({ children: children.map((c, j) => (i === j ? next : c)) })}
                    remove={() => update({ children: children.filter((_, j) => i !== j) })}
                  />
                ))}
                {!children.length && (
                  <small className="reply-danger">{t('至少需要一条子规则', 'Add at least one rule')}</small>
                )}
                <Button
                  type="dashed"
                  block
                  disabled={total >= 1000 || depth >= 5}
                  icon={<PlusOutlined />}
                  onClick={() => update({ children: [...children, { type: 'member' }] })}
                >
                  {t('添加子规则', 'Add subrule')}
                </Button>
              </div>
            </>
          )}
          {kind === 'member' && (
            <>
              <div className="role-member-fields">
                <div className="role-avatar">
                  <UserOutlined />
                </div>
                <label>
                  {t('用户 ID', 'User ID')}
                  <Input
                    value={rule.userId || ''}
                    placeholder={t('账号 ID 或 OpenID', 'Account ID or OpenID')}
                    maxLength={128}
                    onChange={(e) => update({ userId: e.target.value.trim() })}
                  />
                </label>
                <label>
                  {t('适配器账号', 'Adapter account')}
                  <Select
                    value={rule.adapterId}
                    status={missingAccount ? 'warning' : undefined}
                    placeholder={t('选择机器人', 'Select bot')}
                    options={accounts.map((a) => ({
                      value: a.id,
                      label: a.name + ' · ' + (platformOf(a) ?? '—'),
                      disabled: !platformOf(a),
                    }))}
                    onChange={(adapterId) =>
                      update({ adapterId, platform: platformOf(accounts.find((a) => a.id === adapterId)!) })
                    }
                  />
                </label>
                <label>
                  {t('群内身份', 'Group role')}
                  <Select
                    value={rule.role || ''}
                    options={[
                      { value: '', label: t('不限', 'Any') },
                      { value: 'admin', label: t('管理员', 'Admin') },
                      { value: 'owner', label: t('群主', 'Owner') },
                    ]}
                    onChange={(role) => update({ role })}
                  />
                </label>
              </div>
              {missingAccount && (
                <small className="reply-danger">
                  {t(
                    '账号不存在或平台变化，请重新选择。',
                    'Account missing or platform changed. Select again.',
                  )}
                </small>
              )}
              <small>
                {t(
                  '用户 ID 和群内身份至少填写一项。同时填写时需全部匹配。',
                  'Specify a user ID or a group role. If both are set, both must match.',
                )}
              </small>
            </>
          )}
          {kind === 'conversation' && (
            <>
              <Select
                aria-label={t('关联会话', 'Linked conversation')}
                value={chatKey(rule)}
                status={missingChat ? 'warning' : undefined}
                placeholder={t('选择本服关联的会话', 'Select a linked conversation')}
                options={chats.map((c) => ({
                  value: chatKey(c),
                  label: [
                    accounts.find((a) => a.id === c.adapterId)?.name || c.adapterId,
                    c.peerType,
                    c.name,
                    c.peerId,
                  ]
                    .filter(Boolean)
                    .join(' · '),
                }))}
                onChange={(key) => {
                  const { adapterId, peerType, peerId } = chats.find((v) => chatKey(v) === key)!
                  update({ adapterId, peerType, peerId })
                }}
              />
              {missingChat && (
                <small className="reply-danger">
                  {t('会话已失效，请重新选择。', 'Conversation unlinked. Select again.')}
                </small>
              )}
            </>
          )}
          {kind === 'bound' && (
            <p>
              {t('发送者已在当前服务器绑定至少一名玩家。', 'The sender has a player bound on this server.')}
            </p>
          )}
        </div>
      )}
    </section>
  )
}

export default function Roles({ base }: { base: string }) {
  const t = useText()
  const path = base + 'records/command-identities'
  const roles = useData<Server[]>(path)
  const accounts = useData<Server[]>('adapter/list')
  const chats = useData<Chat[]>(base + 'groups')
  const { run, busy } = useAction()
  const [selected, choose] = useState<string>()
  const [draft, set] = useState<Server>()
  const current =
    roles.data?.find((v) => v.id === selected) ?? (selected === '' ? fresh : (roles.data?.[0] ?? fresh))
  const record = draft ?? current
  const parsed = readRule(record.detail)
  const dirty =
    !!draft &&
    (!record.id || record.name !== current.name || record.enabled !== current.enabled || record.detail !== current.detail)
  const change = (patch: Partial<Server>) => set({ ...record, ...patch })
  useEffect(() => {
    if (!dirty) return
    const warn = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [dirty])
  const select = (key?: string) => {
    choose(key)
    set(undefined)
  }
  const save = () =>
    run(async () => {
      if (!record.name.trim()) throw Error(t('请填写角色名称', 'Enter a role name'))
      const saved = await api<Server>(
        path + (record.id ? '/' + id(record.id) : ''),
        record.id ? 'PUT' : 'POST',
        { name: record.name.trim(), enabled: record.enabled, detail: record.detail },
      )
      roles.setData([...(roles.data ?? []).filter((v) => v.id !== saved.id), saved])
      select(saved.id)
    })
  return (
    <Load query={roles}>
      {(list) => (
        <div className="role-workspace">
          <div className="role-toolbar">
            <Select
              aria-label={t('切换角色', 'Switch role')}
              value={record.id}
              disabled={busy || dirty}
              showSearch={{ optionFilterProp: 'label' }}
              options={[
                ...(list || []).map((v) => ({ value: v.id, label: v.name })),
                { value: '', label: t('新角色', 'New role') },
              ]}
              onChange={select}
            />
            <Button icon={<PlusOutlined />} disabled={busy || dirty} onClick={() => { choose(''); set({ ...fresh }) }}>
              {t('新建角色', 'New role')}
            </Button>
            <Button
              aria-label={t('保存', 'Save')}
              type="primary"
              icon={<SaveOutlined />}
              loading={busy}
              disabled={!dirty || !parsed}
              onClick={save}
            >
              {t('保存', 'Save')}
            </Button>
            <Button icon={<UndoOutlined />} disabled={busy || !dirty} onClick={() => set(undefined)}>
              {t('撤销', 'Discard')}
            </Button>
            <span className={'role-status' + (dirty ? ' dirty' : '')}>
              {dirty ? t('未保存', 'Unsaved') : record.id ? t('已保存', 'Saved') : t('新角色', 'New role')}
            </span>
            {record.id && (
              <Confirm
                label={t('删除角色', 'Delete role')}
                icon={<DeleteOutlined />}
                disabled={busy || dirty}
                question={t(
                  '删除后，引用此角色的命令将拒绝执行。确认删除？',
                  'Commands using this role will deny access. Delete it?',
                )}
                action={async () => {
                  await api(path + '/' + id(record.id), 'DELETE')
                  roles.setData(list.filter((v) => v.id !== record.id))
                  select()
                }}
              />
            )}
          </div>
          <div className="role-surface" inert={busy}>
            <div className="role-heading">
              <label>
                <small>{t('角色名称', 'Role name')}</small>
                <Input
                  variant="borderless"
                  aria-label={t('角色名称', 'Role name')}
                  value={record.name}
                  placeholder={t('新角色', 'New role')}
                  onChange={(e) => change({ name: e.target.value })}
                />
              </label>
              <label>
                <small>{t('启用', 'Enabled')}</small>
                <Switch size="small" checked={record.enabled} onChange={(enabled) => change({ enabled })} />
              </label>
              <div>
                <small>{t('根类型', 'Root type')}</small>
                <code>{!parsed ? '—' : isGroup(parsed.root.type) ? 'logic' : parsed.root.type}</code>
              </div>
            </div>
            <h3>
              <BranchesOutlined /> {t('匹配规则', 'Matching rules')}
            </h3>
            {[accounts, chats].map(
              (q, i) =>
                q.error && (
                  <Alert
                    key={i}
                    title={q.error}
                    type="warning"
                    action={<Button onClick={q.reload}>{t('重试', 'Retry')}</Button>}
                  />
                ),
            )}
            {parsed ? (
              <RuleEditor
                key={record.id}
                rule={parsed.root}
                depth={1}
                sources={{
                  total: parsed.total,
                  accounts: accounts.data || [],
                  chats: chats.data?.filter((c) => c.linked) || [],
                }}
                change={(rule) => {
                  const flat =
                    parsed.legacy && rule.type === 'any' && rule.children?.every((c) => c.type === 'member')
                  const members = flat
                    ? rule.children?.map((c) => ({
                        adapterId: c.adapterId,
                        platform: c.platform,
                        userId: c.userId,
                        role: c.role,
                      }))
                    : undefined
                  change({ detail: pretty(flat ? { members } : { rule }) })
                }}
              />
            ) : (
              <Alert
                type="error"
                title={t(
                  '请检查高级配置。规则树最多 5 层、1000 个节点。',
                  'Check the JSON. Maximum 5 levels and 1,000 nodes.',
                )}
              />
            )}
            <details>
              <summary>{t('高级配置', 'Advanced settings')} JSON</summary>
              <Input.TextArea
                aria-label="JSON"
                rows={12}
                value={record.detail}
                onChange={(e) => change({ detail: e.target.value })}
              />
            </details>
          </div>
        </div>
      )}
    </Load>
  )
}
