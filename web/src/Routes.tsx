import { useEffect, useRef, useState } from 'react'
import { App, Button, Checkbox, Drawer, Input, Segmented, Select, Switch, Tag } from 'antd'
import {
  GlobalOutlined,
  CloudServerOutlined,
  MessageOutlined,
  ApartmentOutlined,
  PlusOutlined,
  SearchOutlined,
  ExpandOutlined,
} from '@ant-design/icons'
import {
  ReactFlow,
  Background,
  Controls,
  MiniMap,
  Position,
  MarkerType,
  type ReactFlowInstance,
  type Node,
  type Edge,
  type Viewport,
} from '@xyflow/react'
import '@xyflow/react/style.css'
import './routes.css'
import { newRouteId } from './routeId'
import { api, useData, type Servers } from './common'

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
  id: string
  type: 'player' | 'message'
  serverId: string
  adapterId?: string
  groupId?: string
  direction?: string
  enabled: boolean
  state?: string
  targetServerId?: string
  link?: boolean
  events?: string[]
  mcFormat?: string
  socialFormat?: string
  excludePrefixes?: string[]
  recent?: {
    at: string
    direction: string
    error?: string
    category: string
  }[]
  mode?: string
  bind?: string
  address?: string
  host?: string
  auth?: string
  forward?: string
  secret?: string
  protocol?: number
  convert?: boolean
  capture?: boolean
}
type Ban = { value: string; server?: string; until?: number }
type Policy = {
  invalid:number
  entries?:Record<string,boolean>
  bodies?:boolean
  channels?:string[]
  bans?: Ban[]
  rate: number
  concurrent: number
  banSeconds: number
  historyDays: number
  hours: number
  mib: number
  count: number
  sessionMiB: number
  capture: boolean
}
type MapData = {
  revision: number
  routes: Relay[]
  layout: Record<string, { x: number; y: number; zoom?: number }>
  policy: Policy
}
type Session = {
  ID: string
  Route: string
  Server: string
  IP: string
  Name: string
  Identity: string
  Reason: string
  Protocol: number
  Up: number
  Down: number
  PingMS: number
  Capture: boolean
}
type Totals = Record<string, [number, number]>
type Frame = {
  sequence: number
  at: number
  deliveries?:Record<string,Relay['recent']>
  messages?: Totals
  gateway?: {
    Sessions?: Session[]
    Risks?: { Reason: string; IP: string; At: string }[]
    Components?: Record<string, string>
    Listeners: Record<string, string>
    Bytes: Totals
    Warning: string
  }
}
const events = {
  chat: '聊天',
  join: '进服',
  leave: '离服',
  death: '死亡',
  player: '玩家资料',
  status: '状态',
  command: '命令',
  binding: '绑定',
  admin: '管理',
}
const groupKey = (a?: string, g?: string) => JSON.stringify([a, g])
const opts = (m: Record<string, string>) => Object.entries(m).map(([value, label]) => ({ value, label }))
const target = (r: Relay) => r.targetServerId || groupKey(r.adapterId, r.groupId)
const activity = (f: Frame, r: Relay) => (r.type === 'player' ? f.gateway?.Bytes[r.id] : f.messages?.[r.id])
export function rates(r: Relay, frames: Frame[]) {
  const [a, b] = frames
  if (!a || !b || b.sequence !== a.sequence + 1 || b.at <= a.at || !r.enabled || r.mode === 'direct') return [0, 0]
  const prev = activity(a, r),
    now = activity(b, r)
  if (!now) return [0, 0]
  return now.map((v, i) => Math.max(0, ((v - (prev?.[i] || 0)) * 1000) / (b.at - a.at)))
}
function useMetrics() {
  const [frames, set] = useState<Frame[]>([])
  useEffect(() => {
    let closed = false,
      timer = 0,
      stale = 0,
      ws: WebSocket
    function open() {
      ws = new WebSocket(
        (location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/api/v1/routes/events',
      )
      ws.onmessage = (e) => {
        const frame: Frame = JSON.parse(e.data)
        set((old) => [...old.slice(-1), frame])
        clearTimeout(stale)
        stale = window.setTimeout(() => {
          set([])
          ws.close()
        }, 3500)
      }
      ws.onclose = () => {
        clearTimeout(stale)
        if (!closed) {
          set([])
          timer = window.setTimeout(open, 3000)
        }
      }
    }
    open()
    return () => {
      closed = true
      clearTimeout(stale)
      clearTimeout(timer)
      ws.close()
    }
  }, [])
  return frames
}
export default function Routes({ servers }: { servers: Servers }) {
  const topology = useData<MapData>('routes/topology'),
    chats = useData<Chat[]>('chats', 15000)
  if (!topology.data) return <p>{topology.error || '加载路由中…'}</p>
  return (
    <Canvas
      initial={topology.data}
      servers={servers}
      chats={(chats.data || []).filter((g) => g.peerType === 'group')}
    />
  )
}
function Canvas({ initial, servers, chats }: { initial: MapData; servers: Servers; chats: Chat[] }) {
  const { message, modal } = App.useApp()
  const params = new URLSearchParams(location.hash.split('?')[1])
  const [view, setView] = useState(params.get('view') === 'messages' ? 'message' : 'player')
  const [base, setBase] = useState(initial),
    [draft, setDraft] = useState(initial),
    [selected, select] = useState(''),
    [focus, highlight] = useState(params.get('chat') || '')
  const [panel, setPanel] = useState('连接列表'),
    [busy, setBusy] = useState(false),
    [search, query] = useState('')
  const [mobile, resize] = useState(() => matchMedia('(max-width: 860px)').matches)
  const frames = useMetrics(),
    live = frames.at(-1),
    gw = live?.gateway
  const captures = useData<{ ID: string; At: string; Bytes: number }[]>('gateway/captures', 15000)
  const history = useData<Session[]>('gateway/history', 15000)
  const flow = useRef<ReactFlowInstance | null>(null)
  const player = view === 'player',
    routes = draft.routes.filter((r) => r.type === view)
  const fleet = servers.data || []
  const names: Record<string, string> = {
    internet: 'Internet',
    gateway: '游戏数据网关',
  }
  const serversList = fleet.map((s) => ({ value: s.id, label: s.name }))
  const groups = chats.map((g) => ({
    value: groupKey(g.adapterId, g.peerId),
    label: g.name + ' · ' + g.account + ' / ' + g.peerId,
  }))
  for (const s of [...serversList, ...groups]) names[s.value] = s.label
  const current = routes.find((r) => r.id === selected)
  const setRoutes = (list: Relay[]) => setDraft({ ...draft, routes: list })
  const patch = (data: Partial<Relay>) =>
    setRoutes(draft.routes.map((r) => (r.id === selected ? { ...r, ...data, state: undefined } : r)))
  const layout = draft.layout || {}
  const vp = layout[view]
  useEffect(() => {
    const q = matchMedia('(max-width: 860px)')
    const change = () => resize(q.matches)
    q.addEventListener('change', change)
    const visibility = () => document.documentElement.classList.toggle('route-hidden', document.hidden)
    document.addEventListener('visibilitychange', visibility)
    return () => {
      q.removeEventListener('change', change)
      document.removeEventListener('visibilitychange', visibility)
    }
  }, [])
  const saveLayout = (key: string, p: Viewport | { x: number; y: number }) =>
    setDraft((d) => ({ ...d, layout: { ...d.layout, [key]: p } }))
  function add(from?: string, to?: string) {
    let r: Relay = {
      id: newRouteId(),
      enabled: true,
      type: player ? 'player' : 'message',
      serverId: '',
    }
    if (from === to && from) return
    if (player) {
      const direct = from === 'internet' && to !== 'gateway'
      r = {
        ...r,
        serverId: to && to !== 'gateway' ? to : fleet[0]?.id || '',
        mode: direct ? 'direct' : 'proxy',
        address: '127.0.0.1:25565',
        ...(direct ? {} : { bind: '127.0.0.1:25566', auth: 'online', forward: 'legacy' }),
      }
    } else {
      const back = from?.startsWith('[')
      const dest = back ? from : to
      r.serverId = (back ? to : from) || fleet[0]?.id || ''
      if (dest?.startsWith('[')) {
        ;[r.adapterId, r.groupId] = JSON.parse(dest)
        r.link = true
      } else r.targetServerId = dest
      r.direction = back ? 'social2mc' : from ? 'mc2social' : 'both'
    }
    setRoutes([...draft.routes, r])
    select(r.id)
    highlight('')
  }
  async function validate(apply: boolean) {
    setBusy(true)
    try {
      const result = await api<{
        connections: number
        links: number
        before: number
      }>('routes/validate', 'POST', draft)
      if (!apply) {
        message.success('校验通过，共 ' + result.connections + ' 条连接')
        return
      }
      modal.confirm({
        title: '应用路由草稿？',
        content: (
          <div>
            <p>
              连接 {result.before} → {result.connections}，新建 {result.links} 个会话关联，默认不授予命令权限。
            </p>
            <p>仅影响后续连接。直连端口和 DNS 需自行管理。</p>
            {draft.routes.some((r) => r.type === 'message' && !r.events) && <b>未筛选的消息连接默认开启全部事件。</b>}
          </div>
        ),
        onOk: async () => {
          try {
            const saved = await api<MapData>('routes/apply', 'POST', draft)
            setDraft(saved)
            setBase(saved)
            message.success('已应用版本 ' + saved.revision)
          } catch (e) {
            message.error(String(e))
            throw e
          }
        },
      })
    } catch (e) {
      message.error(String(e))
    } finally {
      setBusy(false)
    }
  }
  const nodes: Node[] = [],
    edges: Edge[] = []
  function node(id: string, x: number, y: number, sub: string, icon: React.ReactNode, kind: string) {
    const pos = layout[view + '/' + id] || { x, y }
    nodes.push({
      id,
      handles: [
        { type: 'target', position: Position.Left, x: -6, y: 32, width: 12, height: 12 },
        { type: 'source', position: Position.Right, x: 199, y: 32, width: 12, height: 12 },
      ],
      initialWidth: 205,
      initialHeight: 76,
      position: pos,
      sourcePosition: Position.Right,
      targetPosition: Position.Left,
      type: id === 'internet' ? 'input' : player && id !== 'gateway' ? 'output' : 'default',
      className: 'rt-node ' + kind + (focus === id ? ' focused' : ''),
      data: {
        label: (
          <>
            <i>{icon}</i>
            <span>
              <b>{names[id]}</b>
              <small>{sub}</small>
            </span>
          </>
        ),
      },
    })
  }
  if (player) {
    node('internet', 0, 40, '公网接入', <GlobalOutlined />, 'world')
    node('gateway', 300, 170, gw ? (gw.Sessions?.length || 0) + ' 个会话' : '状态未知', <ApartmentOutlined />, 'hub')
  }
  fleet.forEach((s, i) =>
    node(
      s.id,
      player ? 630 : (i % 2) * 315,
      i * (player ? 125 : 114),
      s.enabled ? (s.bridge?.state === 'online' ? 'Bridge 在线' : 'Bridge 离线') : '已禁用',
      <CloudServerOutlined />,
      'server',
    ),
  )
  if (!player)
    chats.forEach((g, i) =>
      node(
        groupKey(g.adapterId, g.peerId),
        660,
        i * 115,
        g.online ? '适配器在线' : '适配器离线',
        <MessageOutlined />,
        'group',
      ),
    )
  const labels: Record<string, string> = {}
  const metrics: Record<string, string> = {}
  for (const r of routes) {
    const direct = r.mode === 'direct',
      src = player ? (direct ? 'internet' : 'gateway') : r.serverId,
      dst = player ? r.serverId : target(r)
    const [up, down] = rates(r, frames)
    const count = gw?.Sessions?.filter((x) => x.Route === r.id).length || 0
    const arrow = r.direction === 'both' ? ' ↔ ' : r.direction === 'social2mc' ? ' ← ' : ' → '
    labels[r.id] = (names[src] || '未选择') + arrow + (names[dst] || '请选择目标')
    const status = !r.enabled
      ? '已暂停'
      : !r.state
        ? '草稿'
        : direct
          ? '绕过网关 · 不可观测'
          : !live
            ? '指标过期'
            : player
              ? (gw?.Listeners[r.bind || ''] || '未监听') +
                ' · ' +
                count +
                ' 会话 · ↑' +
                Math.round(up) +
                ' ↓' +
                Math.round(down) +
                ' B/s'
              : (up + down).toFixed(1) +
                ' 次/s · 成功 ' +
                (live.messages?.[r.id]?.[0] || 0) +
                ' / 失败 ' +
                (live.messages?.[r.id]?.[1] || 0)
    metrics[r.id] = status + (gw?.Components?.[r.id] ? ' · ' + gw.Components[r.id] : '')
    if (!names[dst] || !names[src]) continue
    const color = !r.enabled ? '#8993a5' : direct ? '#d18b26' : player ? '#168f91' : '#6553d2'
    const marker = { type: MarkerType.ArrowClosed, color }
    const edge: Edge = {
      id: r.id,
      source: src,
      target: dst,
      markerStart: r.direction === 'both' || r.direction === 'social2mc' ? marker : undefined,
      markerEnd: r.direction === 'social2mc' ? undefined : marker,
      animated: !!r.state && up + down > 0,
      style: {
        stroke: color,
        strokeWidth: selected === r.id ? 3 : 2,
        opacity: focus && ![src, dst].includes(focus) ? 0.26 : 1,
      },
      label: direct ? '绕过网关' : player ? r.host || '默认目标' : r.enabled ? '消息' : '暂停',
      labelStyle: { fill: 'var(--text)' },
      labelBgStyle: { fill: 'var(--paper)' },
    }
    edges.push(edge)
    if (player && !direct && !edges.some((e) => e.id === 'entry:' + r.bind))
      edges.push({
        ...edge,
        id: 'entry:' + r.bind,
        source: 'internet',
        target: 'gateway',
        label: r.bind,
      })
  }
  const fit = () => flow.current?.fitView({ padding: 0.15 })
  const policy = selected === 'policy'
  const editor = policy ? (
    <PolicyEditor value={draft.policy} change={(p) => setDraft({ ...draft, policy: p })} servers={serversList} />
  ) : current ? (
    <div className="rt-fields">
      <div className="between">
        <b>{player ? '玩家接入' : '消息连接'}</b>
        <Switch
          checked={current.enabled}
          onChange={(enabled) => patch({ enabled })}
          checkedChildren="启用"
          unCheckedChildren="暂停"
        />
      </div>
      <label>
        {player ? '目标服务器' : '来源服务器'}
        <Select
          value={current.serverId || undefined}
          options={serversList}
          onChange={(serverId) => patch({ serverId })}
        />
      </label>
      {player ? (
        <><PlayerEditor r={current} patch={patch} />
 {current.mode==='proxy'&&current.bind&&<label>该入口的默认捕获策略<Select value={draft.policy.entries?.[current.bind]===undefined?'default':draft.policy.entries[current.bind]?'on':'off'} options={opts({default:'继承全局',on:'开启',off:'关闭'})} onChange={v=>{const entries={...draft.policy.entries};if(v==='default')delete entries[current.bind!];else entries[current.bind!]=v==='on';setDraft({...draft,policy:{...draft.policy,entries}})}}/></label>}</>
      ) : (
        <>
          <label>
            连接目标
            <Select
              value={names[target(current)] ? target(current) : undefined}
              options={[...serversList.filter((s) => s.value !== current.serverId), ...groups]}
              onChange={(v) => {
                const [adapterId, groupId] = v.startsWith('[') ? JSON.parse(v) : []
                patch({
                  targetServerId: adapterId ? undefined : v,
                  adapterId,
                  groupId,
                  link: !!adapterId,
                })
              }}
            />
          </label>
          <Select
            value={current.direction}
            options={opts({
              both: '双向',
              mc2social: '来源 → 目标',
              social2mc: '目标 → 来源',
            })}
            onChange={(direction) => patch({ direction })}
          />
          <b>事件类别 · 默认全部开启</b>
          <small>命令、绑定和管理仅投递脱敏通知。群聊只发送聊天内容。</small>
          <Checkbox.Group
            options={opts(events)}
            value={current.events || Object.keys(events)}
            onChange={(v) => patch({ events: v as string[] })}
          />
          <label>
            正向格式
            <Input
              value={current.mcFormat}
              placeholder="[{server}] {player}: {content}"
              onChange={(e) => patch({ mcFormat: e.target.value })}
            />
          </label>
          <label>
            反向格式
            <Input
              value={current.socialFormat}
              placeholder={current.targetServerId ? '[{server}] {player}: {content}' : '[{group}] {sender}: {content}'}
              onChange={(e) => patch({ socialFormat: e.target.value })}
            />
          </label>
          <label>
            忽略前缀
            <Select
              mode="tags"
              value={current.excludePrefixes}
              onChange={(excludePrefixes) => patch({ excludePrefixes })}
            />
          </label>
        </>
      )}
      <Button
        danger
        onClick={() => {
          setRoutes(draft.routes.filter((r) => r !== current))
          select('')
        }}
      >
        从草稿移除
      </Button>
    </div>
  ) : (
    <div className="rt-fields">
      <b>连接配置</b>
      <p>
        {player ? '从 Internet 拖向服务器声明直连，或拖向网关配置代理入口。' : '连接两个服务器，或连接服务器与群聊。'}
      </p>
      <Button onClick={() => add()}>添加连接</Button>
      {player && <Button onClick={() => select('policy')}>网关策略</Button>}
    </div>
  )
  const rows = routes.filter((r) =>
    (labels[r.id] + (r.bind || '') + (r.address || '')).toLowerCase().includes(search.toLowerCase()),
  )
  return (
    <div className="rt-page stack">
      <div className="between">
        <div className="row">
          <h1>路由</h1>
          <Tag color={live ? 'success' : 'default'}>{live ? '● 实时' : '○ 指标过期'}</Tag>
          <small>
            v{base.revision} {draft !== base ? '· 草稿未应用' : ''}
          </small>
        </div>
        <Segmented
          value={view}
          options={opts({ player: '玩家数据连接', message: '消息连接' })}
          onChange={(v) => {
            setView(v)
            select('')
            highlight('')
            setPanel('连接列表')
            query('')
          }}
        />
      </div>
      <div className="panel rt-panel">
        <div className="rt-actions row">
          <Input
            prefix={<SearchOutlined />}
            placeholder="搜索节点或地址"
            value={search}
            allowClear
            onChange={(e) => query(e.target.value)}
            onPressEnter={() => {
              const n = nodes.find((x) => names[x.id]?.toLowerCase().includes(search.toLowerCase()))
              if (n) {
                highlight(n.id)
                flow.current?.setCenter(n.position.x + 100, n.position.y + 36, {
                  zoom: 1.1,
                })
              }
            }}
          />
          <Button icon={<PlusOutlined />} onClick={() => add()}>
            添加连接
          </Button>
          {player && <Button onClick={() => select('policy')}>网关策略</Button>}
          {!mobile && (
            <>
              <Button
                onClick={() => {
                  setDraft({
                    ...draft,
                    layout: Object.fromEntries(Object.entries(layout).filter(([k]) => !k.startsWith(view))),
                  })
                  requestAnimationFrame(() => fit())
                }}
              >
                自动布局
              </Button>
              <Button icon={<ExpandOutlined />} onClick={fit}>
                适应画布
              </Button>
            </>
          )}
          <span style={{ flex: 1 }} />
          <Button
            onClick={() => {
              setDraft(base)
              select('')
            }}
            disabled={draft === base}
          >
            撤销草稿
          </Button>
          <Button loading={busy} onClick={() => validate(false)}>
            校验
          </Button>
          <Button loading={busy} type="primary" onClick={() => validate(true)}>
            应用
          </Button>
        </div>
        {gw?.Warning && <p role="alert">{gw.Warning}</p>}
        {!mobile ? (
          <div className="rt-main">
            <div className="rt-canvas">
              <ReactFlow
                key={view}
                nodes={nodes}
                edges={edges}
                fitView={!vp}
                defaultViewport={vp ? { ...vp, zoom: vp.zoom || 1 } : undefined}
                minZoom={0.22}
                maxZoom={2}
                deleteKeyCode={null}
                onInit={(instance) => {
                  flow.current = instance
                }}
                onMoveEnd={(e, p) => {
                  if (e) saveLayout(view, p)
                }}
                onNodesChange={(changes) => {
                  for (const c of changes)
                    if (c.type === 'position' && c.position) saveLayout(view + '/' + c.id, c.position)
                }}
                onNodeClick={(_, n) => highlight(focus === n.id ? '' : n.id)}
                onPaneClick={() => {
                  highlight('')
                  select('')
                }}
                onEdgeClick={(_, e) =>
                  select(e.id.startsWith('entry:') ? routes.find((r) => r.bind === e.id.slice(6))?.id || '' : e.id)
                }
                isValidConnection={({ source: a, target: b }) =>
                  a !== b &&
                  (player
                    ? a === 'internet' || (a === 'gateway' && b !== 'internet')
                    : !a.startsWith('[') || !b.startsWith('['))
                }
                onConnect={({ source, target }) => add(source, target)}
              >
                <Background gap={22} color="var(--rule)" />
                <Controls showInteractive={false} />
                <MiniMap pannable zoomable nodeColor="#8295ad" maskColor="#77889926" />
              </ReactFlow>
              <div className="rt-key">{player ? '🟢 网关代理 🟠 直连不可观测' : '◆ 消息投递'}· 有流量时动效开启</div>
            </div>
            <aside>{editor}</aside>
          </div>
        ) : (
          <Drawer title="编辑草稿" open={!!selected} onClose={() => select('')}>
            {editor}
          </Drawer>
        )}
      </div>
      <details open className="panel rt-details">
        <summary>运行详情 · {routes.length} 条连接</summary>
        <Segmented
          options={player ? ['连接列表', '会话', '历史', '捕获', '风险', '指标'] : ['连接列表', '投递事件', '指标']}
          value={panel}
          onChange={setPanel}
        />
        {panel === '连接列表' || panel === '指标' ? (
          rows.length ? (
            rows.map((r) => (
              <button key={r.id} className="rt-item" onClick={() => select(r.id)}>
                <b>{labels[r.id]}</b>
                <small>
                  {r.bind} {r.address}
                </small>
                <span>{metrics[r.id]}</span>
              </button>
            ))
          ) : (
            <p>暂无匹配连接</p>
          )
        ) : panel === '捕获' ? (
          <>
            <p>结束会话后可下载诊断记录。认证交换始终排除。</p>
            {captures.data?.map((c) => (
              <a className="rt-item" key={c.ID} href={'/api/v1/gateway/captures/' + c.ID} download>
                {c.At} · {c.ID} · {c.Bytes} B ↓
              </a>
            ))}
          </>
        ) : panel === '风险' ? (
          gw?.Risks?.map((v, i) => (
            <p key={i}>
              {v.At} · {v.IP} · {v.Reason}
            </p>
          ))
        ) : panel === '投递事件' ? (
          routes.map((r) =>
            (live?.deliveries?.[r.id]||r.recent)?.map((d, i) => (
              <p key={i}>
                {labels[r.id]} · {d.at} · {d.category} · {d.error || '已投递'}
              </p>
            )),
          )
        ) : (
          (panel === '会话' ? gw?.Sessions : history.data)?.map((s) => (
            <div key={s.ID} className="rt-item">
              <b>
                {s.Name || '未知'} · {names[s.Server]} · {s.IP}
              </b>
              <small>
                {s.Identity || '身份未确认'} · 协议 {s.Protocol} · {s.PingMS < 0 ? '延迟未知' : s.PingMS + ' ms'} · ↑
                {s.Up} ↓{s.Down} B
              </small>
              {panel === '会话' ? (
                <Button
                  danger
                  onClick={() =>
                    modal.confirm({
                      title: '断开此会话？',
                      onOk: () => api('gateway/sessions/' + s.ID + '?confirm=true', 'DELETE'),
                    })
                  }
                >
                  断开
                </Button>
              ) : (
                s.Reason
              )}
            </div>
          ))
        )}
      </details>
    </div>
  )
}
function PlayerEditor({ r, patch }: { r: Relay; patch: (v: Partial<Relay>) => void }) {
  const versions = useData<Record<string, string>>('gateway/versions')
  return (
    <>
      <Segmented
        value={r.mode}
        options={opts({ proxy: '网关代理', direct: '直连' })}
        onChange={(mode) =>
          patch(
            mode === 'direct'
              ? {
                  mode,
                  bind: undefined,
                  auth: undefined,
                  secret: undefined,
                  forward: undefined,
                  host: undefined,
                  protocol: undefined,
                  capture: undefined,
                  convert: undefined,
                }
              : {
                  mode,
                  bind: '127.0.0.1:25566',
                  auth: 'online',
                  forward: 'legacy',
                },
          )
        }
      />
      <label>
        游戏 TCP 地址
        <Input value={r.address} onChange={(e) => patch({ address: e.target.value })} />
      </label>
      {r.mode === 'direct' ? (
        <p>绕过网关，流量不可观测。请自行配置 DNS 与防火墙。移除声明不会关闭端口。</p>
      ) : (
        <>
          <label>
            入口 IP 和端口
            <Input value={r.bind} onChange={(e) => patch({ bind: e.target.value })} />
          </label>
          <label>
            匹配域名
            <Input placeholder="留空作为默认目标" value={r.host} onChange={(e) => patch({ host: e.target.value })} />
          </label>
          <Select
            options={opts({
              online: '正版认证',
              offline: '离线 · 身份未经验证',
            })}
            value={r.auth}
            onChange={(auth) => patch({ auth })}
          />
          <Select
            options={opts({
              legacy: 'BungeeCord',
              velocity: 'Velocity Modern',
            })}
            value={r.forward}
            onChange={(forward) => patch({ forward })}
          />
          {r.forward === 'velocity' ? (
            <Input.Password
              autoComplete="new-password"
              placeholder="已有密钥留空保留"
              value={r.secret}
              onChange={(e) => patch({ secret: e.target.value })}
            />
          ) : (
            <small>请限制后端仅接受网关连接，避免绕过身份校验。</small>
          )}
          <label>
            后端协议
            <Select
              allowClear
              placeholder="同版本 · 交给后端协商"
              value={r.protocol || undefined}
              options={opts(versions.data || {}).map((v) => ({
                ...v,
                value: Number(v.value),
              }))}
              onChange={(protocol) => patch({ protocol })}
            />
          </label>
          <small>版本来自 Gate 声明。跨版本为实验功能，模组组合未经验证。</small>
          <Checkbox checked={!!r.convert} onChange={(e) => patch({ convert: e.target.checked })}>
            自动下载并运行 vialite v0.3.14 转换
          </Checkbox>
          <label>
            会话捕获
            <Select
              value={r.capture == null ? 'default' : r.capture ? 'on' : 'off'}
              options={opts({ default: '继承全局', on: '开启', off: '关闭' })}
              onChange={(v) => patch({ capture: v === 'default' ? undefined : v === 'on' })}
            />
          </label>
        </>
      )}
    </>
  )
}
function PolicyEditor({
  value: p,
  change,
  servers,
}: {
  value: Policy
  change: (p: Policy) => void
  servers: { value: string; label: string }[]
}) {
  const [ban, set] = useState<Ban>({ value: '' })
  const { modal } = App.useApp()
  return (
    <div className="rt-fields">
      <b>网关策略</b>
      <Checkbox checked={p.capture} onChange={(e) => change({ ...p, capture: e.target.checked })}>
        全局开启脱敏帧捕获
      </Checkbox>
      <Checkbox checked={!!p.bodies} onChange={e=>e.target.checked?modal.confirm({title:"允许保存业务正文？",content:"聊天、命令及所选模组通道可能包含敏感内容，自动过滤无法识别所有秘密。",onOk:()=>change({...p,bodies:true})}):change({...p,bodies:false})}>额外记录聊天与命令正文</Checkbox>
      {p.bodies&&<label>额外保留原始负载的通道<Select mode="tags" value={p.channels||[]} onChange={channels=>change({...p,channels})}/><small>仅填写可信通道，未知格式可能包含秘密。</small></label>}
      {(
        [
          ['invalid','每分钟异常握手上限 / IP'],['rate', '每分钟连接上限 / IP'],
          ['concurrent', '并发上限 / IP'],
          ['banSeconds', '超限封禁秒数'],
          ['historyDays', '历史保留天数'],
          ['hours', '捕获保留小时'],
          ['mib', '总容量 MiB'],
          ['sessionMiB', '单会话 MiB'],
          ['count', '捕获会话上限'],
        ] as const
      ).map(([k, label]) => (
        <label key={k}>
          {label}
          <Input type="number" min={0} value={p[k]} onChange={(e) => change({ ...p, [k]: Number(e.target.value) })} />
        </label>
      ))}
      <small>连接上限填 0 可关闭对应限制。</small>
      <b>封禁规则</b>
      <Input
        value={ban.value}
        placeholder="IP、CIDR 或认证域:UUID"
        onChange={(e) => set({ ...ban, value: e.target.value })}
      />
      <Select
        options={servers}
        allowClear
        placeholder="全部服务器"
        value={ban.server}
        onChange={(server) => set({ ...ban, server })}
      />
      <Button
        danger
        disabled={!ban.value}
        onClick={() =>
          modal.confirm({
            title: '确认加入永久封禁草稿？',
            content: ban.value,
            onOk: () => {
              change({ ...p, bans: [...(p.bans || []), ban] })
              set({ value: '' })
            },
          })
        }
      >
        添加封禁
      </Button>
      {p.bans?.map((b, i) => (
        <div key={i} className="between">
          <small>
            {b.value} · {servers.find((s) => s.value === b.server)?.label || '全局'}
          </small>
          <Button onClick={() => change({ ...p, bans: p.bans?.filter((v) => v !== b) })}>解除</Button>
        </div>
      ))}
    </div>
  )
}
