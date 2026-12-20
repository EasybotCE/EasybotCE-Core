import { useState, useRef, useEffect } from 'react'
import { Alert, Button, Input, Modal, Switch, Tabs } from 'antd'
import { PlusOutlined, SendOutlined, CodeOutlined } from '@ant-design/icons'
import {
  api,
  Blank,
  Confirm,
  date,
  go,
  id,
  Load,
  Panel,
  PagePath,
  Status,
  useAction,
  useData,
  useText,
  type Servers,
  type Server,
} from './common'
import MinecraftText from './MinecraftText'
import Directory from './Directory'
import { Access } from './Policy'
import { Bindings, Commands, Links } from './ServerTools'
import { ScopedAssets } from './Assets'

type Player = string | Record<string, unknown> | null
function PlayerRow({ player }: { player: Player }) {
  const t = useText()
  const field = (...keys: string[]) => {
    if (!player || typeof player === 'string') return
    for (const k of keys) {
      const value = player[k]
      if (typeof value === 'string' && value) return value
    }
  }
  const name =
    typeof player === 'string' ? player : field('player_name', 'playerName', 'PlayerName', 'name', 'Name')
  const uuid = field('player_uuid', 'playerUuid', 'playerUUID', 'uuid', 'UUID')
  return (
    <div className="line">
      <div>
        <b>{name || t('未上报', 'Not reported')}</b>
        {uuid && (
          <>
            <br />
            <small>{uuid}</small>
          </>
        )}
      </div>
    </div>
  )
}
type Snapshot = {
  listener: { publicTemplate: string; listenAddress: string }
  connection: NonNullable<Server['bridge']>
  profile: { data?: { server_version?: string; plugin_version?: string } }
  players: {
    summary: { online?: number; listKnown: boolean }
    items: Player[] | null
    error?: string
  }
}
function config(record?: Server): { address?: string; requireBinding?: boolean; kickMessage?: string } {
  return JSON.parse(record?.detail || '{}') || {}
}
function Settings({ record, reload }: { record?: Server; reload: () => void }) {
  const t = useText(),
    { busy, run } = useAction()
  const [name, rename] = useState(record?.name || ''),
    [enabled, enable] = useState(record?.enabled ?? true)
  const [values, set] = useState(() => config(record))
  return (
    <div className="stack">
      <label>
        {t('服务器名称', 'Server name')}
        <Input value={name} onChange={(e) => rename(e.target.value)} />
      </label>
      <label>
        {t('地址备注', 'Address label')}
        <Input value={values.address} onChange={(e) => set({ ...values, address: e.target.value })} />
      </label>
      <label>
        <Switch checked={enabled} onChange={enable} /> {t('启用服务器', 'Enable server')}
      </label>
      <div className="row">
        <Button
          type="primary"
          loading={busy}
          disabled={!name.trim()}
          onClick={() =>
            run(async () => {
              const result = await api<Server>(
                record ? 'servers/' + id(record.id) : 'records',
                record ? 'PUT' : 'POST',
                {
                  kind: 'servers',
                  name: name.trim(),
                  enabled,
                  detail: JSON.stringify(
                    record
                      ? { ...config(await api<Server>('servers/' + id(record.id))), address: values.address }
                      : values,
                  ),
                },
              )
              reload()
              if (!record) go('servers/' + id(result.id))
            })
          }
        >
          {t('保存', 'Save')}
        </Button>
        {record && (
          <Confirm
            label={t('删除服务器', 'Delete server')}
            question={t(
              '将清除这台服务器的关联、绑定和命令，无法撤销。',
              'Delete this server, its links, bindings and commands permanently?',
            )}
            action={async () => {
              await api('records/servers/' + id(record.id), 'DELETE')
              reload()
              go('servers')
            }}
          />
        )}
      </div>
    </div>
  )
}
export function Console({ base, online }: { base: string; online: boolean }) {
  const t = useText(),
    [value, set] = useState(''),
    [busy, pending] = useState(false)
  const [entries, update] = useState<{ command: string; output?: string; error?: string }[]>([])
  const [pos, seek] = useState(0)
  const draft = useRef('')
  const history = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const el = history.current
    if (el) el.scrollTop = el.scrollHeight
  }, [entries])
  async function send() {
    const command = value.trim()
    if (!command || busy || !online) return
    const lines = [...entries.slice(-99), { command }]
    draft.current = ''
    set('')
    pending(true)
    seek(0)
    update(lines)
    try {
      const v = await api<{ output: string }>(base + 'console', 'POST', { command })
      update([...lines.slice(0, -1), { command, output: v.output || t('已收到空回执', 'Empty response') }])
    } catch (e) {
      update([...lines.slice(0, -1), { command, error: e instanceof Error ? e.message : String(e) }])
    } finally {
      pending(false)
    }
  }
  return (
    <section className="console">
      <div className="between">
        <h2>
          <CodeOutlined /> {t('控制台', 'Console')}
        </h2>
        <button
          disabled={busy}
          onClick={() => {
            update([])
            seek(0)
          }}
        >
          {t('清屏', 'Clear')}
        </button>
      </div>
      <div ref={history} className="terminal" role="log" aria-live="polite">
        {!entries.length && (
          <p>
            {online
              ? t('输入指令并按回车执行，使用 ↑ ↓ 浏览历史。', 'Press Enter to execute. Use ↑ ↓ for history.')
              : t('Bridge 未连接，暂时无法执行指令。', 'Bridge offline. Commands unavailable.')}
          </p>
        )}
        {entries.map((e, i) => (
          <div key={i}>
            <b>› {e.command}</b>
            <pre className={e.error ? 'failure' : ''}>
              {e.error || <MinecraftText text={e.output || '…'} />}
            </pre>
          </div>
        ))}
      </div>
      <form
        className="prompt"
        onSubmit={(e) => {
          e.preventDefault()
          void send()
        }}
      >
        <span>›</span>
        <input
          aria-label={t('控制台指令', 'Console command')}
          autoComplete="off"
          disabled={!online}
          readOnly={busy}
          value={value}
          placeholder={t('输入服务器指令', 'Enter a server command')}
          onChange={(e) => {
            draft.current = e.target.value
            set(e.target.value)
            seek(0)
          }}
          onKeyDown={(e) => {
            if (!['ArrowUp', 'ArrowDown'].includes(e.key) || e.nativeEvent.isComposing) return
            if (entries.length === 0) return
            e.preventDefault()
            const next = Math.max(0, Math.min(entries.length, pos + (e.key === 'ArrowUp' ? 1 : -1)))
            if (pos === 0 && next > 0) draft.current = value
            seek(next)
            const nextValue = next === 0 ? draft.current : entries[entries.length - next]?.command || ''
            set(nextValue)
          }}
        />
        <Button
          type="primary"
          aria-label={t('执行', 'Execute')}
          icon={<SendOutlined />}
          htmlType="submit"
          loading={busy}
          disabled={!online || !value.trim()}
        />
      </form>
    </section>
  )
}
function Token({ base, snapshot }: { base: string; snapshot: Snapshot }) {
  const t = useText(),
    [token, set] = useState(''),
    { run, busy } = useAction()
  async function read(method: string) {
    set((await api<{ token: string }>(base + 'token', method)).token)
  }
  return (
    <Panel title={t('接入凭据', 'Bridge credentials')}>
      <code>{snapshot.listener.publicTemplate}</code>
      <p>
        {t(
          '将主机占位符替换为插件可访问的 Core 地址。',
          'Replace the host placeholder with the Core address reachable by the plugin.',
        )}
      </p>
      <div className="row">
        <Button loading={busy} onClick={() => (token ? set('') : run(() => read('GET')))}>
          {token ? t('隐藏', 'Hide') : t('查看令牌', 'Reveal token')}
        </Button>
        <Confirm
          label={t('轮换令牌', 'Rotate token')}
          question={t(
            '旧令牌将立即失效，当前连接将断开。',
            'Invalidate the old token and disconnect the current session?',
          )}
          action={() => read('POST')}
        />
      </div>
      {token && <Input readOnly value={token} onFocus={(e) => e.target.select()} />}
    </Panel>
  )
}
function Workspace({ record, servers }: { record: Server; servers: Servers }) {
  const t = useText(),
    section = location.hash.split('?')[0].split('/')[3] || 'overview',
    select = (v: string) => go('servers/' + id(record.id) + '/' + v)
  const base = 'servers/' + id(record.id) + '/',
    snapshot = useData<Snapshot>(base + 'bridge', 12000)
  const names = [
    ['overview', t('概览', 'Overview')],
    ['players', t('玩家', 'Players')],
    ['bindings', t('绑定', 'Bindings')],
    ['lists', t('黑白名单', 'Access lists')],
    ['plugins', t('插件', 'Plugins')],
    ['templates', t('图片模板', 'Templates')],
    ['commands', t('命令', 'Commands')],
    ['links', t('会话关联', 'Conversations')],
    ['token', t('接入凭据', 'Credentials')],
    ['settings', t('设置', 'Settings')],
  ]
  const missing = t('未上报', 'Not reported')
  const s = snapshot.data,
    b = record.bridge || s?.connection
  const online = b?.state === 'online' && record.enabled
  const current = online && s?.connection.state === 'online' && s.connection.connectionId === b?.connectionId
  const players = (
    <Panel title={t('在线玩家', 'Online players')}>
      <Load query={snapshot}>
        {({ players: p }) =>
          current && p.items?.length ? (
            p.items.map((v, i) => <PlayerRow player={v} key={i} />)
          ) : (
            <Blank
              text={
                p.error ||
                (!current || !p.summary.listKnown ? missing : t('暂无在线玩家', 'No players online'))
              }
            />
          )
        }
      </Load>
    </Panel>
  )
  return (
    <>
      <PagePath
        items={[
          { title: t('服务器管理', 'Manage servers'), href: '#/servers' },
          { title: record.name, href: section === 'overview' ? undefined : '#/servers/' + id(record.id) },
          { title: names.find(([key]) => key === section)?.[1] || section },
        ]}
      />
      <Panel
        className="detail-heading"
        title={record.name}
        extra={
          <div className="row">
            <Status online={online} />
            <Button
              onClick={() => {
                snapshot.reload()
                servers.reload()
              }}
            >
              {t('刷新', 'Refresh')}
            </Button>
          </div>
        }
      >
        <div className="facts">
          {[
            [t('地址', 'Address'), config(record).address],
            ['Bridge', b?.state],
            [t('游戏版本', 'Game version'), current ? s?.profile.data?.server_version : null],
            [
              t('插件版本', 'Plugin version'),
              b?.pluginVersion || (current ? s?.profile.data?.plugin_version : null),
            ],
            [
              t('在线人数', 'Online'),
              current ? (s?.players.summary.online ?? (b?.playersKnown ? b.onlinePlayers : null)) : null,
            ],
            [t('最后心跳', 'Last seen'), date(b?.lastSeenAt)],
          ].map(([k, v]) => (
            <div key={k}>
              <small>{k}</small>
              <b>{v ?? missing}</b>
            </div>
          ))}
        </div>
        <Tabs activeKey={section} onChange={select} items={names.map(([key, label]) => ({ key, label }))} />
      </Panel>
      <div hidden={section !== 'overview'}>
        <div className="workspace-grid">
          <Console base={base} online={online} />
          {players}
        </div>
      </div>
      {section === 'players' && (
        <>
          {players}
          <Directory kind="players" servers={servers} server={record} />
        </>
      )}
      {section === 'lists' && <Access base={base} />}
      {section === 'token' && <Load query={snapshot}>{(snap) => <Token base={base} snapshot={snap} />}</Load>}
      {section === 'settings' && (
        <Panel title={t('服务器设置', 'Server settings')}>
          <Settings record={record} reload={servers.reload} />
        </Panel>
      )}
      {section === 'bindings' && <Bindings base={base} />}
      {section === 'links' && <Links base={base} />}
      {section === 'commands' && <Commands base={base} serverName={record.name} />}
      {(section === 'plugins' || section === 'templates') && (
        <ScopedAssets key={section} server={record} plugins={section === 'plugins'} />
      )}
    </>
  )
}
export default function ServersPage({ sid, servers }: { sid?: string; servers: Servers }) {
  const t = useText(),
    [open, show] = useState(false)
  return (
    <Load query={servers}>
      {(list) => {
        const server = list.find((v) => id(v.id) === sid)
        if (server) return <Workspace key={server.id} record={server} servers={servers} />
        return (
          <Panel
            title={t('服务器管理', 'Manage servers')}
            extra={
              <Button icon={<PlusOutlined />} type="primary" onClick={() => show(true)}>
                {t('添加服务器', 'Add server')}
              </Button>
            }
          >
            {sid && (
              <Alert
                type="warning"
                title={t('未找到服务器', 'Server not found')}
                action={<Button onClick={servers.reload}>{t('重试', 'Retry')}</Button>}
              />
            )}
            {list.length ? (
              list.map((v) => (
                <div className="line" key={v.id}>
                  <a href={'#/servers/' + id(v.id)}>{v.name}</a>
                  <Status online={v.bridge?.state === 'online'} />
                </div>
              ))
            ) : (
              <Blank
                text={t(
                  '添加服务器后，可在接入凭据中查看 Bridge 令牌。',
                  'Add a server to obtain its Bridge token under Credentials.',
                )}
              />
            )}
            <Modal
              open={open}
              destroyOnHidden
              title={t('添加服务器', 'Add server')}
              footer={null}
              onCancel={() => show(false)}
            >
              <Settings
                reload={() => {
                  show(false)
                  servers.reload()
                }}
              />
            </Modal>
          </Panel>
        )
      }}
    </Load>
  )
}
