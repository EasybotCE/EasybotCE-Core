import { useState } from 'react'
import { Input, InputNumber, Select, Button, Switch, Alert, Tag } from 'antd'
import { api, id, pretty, useData, useText, useAction, type Server } from './common'
export type Decision = { allowed: boolean; matched: boolean; reason: string; reply?: string }
type SimulationReport =
  | { result: Decision }
  | {
      conflict: boolean
      matched: number
      allowed: number
      items: { id: string; name: string; result?: Decision; error?: string }[]
    }
export function DecisionView({ decision: d }: { decision: Decision }) {
  const t = useText()
  const reasons: Record<string, string> = {
    no_match: t('关键词或匹配规则未命中', 'Keyword or pattern did not match'),
    disabled: t('命令已停用', 'Command disabled'),
    invalid_config: t('命令配置无效', 'Invalid command configuration'),
    invalid_event: t('会话事件无效', 'Invalid conversation event'),
    server_disabled: t('服务器已停用', 'Server disabled'),
    group_commands_disabled: t('会话未关联或未启用命令', 'Conversation unlinked or commands disabled'),
    group_command_not_allowed: t('不在会话允许列表中', 'Outside the conversation allowlist'),
    scope_denied: t('账号、会话或用户不在作用范围内', 'Account, conversation or user outside scope'),
    permission_denied: t('身份或权限条件不满足', 'Role or identity did not qualify'),
    binding_required: t('用户尚未在本服绑定', 'User not bound on this server'),
    binding_check_unavailable: t('绑定服务不可用', 'Binding service unavailable'),
    binding_check_failed: t('查询绑定失败', 'Binding lookup failed'),
    invalid_arguments: t('参数不符合要求', 'Invalid arguments'),
    reply_too_long: t('回复超过长度限制', 'Reply too long'),
  }
  return (
    <div>
      <Tag>{d.matched ? t('已命中', 'Matched') : t('未命中', 'No match')}</Tag>
      <Tag color={d.allowed ? 'success' : 'warning'}>
        {d.allowed ? t('允许', 'Allowed') : t('拒绝', 'Denied')}
      </Tag>
      {!d.allowed && (reasons[d.reason] || d.reason)}
      {d.reply && <pre>{d.reply}</pre>}
    </div>
  )
}
type Peer = { adapterId: string; peerId: string; peerType: string }
type Chat = Peer & { linked: boolean; name: string }
type Rule = Partial<Peer> & {
  type: string
  children?: Rule[]
  platform?: string
  role?: string
  userId?: string
}
type Action = {
  type: string
  templateId?: string
  itemKey?: string
  fallbackOnFailure?: boolean
  textFallback?: string
}
type Config = {
  rule?: Rule
  members?: Rule[]
  action?: Action
  keyword: string
  permission: string
  identityId?: string
  prefix?: string
  aliases?: string[]
  match: string
  conversations?: Peer[]
  adapterIds?: string[]
  peerTypes?: string[]
  peerIds?: string[]
  userIds?: string[]
  reply?: string
  requireBinding?: boolean
  minArgs?: number
  maxArgs?: number
  userCooldown?: number
  peerCooldown?: number
  perMinute?: number
}
type Draft = { id?: string; name: string; detail: string; enabled: boolean }
const peer = ({ adapterId, peerType, peerId }: Peer) => JSON.stringify({ adapterId, peerType, peerId })
const options = (xs: string[]) => xs.map((value) => ({ value, label: value }))
function Rules({
  r,
  change,
  links,
  accounts,
  depth = 1,
}: {
  r: Rule
  change: (v: Rule) => void
  links: Chat[]
  accounts: Server[]
  depth?: number
}) {
  const t = useText(),
    children = r.children || []
  const types = [
    ['all', t('全部', 'All')],
    ['any', t('任意', 'Any')],
    ['none', t('均不满足', 'None')],
    ['bound', t('已绑定本服', 'Bound')],
    ['conversation', t('会话', 'Chat')],
    ['member', t('指定成员或角色', 'Member or role')],
  ]
  return (
    <div className="tree">
      <div className="row">
        <Select
          value={r.type}
          options={types.slice(depth >= 5 ? 3 : 0).map(([value, label]) => ({ value, label }))}
          onChange={(type) => change({ type })}
        />
        {r.type === 'member' && (
          <>
            <Select
              placeholder={t('账号', 'Account')}
              value={r.adapterId}
              options={accounts.map((a) => ({ label: a.name, value: a.id }))}
              onChange={(adapterId) =>
                change({
                  ...r,
                  adapterId,
                  platform:
                    JSON.parse(accounts.find((a) => a.id === adapterId)!.detail).adapterType === 'QQBot'
                      ? 'qqbot'
                      : 'qq',
                })
              }
            />
            <Input
              style={{ width: 150 }}
              placeholder={t('用户 ID', 'User ID')}
              value={r.userId}
              onChange={(e) => change({ ...r, userId: e.target.value })}
            />
            <Select
              allowClear
              placeholder={t('角色', 'Role')}
              value={r.role}
              options={options(['admin', 'owner'])}
              onChange={(role) => change({ ...r, role })}
            />
          </>
        )}
        {r.type === 'conversation' && (
          <Select
            value={r.peerId ? peer(r as Peer) : undefined}
            options={links.map((g) => ({ value: peer(g), label: g.name + ' · ' + g.peerId }))}
            onChange={(v) => change({ ...r, ...JSON.parse(v) })}
          />
        )}
        {['all', 'any', 'none'].includes(r.type) && (
          <Button onClick={() => change({ ...r, children: [...children, { type: 'bound' }] })}>
            + {t('条件', 'Condition')}
          </Button>
        )}
      </div>
      {children.map((v, i) => (
        <div key={i}>
          <Rules
            r={v}
            depth={depth + 1}
            links={links}
            accounts={accounts}
            change={(node) => change({ ...r, children: children.map((c, j) => (j === i ? node : c)) })}
          />
          <Button
            size="small"
            type="link"
            onClick={() => change({ ...r, children: children.filter((_, j) => i !== j) })}
          >
            {t('移除条件', 'Remove')}
          </Button>
        </div>
      ))}
    </div>
  )
}
export function Studio({
  draft,
  base,
  identity,
  change,
  copy,
  target,
}: {
  draft: Draft
  base: string
  identity: boolean
  change: (d: Draft) => void
  copy?: (sid: string, d: Draft) => void
  target: string
}) {
  const t = useText(),
    accounts = useData<Server[]>('adapter/list'),
    groups = useData<Chat[]>(base + 'groups'),
    servers = useData<Server[]>('servers'),
    roles = useData<Server[]>(base + 'records/command-identities'),
    templates = useData<{ templateId: string; enabled: boolean }[]>(base + 'templates'),
    resources = useData<Server[]>('templates')
  const [chat, pick] = useState<string>(),
    [senderId, who] = useState(''),
    [content, type] = useState(''),
    [role, as] = useState('member'),
    [output, result] = useState<SimulationReport>(),
    { run, busy } = useAction()
  let c: Config | undefined
  try {
    c = JSON.parse(draft.detail)
  } catch {
    c = undefined
  }
  const action = c?.action || { type: 'text' },
    image = action.type === 'image-template',
    items = useData<{ items: { key: string; name: string }[] }>(
      image && action.templateId ? 'templates/' + id(action.templateId) : '',
    )
  if (!c) return <Alert type="error" title={t('配置格式错误', 'Invalid JSON')} />
  const chatList = groups.data?.filter((v) => v.linked) || [],
    accountList = accounts.data || []
  const save = (values: Partial<Config>) => {
    change({ ...draft, detail: pretty({ ...c, ...values }) })
    result(undefined)
  }
  if (identity)
    return (
      <Rules
        r={c.rule || { type: 'any', children: c.members?.map((v) => ({ ...v, type: 'member' })) }}
        links={chatList}
        accounts={accountList}
        change={(rule) => save({ rule, members: undefined })}
      />
    )
  const chats = chatList.map((v) => ({
    value: peer(v),
    label: [accountList.find((a) => a.id === v.adapterId)?.name, v.peerType, v.name, v.peerId].join(' · '),
  }))
  const text = (image ? action.textFallback : c.reply) || ''
  const edit = (v: string) => (image ? save({ action: { ...action, textFallback: v } }) : save({ reply: v }))
  const simulate = (op: string) =>
    run(async () => {
      const selected: Peer = JSON.parse(chat!)
      const adapter = accountList.find((a) => a.id === selected.adapterId)
      const event = {
        content,
        senderId,
        senderName: senderId,
        senderRole: role,
        platform: adapter && JSON.parse(adapter.detail).adapterType === 'QQBot' ? 'qqbot' : 'qq',
        adapterId: selected.adapterId,
        peerId: selected.peerId,
        messageType: selected.peerType,
        type: 'message',
      }
      result(undefined)
      const response = await api<SimulationReport>(
        base + 'commands/' + op,
        'POST',
        op === 'simulate'
          ? { event, draftId: draft.id, detail: draft.detail, enabled: draft.enabled }
          : { event },
      )
      result(response)
    })
  return (
    <div className="studio-editor">
      {copy && (
        <Select
          placeholder={t('复制到其他服务器…', 'Copy to another server…')}
          options={servers.data
            ?.filter((s) => base !== 'servers/' + s.id + '/')
            .map((s) => ({ value: s.id, label: s.name }))}
          onChange={(sid) =>
            copy(sid, {
              ...draft,
              id: undefined,
              enabled: false,
              detail: pretty({
                ...c,
                adapterIds: [],
                peerIds: [],
                peerTypes: [],
                conversations: [],
                identityId: '',
                action: image ? { ...action, templateId: '', itemKey: '' } : action,
              }),
            })
          }
        />
      )}
      {target && (
        <Alert
          type="warning"
          title={
            (servers.data?.find((s) => s.id === target)?.name || target) +
            ' · ' +
            t(
              '副本默认停用，请重新选择目标会话、身份及模板。',
              'Disabled copy. Remap conversations, identity and template.',
            )
          }
        />
      )}
      <section className="studio-section">
        <div className="studio-section-title">{t('权限与触发器', 'Permissions and triggers')}</div>
      <div className="fields">
        <label>
          {t('前缀', 'Prefix')}
          <Input value={c.prefix} onChange={(e) => save({ prefix: e.target.value })} />
        </label>
        <label>
          {t('关键词', 'Keyword')}
          <Input value={c.keyword} onChange={(e) => save({ keyword: e.target.value })} />
        </label>
        <label>
          {t('匹配方式', 'Match')}
          <Select
            value={c.match}
            options={options(['exact', 'regex'])}
            onChange={(match) => save({ match, aliases: match === 'regex' ? [] : c.aliases })}
          />
        </label>
        {c.match !== 'regex' && (
          <label>
            {t('别名', 'Aliases')}
            <Select mode="tags" value={c.aliases || []} onChange={(aliases) => save({ aliases })} />
          </label>
        )}
        <label>
          {t('权限', 'Permissions')}
          <Select
            value={c.permission}
            options={['all', 'admin', 'owner', 'custom'].map((value, i) => ({
              value,
              label: t(['所有人', '管理员', '群主', '自定义身份'][i], value),
            }))}
            onChange={(permission) => save({ permission, identityId: '' })}
          />
        </label>
        {c.permission === 'custom' && (
          <label>
            {t('身份', 'Identity')}
            <Select
              value={c.identityId || undefined}
              options={roles.data?.map((r) => ({ value: r.id, label: r.name }))}
              onChange={(identityId) => save({ identityId })}
            />
          </label>
        )}
        <label>
          <Switch checked={c.requireBinding} onChange={(requireBinding) => save({ requireBinding })} />{' '}
          {t('必须绑定', 'Require binding')}
        </label>
      </div>
      </section>
      <section className="studio-section">
        <div className="studio-section-title">{t('作用范围', 'Scope')}</div>
      <label>
        {t('作用范围 · 留空允许全部已授权会话', 'Scope · Empty allows all authorized chats')}
        <Select
          mode="multiple"
          showSearch={{ optionFilterProp: 'label' }}
          value={(c.conversations || []).map(peer)}
          options={chats}
          onChange={(vs) => save({ conversations: vs.map((v) => JSON.parse(v)) })}
        />
      </label>
      </section>
      <details>
        <summary>{t('账号、会话与用户限制', 'Account, chat and user filters')}</summary>
        <div className="fields">
          {(['adapterIds', 'peerTypes', 'peerIds', 'userIds'] as const).map((key, i) => (
            <label key={key}>
              {t(['账号', '会话类型', '会话 ID', '用户 ID'][i], key)}
              <Select
                mode={i === 3 ? 'tags' : 'multiple'}
                options={
                  i === 0
                    ? accountList.map((a) => ({ value: a.id, label: a.name }))
                    : i === 1
                      ? options(['group', 'channel', 'private'])
                      : i === 2
                        ? options([...new Set(chatList.map((v) => v.peerId))])
                        : []
                }
                value={c[key] || []}
                onChange={(v) => save({ [key]: v })}
              />
            </label>
          ))}
        </div>
      </details>
      <div className="studio-section-title">{t('参数与限制', 'Parameters and limits')}</div>
      <div className="fields">
        {(['minArgs', 'maxArgs', 'userCooldown', 'peerCooldown', 'perMinute'] as const).map((key, i) => (
          <label key={key}>
            {t(['最少参数', '最多参数', '用户冷却（秒）', '会话冷却（秒）', '每分钟上限'][i], key)}
            <InputNumber
              precision={0}
              min={i === 4 ? 1 : 0}
              max={i < 2 ? 32 : i === 4 ? 600 : 86400}
              value={c[key] || 0}
              onChange={(v) => save({ [key]: v || 0 })}
            />
          </label>
        ))}
      </div>
      <section className="studio-section">
      <div className="studio-section-title">{t('回复与图片', 'Replies and images')}</div>
      <Select
        value={action.type}
        options={[
          { value: 'text', label: t('文本回复', 'Text reply') },
          { value: 'image-template', label: t('图片模板', 'Image template') },
        ]}
        onChange={(type) => save({ action: { type } })}
      />
      {image && (
        <>
          <div className="fields">
            <Select
              placeholder={t('本服模板', 'Server template')}
              value={action.templateId || undefined}
              options={templates.data
                ?.filter((b) => b.enabled)
                .map((b) => ({
                  value: b.templateId,
                  label: resources.data?.find((r) => r.id === b.templateId)?.name || b.templateId,
                }))}
              onChange={(templateId) => save({ action: { ...action, templateId, itemKey: '' } })}
            />
            <Select
              placeholder={t('子模板', 'Item')}
              value={action.itemKey || undefined}
              options={items.data?.items?.map((i) => ({ label: i.name || i.key, value: i.key }))}
              onChange={(itemKey) => save({ action: { ...action, itemKey } })}
            />
          </div>
          <label>
            <Switch
              checked={action.fallbackOnFailure}
              onChange={(fallbackOnFailure) => save({ action: { ...action, fallbackOnFailure } })}
            />{' '}
            {t('失败时发送文本', 'Text fallback')}
          </label>
        </>
      )}
      {(!image || action.fallbackOnFailure) && (
        <>
          <Input.TextArea value={text} rows={3} onChange={(e) => edit(e.target.value)} />
          <Select
            showSearch
            value={undefined}
            placeholder={t('搜索并插入变量', 'Find and insert variables')}
            options={options(
              [
                'sender',
                'senderId',
                'peerId',
                'args',
                ...Array.from({ length: 32 }, (_, i) => 'arg' + (i + 1)),
              ].map((v) => '{' + v + '}'),
            )}
            onChange={(v: string) => edit(text + v)}
          />
          <p>
            {t('示例预览', 'Example')} ·{' '}
            {text
              .replaceAll('{sender}', 'Steve')
              .replaceAll('{senderId}', '123')
              .replaceAll('{peerId}', '456')
              .replace(/\{arg\w*\}/g, '…')}
          </p>
        </>
      )}
      </section>
      <details>
        <summary>{t('草稿模拟与冲突诊断', 'Simulate draft and diagnose conflicts')}</summary>
        <div className="stack">
          <Select
            value={chat}
            options={chats}
            onChange={(v) => {
              pick(v)
              result(undefined)
            }}
            placeholder={t('选择会话', 'Choose chat')}
          />
          <div className="row">
            <Input
              placeholder={t('用户 ID', 'User ID')}
              value={senderId}
              onChange={(e) => {
                who(e.target.value)
                result(undefined)
              }}
            />
            <Select
              value={role}
              onChange={(v) => {
                as(v)
                result(undefined)
              }}
              options={options(['member', 'admin', 'owner'])}
            />
          </div>
          <Input
            value={content}
            onChange={(e) => {
              type(e.target.value)
              result(undefined)
            }}
            placeholder={t('输入消息', 'Test message')}
          />
          <div className="row">
            {['simulate', 'diagnose'].map((op, i) => (
              <Button
                key={op}
                disabled={!chat || !content.trim() || !senderId.trim() || busy}
                onClick={() => simulate(op)}
              >
                {i ? t('诊断已保存命令', 'Diagnose saved commands') : t('模拟当前草稿', 'Simulate draft')}
              </Button>
            ))}
            <Tag>{t('不会执行', 'Read only')}</Tag>
          </div>
          <small>
            {t(
              '仅校验静态规则，不消耗实时冷却与配额。',
              'Checks static rules without consuming cooldowns or quotas.',
            )}
          </small>
          {output &&
            ('result' in output ? (
              <DecisionView decision={output.result} />
            ) : (
              <>
                <Alert
                  type={output.conflict ? 'warning' : 'info'}
                  title={[
                    output.conflict ? t('命令冲突', 'Conflict') : t('诊断结果', 'Diagnostics'),
                    t('命中', 'Matched') + ' ' + output.matched,
                    t('允许', 'Allowed') + ' ' + output.allowed,
                  ].join(' · ')}
                />
                {output.items?.map((row) => (
                  <div className="line" key={row.id}>
                    <b>{row.name}</b>
                    {row.result ? <DecisionView decision={row.result} /> : row.error}
                  </div>
                ))}
              </>
            ))}
        </div>
      </details>
    </div>
  )
}
