import { useState } from 'react'
import { Alert, Button, Input, InputNumber, Select, Tabs, Tag, Checkbox, App } from 'antd'
import {
  api,
  id,
  date,
  useText,
  Load,
  Panel,
  PagePath,
  Blank,
  useData,
  useAction,
  Confirm,
  type Server,
  type Servers,
} from './common'
import type { Chat, Relay } from './Routes'
import { serverHref } from './serverRoutes'
type Rule = { op: string; servers?: string[]; children?: Rule[]; n?: number }
type Policy = { rule: Rule; graceHours: number; exempt: string[]; version: string }
type Member = { id: string; name: string; joined: number; bot: boolean; role: string }
type Review = Member & { candidate: boolean; bound: Record<string, boolean>; reason: string; match: string }
type Receipt = { id: string; result: string; message: string }
type Batch = { items: Review[]; token: string; canRemove: boolean }
const chatKey = (g: Chat) => [g.adapterId, g.peerType, g.peerId].map(id).join('/')
function Editor({
  rule,
  change,
  servers,
  depth = 1,
}: {
  rule: Rule
  change: (r: Rule) => void
  servers: Server[]
  depth?: number
}) {
  const t = useText(),
    children = rule.children || []
  return (
    <div className="tree stack">
      <div className="row">
        <Select
          value={rule.op}
          options={[
            { value: 'any', label: t('任一满足', 'Any') },
            { value: 'all', label: t('全部满足', 'All') },
            ...(!children.length ? [{ value: 'atLeast', label: t('至少绑定 N 服', 'At least N') }] : []),
          ]}
          onChange={(op) => change({ ...rule, op, n: 1 })}
        />
        {rule.op === 'atLeast' && (
          <InputNumber
            min={1}
            max={Math.max(1, rule.servers?.length || 1)}
            precision={0}
            value={rule.n || 1}
            onChange={(n) => change({ ...rule, n: n || 1 })}
          />
        )}
        {depth < 5 && rule.op !== 'atLeast' && (
          <Button onClick={() => change({ ...rule, children: [...children, { op: 'any' }] })}>
            + {t('条件组', 'Group')}
          </Button>
        )}
      </div>
      <Select
        mode="multiple"
        placeholder={t('选择参与判定的服务器', 'Select servers')}
        value={rule.servers || []}
        options={servers.map((s) => ({ value: s.id, label: s.name, disabled: !s.enabled }))}
        onChange={(ids) => change({ ...rule, servers: ids })}
      />
      {children.map((child, i) => (
        <div key={i}>
          <Editor
            rule={child}
            depth={depth + 1}
            servers={servers}
            change={(r) => change({ ...rule, children: children.map((c, j) => (j === i ? r : c)) })}
          />
          <Button
            type="link"
            onClick={() => change({ ...rule, children: children.filter((_, j) => i !== j) })}
          >
            {t('删除条件组', 'Remove condition group')}
          </Button>
        </div>
      ))}
    </div>
  )
}
function Cleanup({ base, servers, chat }: { base: string; servers: Server[]; chat: Chat }) {
  const t = useText(),
    policy = useData<Policy>(base + 'policy'),
    [draft, set] = useState<Policy>(),
    [preview, show] = useState<Batch>(),
    [selected, pick] = useState<string[]>([]),
    [results, report] = useState<Receipt[]>([]),
    { run, busy } = useAction(),
    { message } = App.useApp()
  const p = draft || policy.data
  const update = (v: Partial<Policy>) => {
    if (p) set({ ...p, ...v })
    show(undefined)
    pick([])
  }
  const reasons: Record<string, string> = {
    protected: t('受保护', 'Protected'),
    exempt: t('豁免', 'Exempt'),
    unknown: t('资料待核实', 'Incomplete'),
    grace: t('入群宽限期', 'Grace period'),
    retained: t('满足条件', 'Retain'),
    permission: t('机器人权限不足', 'Missing permission'),
    candidate: t('建议移除', 'Candidate'),
    removed: t('已移除', 'Removed'),
    failed: t('失败', 'Failed'),
    skipped: t('跳过', 'Skipped'),
    changed: t('状态已变化', 'State changed'),
  }
  return (
    <Load query={policy}>
      {() =>
        p && (
          <div className="stack">
            <h3>{t('满足以下条件的群员将保留', 'Keep members meeting these conditions')}</h3>
            <Editor
              servers={servers}
              rule={p.rule.op ? p.rule : { op: 'any' }}
              change={(rule) => update({ rule })}
            />
            <div className="fields">
              <label>
                {t('豁免账号 ID', 'Exempt IDs')}
                <Select mode="tags" value={p.exempt || []} onChange={(exempt) => update({ exempt })} />
              </label>
              <label>
                {t('入群宽限期（小时）', 'Grace period (hours)')}
                <InputNumber
                  value={p.graceHours}
                  min={0}
                  max={8760}
                  precision={0}
                  onChange={(v) => update({ graceHours: v || 0 })}
                />
              </label>
            </div>
            <p>
              {t(
                '群主、管理员、已识别的机器人和资料不完整的成员将跳过。预览有效期 5 分钟。',
                'Owners, admins, recognized bots and incomplete profiles are skipped. Previews expire after five minutes.',
              )}
            </p>
            <div className="row">
              <Button
                type="primary"
                disabled={!draft || busy}
                onClick={() =>
                  run(async () => {
                    const next = await api<Policy>(base + 'policy', 'PUT', p)
                    set(undefined)
                    policy.reload()
                    void message.success(t('策略已保存', 'Saved'))
                    if (!next.version) throw Error('Missing version')
                  })
                }
              >
                {t('保存策略', 'Save policy')}
              </Button>
              <Button
                disabled={!!draft || !p.version}
                loading={busy}
                onClick={() =>
                  run(async () => {
                    show(undefined)
                    pick([])
                    report([])
                    show(await api<Batch>(base + 'preview', 'POST', {}))
                  })
                }
              >
                {t('生成清理预览', 'Preview cleanup')}
              </Button>
            </div>
            {preview && (
              <>
                {!preview.canRemove && (
                  <Alert type="warning" title={t('机器人缺少群管理权限', 'Bot lacks moderation rights')} />
                )}
                {preview.items?.map((v) => (
                  <div key={v.id} className="line">
                    <Checkbox
                      disabled={!v.candidate}
                      checked={selected.includes(v.id)}
                      onChange={(e) =>
                        pick(e.target.checked ? [...selected, v.id] : selected.filter((x) => x !== v.id))
                      }
                    >
                      {v.name} · {v.id}
                      <p>{v.joined ? date(new Date(v.joined * 1000).toISOString()) : '—'}</p>
                    </Checkbox>
                    <div>
                      {Object.entries(v.bound).map(([sid, yes]) => (
                        <Tag color={yes ? 'green' : 'default'} key={sid}>
                          {servers.find((s) => s.id === sid)?.name || sid} {yes ? '✓' : '×'}
                        </Tag>
                      ))}
                      <p>
                        {reasons[v.reason]} ·{' '}
                        {v.match
                          ?.replaceAll('atLeast', t('至少', 'At least'))
                          .replaceAll('any', t('任一', 'Any'))
                          .replaceAll('all', t('全部', 'All'))}
                      </p>
                    </div>
                  </div>
                ))}
                <Confirm
                  disabled={!selected.length}
                  label={t('移除选中成员', 'Remove selected') + ' (' + selected.length + ')'}
                  question={
                    chat.name +
                    ' / ' +
                    chat.peerId +
                    ' · ' +
                    t('确认移除以下群员？执行前会再次检查。', 'Recheck and remove these users?') +
                    ' ' +
                    selected.join(', ')
                  }
                  action={async () => {
                    report(
                      await api<Receipt[]>(base + 'execute', 'POST', { token: preview.token, ids: selected }),
                    )
                    show(undefined)
                    pick([])
                  }}
                />
              </>
            )}
            {results.map((v) => (
              <p key={v.id}>
                {v.id} · {reasons[v.result]} · {reasons[v.message] || v.message}
              </p>
            ))}
          </div>
        )
      }
    </Load>
  )
}
function Related({ server, chat, relay }: { server: Server; chat: Chat; relay?: Relay }) {
  const t = useText(),
    path = 'servers/' + id(server.id) + '/',
    links = useData<(Chat & { commandsEnabled: boolean; enabled: boolean; allowedCommands: string[] })[]>(
      path + 'groups',
    )
  return (
    <div className="line">
      <b>{server.name}</b>
      <Load query={links}>
        {(list) => {
          const v = list.find((x) => chatKey(x) === chatKey(chat))
          return (
            <div className="row">
              <a href={serverHref(server.id, 'bindings')}>
                {JSON.parse(server.detail || '{}')?.requireBinding
                  ? t('进服需绑定', 'Binding required')
                  : t('自由进入', 'Open')}
              </a>
              <a href={serverHref(server.id, 'links')}>
                {!v?.enabled
                  ? t('关联停用', 'Inactive')
                  : v.commandsEnabled
                    ? t('允许命令', 'Commands') + ' ' + (v.allowedCommands.length || t('全部', 'All'))
                    : t('命令关闭', 'Commands off')}
              </a>
              <a href={'#/routes?view=messages&chat=' + id(JSON.stringify([chat.adapterId, chat.peerId]))}>
                {t('消息连接', 'Message route')} · {relay?.state || '—'}
              </a>
            </div>
          )
        }}
      </Load>
    </div>
  )
}
function Detail({ chat, servers }: { chat: Chat; servers: Servers }) {
  const t = useText(),
    params = new URLSearchParams(location.hash.split('?')[1]),
    [tab, changeTab] = useState(params.get('tab') || 'overview'),
    base = 'chats/' + id(chat.adapterId) + '/' + id(chat.peerId) + '/',
    official = chat.platform.toLowerCase() === 'qqbot',
    supported = (official || chat.platform.toLowerCase() === 'onebot11') && chat.peerType === 'group'
  params.delete('tab')
  const select = (name: string) => {
    const next = new URLSearchParams(params)
    next.set('tab', name)
    history.replaceState(null, '', location.hash.split('?')[0] + '?' + next)
    changeTab(name)
  }
  const linked = servers.data?.filter((s) => chat.serverIds?.includes(s.id)) || []
  const members = useData<Member[]>(tab === 'members' && supported ? base + 'members' : ''),
    audit = useData<{ at: string; detail: Receipt & Policy }[]>(
      tab === 'audit' && supported ? base + 'audit' : '',
    ),
    rules = useData<Relay[]>('routes')
  const tabs = [
    ['overview', t('概览', 'Overview')],
    ['members', t('群成员', 'Members')],
    ['links', t('关联服务器', 'Linked servers')],
    ['cleanup', t('未绑定成员清理', 'Member cleanup')],
    ['settings', t('群聊设置', 'Settings')],
    ['audit', t('操作记录', 'History')],
  ]
  return (
    <>
      <PagePath
        items={[
          { title: t('适配器', 'Adapters') },
          { title: t('群聊管理', 'Group chats'), href: '#/groups?' + params },
          { title: chat.name || chat.peerId },
          { title: tabs.find(([key]) => key === tab)?.[1] || tab },
        ]}
      />
      <Panel
        className="detail-heading"
        title={chat.name || chat.peerId}
        extra={
          <Tag color={chat.online ? 'success' : 'default'}>
            {chat.online ? t('账号在线', 'Account online') : t('账号离线', 'Account offline')}
          </Tag>
        }
      >
        <div className="facts">
          {[
            [t('所属账号', 'Account'), chat.account],
            [t('平台', 'Platform'), chat.platform],
            [chat.peerType, chat.peerId],
            [t('关联服务器', 'Linked servers'), linked.length],
          ].map(([k, v]) => (
            <div key={k}>
              <small>{k}</small>
              <b>{v}</b>
            </div>
          ))}
        </div>
        <Tabs activeKey={tab} onChange={select} items={tabs.map(([key, label]) => ({ key, label }))} />
      </Panel>
      <Panel>
        {(tab === 'overview' || tab === 'links') && (
          <>
            {linked.length ? (
              linked.map((s) => (
                <Related
                  key={s.id}
                  server={s}
                  chat={chat}
                  relay={rules.data?.find(
                    (r) => r.serverId === s.id && r.adapterId === chat.adapterId && r.groupId === chat.peerId,
                  )}
                />
              ))
            ) : (
              <Blank text={t('请从服务器的会话关联中添加该群', 'Link this chat from a server first')} />
            )}
          </>
        )}
        {tab === 'settings' && (
          <div className="stack">
            <Button onClick={() => select('cleanup')}>
              {t('管理群员保留策略', 'Manage retention policy')}
            </Button>
            <p>{t('群名片同步和退群处理暂未开放', 'Group card sync and leave actions are unavailable')}</p>
          </div>
        )}
        {['members', 'cleanup', 'audit'].includes(tab) && !supported && (
          <Alert
            title={t(
              '此协议或会话不支持成员管理',
              'Membership management is unavailable on this platform or chat',
            )}
          />
        )}
        {supported && ['members', 'cleanup'].includes(tab) && (
          <Alert
            type="info"
            showIcon
            title={
              official
                ? t(
                    'QQ 群成员查询需要接口白名单。移除还需机器人管理端和群主授权。',
                    'QQ member queries require allowlist access. Removal also needs bot console and group owner approval.',
                  )
                : t(
                    'OneBot 11 没有统一的机器人标记。请把未识别的机器人加入豁免名单。',
                    'OneBot 11 has no standard bot flag. Exempt any unrecognized bots manually.',
                  )
            }
          />
        )}
        {supported && tab === 'members' && (
          <Load query={members}>
            {(rows) =>
              rows.map((m) => (
                <div className="line" key={m.id}>
                  <a href={'#/people?q=' + id(m.id) + '&profile=' + id((official ? 'qqbot/' : 'qq/') + m.id)}>
                    {m.name} · {m.id}
                  </a>
                  <Tag>{m.role}</Tag>
                  {m.joined ? date(new Date(m.joined * 1000).toISOString()) : '—'}
                </div>
              ))
            }
          </Load>
        )}
        {supported && tab === 'cleanup' && <Cleanup chat={chat} base={base} servers={linked} />}
        {supported && tab === 'audit' && (
          <Load query={audit}>
            {(rows) =>
              rows.length ? (
                rows.map((v, i) => (
                  <div className="line" key={i}>
                    {date(v.at)}{' '}
                    {v.detail.version
                      ? t('保存保留策略', 'Policy saved')
                      : v.detail.id + ' · ' + v.detail.result + ' · ' + v.detail.message}
                  </div>
                ))
              ) : (
                <Blank />
              )
            }
          </Load>
        )}
      </Panel>
    </>
  )
}
export default function Chats({ list, servers }: { list: Server[]; servers: Servers }) {
  const t = useText(),
    q = useData<Chat[]>('chats'),
    params = new URLSearchParams(location.hash.split('?')[1]),
    account = params.get('account') || undefined,
    platform = params.get('platform') || undefined,
    sid = params.get('serverId') || undefined,
    text = params.get('q') || '',
    [, redraw] = useState(0),
    { busy, run } = useAction(),
    [errors, report] = useState<string[]>([])
  const update = (field: string, value?: string) => {
    if (value) params.set(field, value)
    else params.delete(field)
    history.replaceState(null, '', location.hash.split('?')[0] + '?' + params)
    redraw((v) => v + 1)
  }
  const key = location.hash.split('?')[0].split('/').slice(2).join('/')
  return (
    <Load query={q}>
      {(rows) => {
        if (key) {
          const chat = rows.find((g) => chatKey(g) === key)
          return chat ? (
            <Detail chat={chat} servers={servers} />
          ) : (
            <>
              <PagePath
                items={[
                  { title: t('群聊管理', 'Group chats'), href: '#/groups' },
                  { title: t('群聊不存在', 'Chat not found') },
                ]}
              />
              <Blank />
            </>
          )
        }
        const shown = rows.filter(
          (g) =>
            (!account || account === g.adapterId) &&
            (!platform || platform === g.platform) &&
            (!sid || g.serverIds?.includes(sid)) &&
            (g.name + ' ' + g.peerId).toLowerCase().includes(text.toLowerCase()),
        )
        return (
          <Panel
            title={t('会话目录', 'Conversations')}
            extra={
              <Button
                loading={busy}
                onClick={() =>
                  run(async () => {
                    const result = await Promise.all(
                      list
                        .filter((a) => !account || a.id === account)
                        .map(async (a) => {
                          const v = await api<{ discoveryError?: string }>(
                            'social/groups?adapterId=' + id(a.id),
                          )
                          return v.discoveryError ? a.name + ' · ' + v.discoveryError : ''
                        }),
                    )
                    report(result.filter(Boolean))
                    q.reload()
                  })
                }
              >
                {t('发现群聊', 'Discover chats')}
              </Button>
            }
          >
            <div className="fields">
              <Input
                allowClear
                value={text}
                onChange={(e) => update('q', e.target.value)}
                placeholder={t('群名、群号', 'Name or ID')}
              />
              <Select
                allowClear
                placeholder={t('账号', 'Account')}
                options={list.map((a) => ({ value: a.id, label: a.name }))}
                value={account}
                onChange={(v) => update('account', v)}
              />
              <Select
                allowClear
                placeholder={t('平台', 'Platform')}
                options={[...new Set(list.map((a) => JSON.parse(a.detail).adapterType as string))].map(
                  (value) => ({ value, label: value }),
                )}
                value={platform}
                onChange={(v) => update('platform', v)}
              />
              <Select
                allowClear
                placeholder={t('服务器', 'Server')}
                options={servers.data?.map((s) => ({ value: s.id, label: s.name }))}
                value={sid}
                onChange={(v) => update('serverId', v)}
              />
            </div>
            {errors.map((v) => (
              <Alert key={v} title={v} type="warning" />
            ))}
            {shown.length ? (
              shown.map((g) => (
                <div key={chatKey(g)} className="line">
                  <div>
                    <b>{g.name}</b> <Tag>{g.peerType}</Tag>
                    <p>
                      {g.account} · {g.platform} · {g.peerId}
                    </p>
                  </div>
                  <a href={'#/groups/' + chatKey(g) + '?' + params}>{t('管理', 'Manage')}</a>
                </div>
              ))
            ) : (
              <Blank
                text={t(
                  '点击发现群聊，QQ 官方群需先收到消息',
                  'Discover chats. QQ Bot groups appear after receiving messages.',
                )}
              />
            )}
          </Panel>
        )
      }}
    </Load>
  )
}
