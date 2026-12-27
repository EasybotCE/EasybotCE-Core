import { useRef, useState } from 'react'
import { Button, Input, Switch, Select, Drawer, Segmented, Alert, Tag } from 'antd'
import {
  useText,
  api,
  id,
  Panel,
  Load,
  Blank,
  Confirm,
  useData,
  useAction,
  date,
  type Servers,
} from './common'
import { serverHref } from './serverRoutes'
export type Chat = {
  adapterId: string
  peerId: string
  peerType: string
  name: string
  account: string
  platform: string
  online: boolean
  serverIds: string[]
}
export type Relay = {
  id?: string
  serverId: string
  adapterId: string
  groupId: string
  direction: string
  enabled: boolean
  state?: string
  mcFormat: string
  socialFormat: string
  excludePrefixes?: string[]
  recent?: { at: string; direction: string; error?: string }[]
}
const pair = (a: string, g: string) => JSON.stringify([a, g])
const defaults = {
  direction: 'both',
  enabled: true,
  mcFormat: '[{server}] {player}: {content}',
  socialFormat: '[{group}] {sender}: {content}',
}
const colors: Record<string, string> = {
  ready: '#13a382',
  offline: '#d58921',
  invalid: '#db495c',
  paused: '#9096ad',
}
export default function Sync({ servers }: { servers: Servers }) {
  const t = useText(),
    rules = useData<Relay[]>('sync', 10000),
    chats = useData<Chat[]>('chats', 15000),
    [draft, set] = useState<Relay>(),
    [mode, view] = useState(() => (innerWidth <= 800 ? 'list' : 'map')),
    [zoom, scale] = useState(1),
    [q, search] = useState(''),
    [focus, focusNode] = useState(new URLSearchParams(location.hash.split('?')[1]).get('chat') || ''),
    [link, enable] = useState(false),
    { run, busy } = useAction()
  const recent = rules.data?.find((r) => r.id === draft?.id)?.recent ?? draft?.recent ?? []
  const pan = useRef<number[]>([]),
    drag = useRef(''),
    [wire, draw] = useState<number[]>()
  const groups = (chats.data || []).filter((g) => g.peerType === 'group'),
    fleet = servers.data || []
  const key = (g: Chat) => pair(g.adapterId, g.peerId),
    target = (r: Relay) => pair(r.adapterId, r.groupId)
  const name = (g: Chat) => g.name + ' · ' + g.account + ' / ' + g.peerId
  const node = (r: Relay) => groups.find((g) => key(g) === target(r))
  const server = (r: Relay) => fleet.find((s) => s.id === r.serverId)
  const directions = [
    { value: 'both', label: t('双向', 'Both') },
    { value: 'mc2social', label: t('服务器 → 群聊', 'Server → Chat') },
    { value: 'social2mc', label: t('群聊 → 服务器', 'Chat → Server') },
  ]
  const status: Record<string, string> = {
    ready: t('就绪', 'Ready'),
    paused: t('暂停', 'Paused'),
    invalid: t('关联异常', 'Invalid link'),
    offline: t('依赖离线', 'Offline'),
  }
  const edit = (v?: Relay) => {
    enable(false)
    set(v)
  }
  const create = (serverId = '', g?: Chat) =>
    edit({ ...defaults, serverId, adapterId: g?.adapterId || '', groupId: g?.peerId || '' })
  const match = (s: string) => s.toLowerCase().includes(q.trim().toLowerCase())
  const rows = (rules.data || []).filter(
    (r) =>
      (!focus || focus === r.serverId || focus === target(r)) &&
      match([server(r)?.name, r.serverId, node(r)?.name, node(r)?.account, r.groupId].join(' ')),
  )
  const left = fleet.filter((s) => match(s.name) || rows.some((r) => r.serverId === s.id)),
    right = groups.filter((g) => match(name(g)) || rows.some((r) => target(r) === key(g)))
  const height = Math.max(330, Math.max(left.length, right.length) * 94 + 56)
  const links = useData<
    { adapterId: string; peerType: string; peerId: string; enabled: boolean; linked: boolean }[]
  >(draft?.serverId ? 'servers/' + id(draft.serverId) + '/groups' : '')
  const active = links.data?.find(
    (v) =>
      v.peerType === 'group' && v.adapterId === draft?.adapterId && v.peerId === draft?.groupId && v.linked,
  )
  const save = async (v: Relay) => {
    const { serverId, adapterId, groupId, direction, enabled, mcFormat, socialFormat } = v
    await api('sync' + (v.id ? '/' + id(v.id) : ''), v.id ? 'PUT' : 'POST', {
      serverId,
      adapterId,
      groupId,
      direction,
      enabled,
      mcFormat,
      socialFormat,
      excludePrefixes: v.excludePrefixes || [],
      link,
    })
    rules.reload()
    chats.reload()
    edit()
  }
  return (
    <>
      <div className="between">
        <h1>{t('互通', 'Chat relay')}</h1>
        <Button type="primary" onClick={() => create()}>
          + {t('创建互通', 'New relay')}
        </Button>
      </div>
      <Panel>
        <div className="between">
          <div className="row">
            <Segmented
              value={mode}
              options={[
                { value: 'map', label: t('画布', 'Canvas') },
                { value: 'list', label: t('列表', 'List') },
              ]}
              onChange={view}
            />
            <Input
              style={{ width: 205 }}
              allowClear
              value={q}
              onChange={(e) => search(e.target.value)}
              placeholder={t('搜索服务器或群聊', 'Server or chat')}
            />
            {focus && <Button onClick={() => focusNode('')}>{t('清除选择', 'Clear selection')}</Button>}
          </div>
          {mode === 'map' && (
            <div className="row">
              <Button onClick={() => scale(Math.max(0.55, zoom - 0.15))}>−</Button>
              <Button onClick={() => scale(1)}>{Math.round(zoom * 100)}%</Button>
              <Button onClick={() => scale(Math.min(2, zoom + 0.15))}>+</Button>
            </div>
          )}
        </div>
        <Load query={servers}>
          {() => (
            <Load query={chats}>
              {() => (
                <Load query={rules}>
                  {() => (
                    <>
                      {mode === 'map' && (
                        <>
                          <p>
                            {t(
                              '从服务器拖到群聊建立互通。点击节点筛选，点击连线编辑。',
                              'Drag a server to a chat. Select nodes to filter and lines to edit.',
                            )}
                          </p>
                          <div
                            className="graph"
                            onPointerDown={(e) => {
                              if (!(e.target as Element).closest('g,path')) {
                                pan.current = [
                                  e.clientX + e.currentTarget.scrollLeft,
                                  e.clientY + e.currentTarget.scrollTop,
                                ]
                                e.currentTarget.setPointerCapture(e.pointerId)
                              }
                            }}
                            onPointerMove={(e) => {
                              if (pan.current.length)
                                e.currentTarget.scrollTo(
                                  pan.current[0] - e.clientX,
                                  pan.current[1] - e.clientY,
                                )
                            }}
                            onPointerUp={() => {
                              pan.current = []
                              drag.current = ''
                              draw(undefined)
                            }}
                            onPointerCancel={() => {
                              pan.current = []
                              drag.current = ''
                              draw(undefined)
                            }}
                          >
                            <svg
                              width={840 * zoom}
                              height={height * zoom}
                              viewBox={'0 0 840 ' + height}
                              onPointerMove={(e) => {
                                if (drag.current) {
                                  const rect = e.currentTarget.getBoundingClientRect()
                                  draw([(e.clientX - rect.left) / zoom, (e.clientY - rect.top) / zoom])
                                }
                              }}
                            >
                              <defs>
                                {Object.entries(colors).map(([state, color]) => (
                                  <marker
                                    key={state}
                                    id={'arrow-' + state}
                                    orient="auto-start-reverse"
                                    markerWidth="8"
                                    markerHeight="8"
                                    refX="7"
                                    refY="4"
                                  >
                                    <path d="M0,0 L8,4 L0,8Z" fill={color} />
                                  </marker>
                                ))}
                              </defs>
                              {rows.map((r) => {
                                const i = left.findIndex((s) => s.id === r.serverId),
                                  j = right.findIndex((g) => key(g) === target(r)),
                                  a = i * 94 + 58,
                                  b = j * 94 + 58,
                                  state = r.state || 'invalid',
                                  marker = 'url(#arrow-' + state + ')'
                                return i < 0 || j < 0 ? null : (
                                  <g key={r.id} onClick={() => edit(r)}>
                                    <title>{status[state]}</title>
                                    <path
                                      d={'M280 ' + a + ' C440 ' + a + ' 400 ' + b + ' 560 ' + b}
                                      fill="none"
                                      stroke="transparent"
                                      strokeWidth={18}
                                      pointerEvents="stroke"
                                    />
                                    <path
                                      d={'M280 ' + a + ' C440 ' + a + ' 400 ' + b + ' 560 ' + b}
                                      fill="none"
                                      stroke={colors[state]}
                                      pointerEvents="none"
                                      strokeWidth={3}
                                      strokeDasharray={state === 'ready' ? undefined : '7 5'}
                                      markerStart={r.direction === 'mc2social' ? undefined : marker}
                                      markerEnd={r.direction === 'social2mc' ? undefined : marker}
                                    />
                                  </g>
                                )
                              })}
                              {wire && (
                                <line
                                  x1={280}
                                  y1={58 + 94 * left.findIndex((s) => s.id === drag.current)}
                                  x2={wire[0]}
                                  y2={wire[1]}
                                  stroke="var(--accent)"
                                  strokeWidth={2}
                                  pointerEvents="none"
                                />
                              )}
                              {[
                                ...left.map((s) => ({
                                  node: s.id,
                                  title: s.name,
                                  sub:
                                    s.bridge?.state === 'online'
                                      ? t('在线', 'Online')
                                      : s.bridge?.state === 'offline'
                                        ? t('离线', 'Offline')
                                        : s.bridge?.state || '—',
                                  online: s.enabled && s.bridge?.state === 'online',
                                })),
                                ...right.map((g) => ({
                                  node: key(g),
                                  title: g.name,
                                  sub: g.account + ' / ' + g.peerId,
                                  online: g.online,
                                })),
                              ].map((n, i) => {
                                const source = i < left.length
                                return (
                                  <g
                                    key={n.node}
                                    transform={
                                      'translate(' +
                                      (source ? 22 : 560) +
                                      ',' +
                                      (24 + 94 * (source ? i : i - left.length)) +
                                      ')'
                                    }
                                    onClick={() => focusNode(focus === n.node ? '' : n.node)}
                                    onPointerDown={(e) => {
                                      if (source) {
                                        drag.current = n.node
                                        if (e.currentTarget.hasPointerCapture(e.pointerId))
                                          e.currentTarget.releasePointerCapture(e.pointerId)
                                      }
                                    }}
                                    onPointerUp={() => {
                                      if (!source && drag.current)
                                        create(drag.current, right[i - left.length])
                                    }}
                                  >
                                    <title>
                                      {n.title} · {n.sub}
                                    </title>
                                    <rect
                                      width="258"
                                      height="68"
                                      rx="10"
                                      fill="var(--paper)"
                                      stroke={focus === n.node ? 'var(--accent)' : 'var(--rule)'}
                                    />
                                    <circle
                                      cx={18}
                                      cy={23}
                                      r={4}
                                      fill={n.online ? colors.ready : colors.paused}
                                    />
                                    <text x={32} y={28} fill="var(--text)" fontWeight="600">
                                      {n.title.slice(0, 15)}
                                    </text>
                                    <text x={32} y={49} fontSize={12} fill="var(--dim)">
                                      {n.sub.slice(0, 28)}
                                    </text>
                                  </g>
                                )
                              })}
                            </svg>
                          </div>
                          <div className="row">
                            {Object.entries(status).map(([k, v]) => (
                              <Tag color={colors[k]} key={k}>
                                {v}
                              </Tag>
                            ))}
                          </div>
                        </>
                      )}
                      {rows.length ? (
                        rows.map((r) => (
                          <div className="line" key={r.id}>
                            <div>
                              <b>
                                {server(r)?.name || r.serverId}{' '}
                                {r.direction === 'both' ? '↔' : r.direction === 'mc2social' ? '→' : '←'}{' '}
                                {node(r) ? name(node(r)!) : r.groupId}
                              </b>
                              <p>
                                {status[r.state!]} · {r.recent?.[0]?.error || date(r.recent?.[0]?.at)}
                              </p>
                            </div>
                            <Button onClick={() => edit(r)}>{t('配置', 'Configure')}</Button>
                          </div>
                        ))
                      ) : (
                        <Blank text={t('没有匹配的互通关系', 'No matching relays')} />
                      )}
                    </>
                  )}
                </Load>
              )}
            </Load>
          )}
        </Load>
      </Panel>
      {draft && (
        <Drawer open size={528} title={t('互通配置', 'Relay settings')} onClose={() => edit()}>
          <div className="stack">
            <Select
              placeholder={t('服务器', 'Server')}
              options={fleet.map((s) => ({ label: s.name, value: s.id }))}
              value={draft.serverId || undefined}
              onChange={(serverId) => edit({ ...draft, serverId })}
            />
            <Select
              showSearch={{ optionFilterProp: 'label' }}
              placeholder={t('选择账号与群聊', 'Account and chat')}
              value={draft.groupId ? target(draft) : undefined}
              options={groups.map((g) => ({ value: key(g), label: name(g) }))}
              onChange={(v) => {
                const [adapterId, groupId] = JSON.parse(v)
                edit({ ...draft, adapterId, groupId })
              }}
            />
            {links.error && <Alert type="error" title={links.error} />}
            {active && !active.enabled && (
              <Alert
                type="warning"
                title={
                  <a href={serverHref(draft.serverId, 'links')}>
                    {t(
                      '会话关联已停用，前往服务器启用',
                      'Conversation disabled. Enable it in server settings.',
                    )}
                  </a>
                }
              />
            )}
            {draft.groupId && links.data && !active && (
              <label>
                <Switch checked={link} onChange={enable} />{' '}
                {t('同时建立会话关联，保持命令关闭', 'Create link with commands off')}
              </label>
            )}
            {active && !active.enabled && (
              <a href={serverHref(draft.serverId, 'links')}>
                {t('前往服务器启用该关联', 'Enable the link on this server')}
              </a>
            )}
            <Select
              options={directions}
              value={draft.direction}
              onChange={(direction) => set({ ...draft, direction })}
            />
            <label>
              {t('额外过滤消息前缀（双向）', 'Additional excluded prefixes (both ways)')}
              <Select
                mode="tags"
                maxCount={32}
                value={draft.excludePrefixes || []}
                onChange={(excludePrefixes) => set({ ...draft, excludePrefixes })}
                placeholder={t('输入前缀后按回车', 'Press Enter after each prefix')}
              />
            </label>
            {(['mcFormat', 'socialFormat'] as const).map((k, i) => (
              <label key={k}>
                {directions[i + 1].label}
                <Input
                  value={draft[k]}
                  placeholder={defaults[k]}
                  onChange={(e) => set({ ...draft, [k]: e.target.value })}
                />
                <small>
                  {t('示例', 'Example')} ·{' '}
                  {(draft[k] || defaults[k])
                    .replace('{server}', server(draft)?.name || '…')
                    .replace('{group}', draft.groupId)
                    .replace('{sender}', 'Alex')
                    .replace('{player}', 'Steve')
                    .replace('{content}', 'Hello')}
                </small>
              </label>
            ))}
            <p>
              {t(
                '自动过滤自身消息、绑定请求和游戏指令。',
                'Self messages, binding requests and game commands are filtered.',
              )}
            </p>
            <label>
              <Switch checked={draft.enabled} onChange={(enabled) => set({ ...draft, enabled })} />{' '}
              {t('启用互通', 'Enable relay')}
            </label>
            <div className="row">
              <Button
                type="primary"
                disabled={!node(draft) || !links.data || !(active ? active.enabled : link)}
                loading={busy}
                onClick={() => run(() => save(draft))}
              >
                {t('保存', 'Save')}
              </Button>
              {draft.id && (
                <Confirm
                  label={t('删除', 'Delete')}
                  question={t(
                    '删除互通规则？会话关联将保留。',
                    'Delete this relay and retain the chat link?',
                  )}
                  action={async () => {
                    await api('sync/' + id(draft.id!), 'DELETE')
                    rules.reload()
                    edit()
                  }}
                />
              )}
            </div>
            <h3>{t('最近发送记录', 'Recent dispatches')}</h3>
            {recent.length ? recent.map((v, index) => (
              <p key={v.at + "-" + index}>
                {date(v.at)} · {v.direction} · {v.error || t('已发送', 'Sent')}
              </p>
            )) : <Blank />}
          </div>
        </Drawer>
      )}
    </>
  )
}
