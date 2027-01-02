import { useId, useState } from 'react'
import { Input, InputNumber, Select, Button, Switch, Alert, Tag, Segmented } from 'antd'
import { api, id, pretty, useData, useText, useAction, type Server } from './common'
import { ReplyEditor } from './ReplyEditor'

export type Decision = {
  allowed: boolean
  matched: boolean
  reason: string
  reply?: string
}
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
    game_unsafe: t('参数或模板不安全', 'Unsafe template or arguments'),
    player_unsupported: t('插件不支持玩家身份执行', 'Plugin cannot execute as player'),
    player_offline: t('本服绑定玩家不在线', 'Bound player offline'),
    game_unknown: t('指令结果未确认', 'Command result unconfirmed'),
    game_submitted: t('已提交至服务器', 'Submitted to server'),
    game_accepted: t('插件已接受', 'Accepted by plugin'),
    game_result: t('插件返回执行结果', 'Plugin returned a result'),
    papi_offline: t('本服 Bridge 未连接', 'Server Bridge is offline'),
    game_offline: 'Bridge 离线',
    game_rejected: '插件拒绝了指令',
    game_unavailable: '本服控制台不可用',
    papi_timeout: t('PAPI 查询超时', 'PAPI query timed out'),
    papi_unavailable: t('PAPI 查询服务不可用', 'PAPI query is unavailable'),
    papi_query_failed: t(
      '插件拒绝 PAPI 查询或缺少 PlaceholderAPI',
      'Plugin rejected the query or PlaceholderAPI is missing',
    ),
    papi_unresolved: t('变量未解析，请检查所需扩展', 'Token unresolved. Check installed expansions'),
    papi_invalid_result: t('PAPI 返回格式无效', 'Invalid PAPI response'),
    papi_player_unknown: t('本服尚未上报绑定玩家名称', 'Bound player name not reported by this server'),
    binding_required: t('用户尚未在本服绑定', 'User not bound on this server'),
    binding_check_unavailable: t('绑定服务不可用', 'Binding service unavailable'),
    binding_check_failed: t('查询绑定失败', 'Binding lookup failed'),
    invalid_arguments: t('参数不符合要求', 'Invalid arguments'),
    reply_too_long: t('回复超过长度限制', 'Reply too long'),
  }
  return (
    <div>
      <Tag>{d.matched ? t('已命中', 'Matched') : t('未命中', 'No match')}</Tag>
      <Tag color={d.allowed ? 'success' : 'warning'}>{d.allowed ? t('允许', 'Allowed') : t('拒绝', 'Denied')}</Tag>
      {!d.allowed && (reasons[d.reason] || d.reason)}
      {d.reply && <pre>{d.reply}</pre>}
    </div>
  )
}
type Peer = { adapterId: string; peerId: string; peerType: string }
type Chat = Peer & { linked: boolean; name: string }
type Action = {
  command?: string
  executor?: string
  type: string
  papiPlayer?: string
  templateId?: string
  itemKey?: string
  fallbackOnFailure?: boolean
  textFallback?: string
}
type Config = {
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
export type EditorMode = 'text' | 'command' | 'papi'

export function Studio({
  mode,
  draft,
  base,
  change,
  copy,
  target,
}: {
  mode: EditorMode
  draft: Draft
  base: string
  change: (d: Draft) => void
  copy?: (sid: string, d: Draft) => void
  target: string
}) {
  const editorId = useId()
  const t = useText(),
    accounts = useData<Server[]>('adapter/list'),
    groups = useData<Chat[]>(base + 'groups'),
    servers = useData<Server[]>('servers'),
    roles = useData<Server[]>(base + 'records/command-identities'),
    templates = useData<{ templateId: string; enabled: boolean }[]>(base + 'templates'),
    resources = useData<Server[]>('templates')
  const [previousImage, keepImage] = useState<Action>()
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
  const switchMode = (next: EditorMode) => {
    if (next === 'command' && action.type !== 'minecraft')
      save({ action: { type: 'minecraft', executor: 'player', command: '' } })
    if (next === 'papi' && !image && action.type !== 'papi') save({ action: { type: 'papi', papiPlayer: 'auto' } })
    if (next === 'text' && ['papi', 'minecraft'].includes(action.type || '')) save({ action: { type: 'text' } })
  }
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
          ? {
              event,
              draftId: draft.id,
              detail: draft.detail,
              enabled: draft.enabled,
            }
          : { event },
      )
      result(response)
    })
  return (
    <div className="studio-editor">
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
      <Segmented
        name={editorId + '-mode'}
        aria-label={t('动作类型', 'Action type')}
        block
        value={mode}
        options={[
          { value: 'text', label: t('文本', 'Text') },
          { value: 'command', disabled: image, label: t('指令', 'Command') },
          { value: 'papi', label: 'PAPI', disabled: image },
        ]}
        onChange={switchMode}
      />
      {mode === 'command' ? (
        <div className="stack">
          <label>
            {t('执行身份', 'Execute as')}
            <Select
              value={action.executor}
              options={[
                {
                  value: 'player',
                  label: t('本服已绑定的在线玩家', 'Bound online player'),
                },
                {
                  value: 'console',
                  label: t('服务器控制台', 'Server console'),
                },
              ]}
              onChange={(executor) => save({ action: { ...action, executor } })}
            />
          </label>
          <label>
            {t('指令模板', 'Command template')}
            <Input
              value={action.command}
              maxLength={1024}
              placeholder="say {arg1}"
              onChange={(e) => save({ action: { ...action, command: e.target.value } })}
            />
          </label>
          <small>
            {t(
              '参数使用 {arg1} 至 {arg32}，只接受字母、数字、下划线和短横线。请配置参数数量。',
              'Use {arg1} through {arg32}. Set argument limits. Only letters, digits, underscores and hyphens are accepted.',
            )}
          </small>
          <Alert
            type="warning"
            title={
              action.executor === 'console'
                ? t(
                    '控制台拥有最高权限，请限制触发身份和会话。',
                    'Console privileges. Restrict roles and conversations.',
                  )
                : t(
                    '需要插件支持以玩家身份执行，玩家离线时拒绝。',
                    'Requires player execution support and an online player.',
                  )
            }
          />
        </div>
      ) : (
        <>
          {mode === 'papi' && (
            <label>
              {t('PAPI 玩家来源', 'PAPI player context')}
              <Select
                value={action.papiPlayer || 'auto'}
                options={[
                  {
                    value: 'auto',
                    label: t('自动 · %player_…% 使用绑定玩家', 'Auto · use bound player for %player_…%'),
                  },
                  {
                    value: 'bound',
                    label: t('本服最早绑定的玩家', 'First player bound on this server'),
                  },
                  {
                    value: 'server',
                    label: t('仅服务器 · 不传玩家', 'Server only · no player'),
                  },
                ]}
                onChange={(papiPlayer) => save({ action: { ...action, papiPlayer } })}
              />
            </label>
          )}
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
                  options={items.data?.items?.map((i) => ({
                    label: i.name || i.key,
                    value: i.key,
                  }))}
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
            <ReplyEditor papi={mode === 'papi'} value={text} change={edit} fallback={image} />
          )}
        </>
      )}
      <details open={!draft.id}>
        <summary>{t('权限与触发器', 'Permissions and triggers')}</summary>
        <div className="stack">
          <div className="studio-permission">
            <small>{t('权限', 'Permissions')}</small>
            <Segmented
              name={editorId + '-permissions'}
              aria-label={t('命令权限', 'Command permissions')}
              block
              size="small"
              value={c.permission === 'all' && c.requireBinding ? 'bound' : c.permission}
              options={['all', 'admin', 'bound', 'owner', 'custom'].map((value, i) => ({
                value,
                label: t(
                  ['全员', '管理', '绑定', '群主', '自定义'][i],
                  ['All', 'Admin', 'Bound', 'Owner', 'Custom'][i],
                ),
              }))}
              onChange={(permission) =>
                save({
                  permission: permission === 'bound' ? 'all' : permission,
                  requireBinding: permission === 'bound' || (permission !== 'all' && !!c.requireBinding),
                  identityId: '',
                })
              }
            />
            {c.permission === 'custom' && (
              <Select
                onOpenChange={(open) => {
                  if (open) roles.reload()
                }}
                placeholder={t('选择角色', 'Select role')}
                value={c.identityId || undefined}
                options={roles.data?.map((r) => ({
                  value: r.id,
                  label: r.name,
                  disabled: !r.enabled,
                }))}
                onChange={(identityId) => save({ identityId })}
              />
            )}
            {c.permission !== 'all' && (
              <label className="between">
                {t('同时要求绑定', 'Also require binding')}
                <Switch
                  size="small"
                  checked={c.requireBinding}
                  onChange={(requireBinding) => save({ requireBinding })}
                />
              </label>
            )}
          </div>
          <div className="studio-permission">
            <label className="between">
              {t('图片模式', 'Image mode')}
              <Switch
                size="small"
                disabled={mode !== 'text'}
                aria-label={t('图片模式', 'Image mode')}
                checked={image}
                onChange={(enabled) => {
                  if (image) keepImage(action)
                  save({
                    action: enabled ? previousImage || { type: 'image-template' } : { type: 'text' },
                  })
                }}
              />
            </label>
            <label className="between">
              {t('PAPI 解析', 'Resolve PAPI')}
              <Switch
                aria-label={t('PAPI 解析', 'Resolve PAPI')}
                size="small"
                disabled={image || mode === 'command'}
                checked={action.type === 'papi'}
                onChange={(v) => switchMode(v ? 'papi' : 'text')}
              />
            </label>
          </div>
          <div className="studio-section-title">{t('触发关键词', 'Triggers')}</div>
          <div className="studio-trigger">
            <label>
              {t('前缀', 'Prefix')}
              <Input placeholder="/" value={c.prefix ?? ''} onChange={(e) => save({ prefix: e.target.value })} />
            </label>
            <label>
              {t('关键词', 'Keyword')}
              <Input
                aria-label={t('关键词', 'Keyword')}
                value={c.keyword}
                onChange={(e) => save({ keyword: e.target.value })}
              />
            </label>
            <label>
              {t('匹配方式', 'Match')}
              <Select
                value={c.match}
                options={[
                  { value: 'exact', label: t('精确匹配', 'Exact') },
                  {
                    value: 'regex',
                    label: t('正则表达式', 'Regular expression'),
                  },
                ]}
                onChange={(match) => save({ match, aliases: match === 'regex' ? [] : c.aliases })}
              />
            </label>
            {c.match !== 'regex' && (
              <label>
                {t('别名', 'Aliases')}
                <Select mode="tags" value={c.aliases || []} onChange={(aliases) => save({ aliases })} />
              </label>
            )}
          </div>
        </div>
      </details>
      <details open={!!target}>
        <summary>{t('作用范围', 'Scope')}</summary>
        <div className="stack">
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
                        ? accountList.map((a) => ({
                            value: a.id,
                            label: a.name,
                          }))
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
        </div>
      </details>
      <details>
        <summary>{t('参数与限制', 'Parameters and limits')}</summary>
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
      </details>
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
              '只检查规则，不调用 PAPI，不消耗冷却与配额。',
              'Checks rules without querying PAPI or consuming quotas.',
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
    </div>
  )
}
