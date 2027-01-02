import { useEffect, useRef, useState } from 'react'
import { Alert, Button, Checkbox, Input, InputNumber, Modal, Progress, Select, Switch, Tag } from 'antd'
import { DownloadOutlined, ImportOutlined } from '@ant-design/icons'
import {
  api,
  Blank,
  bytes,
  Confirm,
  date,
  id,
  Load,
  Panel,
  pretty,
  useAction,
  useData,
  useText,
  type Server,
  type Servers,
} from './common'

type Resource = {
  id: string
  name: string
  version: string
  description?: string
  author?: string
  status: string
  enabled?: boolean
  permissions?: string[]
  configSchema?: {
    properties?: Record<string, { type?: string; title?: string; enum?: string[]; default?: unknown }>
  }
  error?: string
  items?: { key: string; name: string; no_server?: boolean }[]
}
type Job = { state: string; total: number; bytes: number; speed: number; error?: string }
type Binding = {
  pluginId?: string
  templateId?: string
  grantedPermissions?: string[]
  allowedHosts?: string[]
  settings?: unknown
  config?: unknown
  enabled: boolean
  status?: string
  error?: string
}
type Field = {
  name: string
  type: string
  title?: string
  label?: string
  default?: string | number | boolean
  options?: string[]
  enum?: string[]
}
type Page = {
  id: string
  title: string
  pluginId: string
  schema: { fields?: Field[]; properties?: Record<string, Field> }
}
export function Renderer() {
  const t = useText(),
    base = 'templates/runtime',
    path = base + '/download'
  const runtime = useData<{
    available: boolean
    executable?: string
    source?: 'configured' | 'system' | 'managed'
    error?: string
    version?: string
  }>(base)
  const [poll, set] = useState(0),
    download = useData<Job>(path, poll),
    { run, busy } = useAction()
  const state = download.data?.state,
    active = state === 'downloading' || state === 'verifying'
  const canRepair = runtime.data?.source === 'managed' && !!runtime.data.executable && !runtime.data.available
  const { reload } = runtime
  const pendingInstall = useRef(false)
  useEffect(() => {
    if (active) {
      pendingInstall.current = true
      set(650)
    } else if (state) {
      set(0)
      if (state === 'ready' && pendingInstall.current) reload()
      pendingInstall.current = false
    }
  }, [active, state, reload, download.data])
  const change = (method: string, repair = false) =>
    run(
      () => api(path, method, repair ? { repair: true } : undefined),
      () => {
        if (method === 'POST') pendingInstall.current = true
        download.reload()
      },
    )
  return (
    <Panel
      title="Chromium"
      extra={
        <Button
          onClick={() => {
            reload()
            download.reload()
          }}
        >
          {t('重新检测', 'Check again')}
        </Button>
      }
    >
      <Load query={runtime}>
        {(r) => (
          <>
            <div className="row">
              <Tag color={r.available ? 'green' : 'orange'}>
                {r.available ? t('可用', 'Ready') : t('不可用', 'Unavailable')}
              </Tag>
              <span>{r.version}</span>
              <small>{r.executable}</small>
            </div>
            {r.error && <Alert type="warning" title={r.error} />}
            <Load query={download}>
              {(j) => (
                <>
                  {(!r.available || active) && (
                    <>
                      <div className="row">
                        {active ? (
                          <Button disabled={busy} onClick={() => change('DELETE')}>
                            {t('取消', 'Cancel')}
                          </Button>
                        ) : !r.executable || canRepair ? (
                          <Button
                            type="primary"
                            icon={<DownloadOutlined />}
                            loading={busy}
                            onClick={() => change('POST', canRepair)}
                          >
                            {canRepair
                              ? t('修复托管 Chromium', 'Repair managed Chromium')
                              : j.state === 'ready'
                              ? t('重新安装 Chromium', 'Reinstall Chromium')
                              : j.state === 'failed'
                                ? t('重试', 'Retry')
                                : j.bytes
                                  ? t('继续下载', 'Resume')
                                  : t('下载 Chromium', 'Download Chromium')}
                          </Button>
                        ) : (
                          <span>
                            {t(
                              '请检查已配置的浏览器路径与运行权限。',
                              'Check the browser path and execution permissions.',
                            )}
                          </span>
                        )}
                        <small>npmmirror</small>
                      </div>
                      {(active || j.bytes > 0) && (
                        <div>
                          <Progress
                            percent={j.total ? Math.floor((j.bytes / j.total) * 100) : 0}
                            status={j.error ? 'exception' : active ? 'active' : 'normal'}
                          />
                          {bytes(j.bytes)} / {bytes(j.total)} · {bytes(j.speed)}/s{' '}
                          {state === 'verifying'
                            ? t('正在校验并试运行', 'Verifying and probing')
                            : state === 'paused'
                              ? t('已暂停', 'Paused')
                              : ''}
                        </div>
                      )}
                      {j.error && <Alert type="error" title={j.error} />}
                    </>
                  )}
                </>
              )}
            </Load>
          </>
        )}
      </Load>
    </Panel>
  )
}
function Preview({
  resource,
  servers,
  fixed,
}: {
  resource: Resource
  servers: Pick<Servers, 'data'>
  fixed?: string
}) {
  const t = useText(),
    [sid, choose] = useState<string | undefined>(fixed),
    [src, set] = useState(''),
    { run, busy } = useAction()
  useEffect(
    () => () => {
      if (src) URL.revokeObjectURL(src)
    },
    [src],
  )
  const selected = servers.data?.find((a) => a.id === sid)
  return (
    <>
      <label>
        {t('预览服务器（需已启用该模板）', 'Preview server (template must be enabled)')}
        <Select
          disabled={busy || !!fixed}
          allowClear
          value={sid}
          onChange={(v) => {
            choose(v)
            set('')
          }}
          options={servers.data?.map((s) => ({ label: s.name, value: s.id }))}
        />
      </label>
      {resource.items?.map((v) => (
        <div className="line" key={v.key}>
          {v.name || v.key}
          <Button
            disabled={busy || (!selected && !v.no_server)}
            onClick={() =>
              run(async () => {
                const blob = await api<Blob>(
                  'templates/' + id(resource.id) + '/items/' + id(v.key) + '/preview',
                  'POST',
                  { context: { serverId: sid, serverName: selected?.name, now: new Date().toISOString() } },
                )
                set(URL.createObjectURL(blob))
              })
            }
          >
            {t('预览', 'Preview')}
          </Button>
        </div>
      ))}
      {src && <img style={{ maxWidth: '100%' }} src={src} alt={resource.name} />}
    </>
  )
}
function PageForm({
  page,
  base,
  query,
  data,
  actions = [],
}: {
  actions?: string[]
  page: Page
  base: string
  query: string
  data: Record<string, unknown>
}) {
  const t = useText()
  const fields = (
    Array.isArray(page.schema?.fields)
      ? page.schema.fields
      : Object.entries(page.schema?.properties || {}).map(([name, v]) => ({ ...v, name }))
  ).filter((f) => f && typeof f.name === 'string')
  const [values, set] = useState<Record<string, unknown>>(() =>
    Object.fromEntries(fields.map((f) => [f.name, data?.[f.name] ?? f.default])),
  )
  const [action, edit] = useState(actions[0] || ''),
    [result, show] = useState('')
  return (
    <div className="stack">
      {fields.map((f) => {
        const update = (v: unknown) => set({ ...values, [f.name]: v }),
          v = values[f.name],
          options = f.options || f.enum
        return (
          <label key={f.name}>
            {String(f.label || f.title || f.name)}{' '}
            {f.type === 'boolean' ? (
              <Switch checked={!!v} onChange={update} />
            ) : Array.isArray(options) ? (
              <Select
                options={options.map((x) =>
                  typeof x === 'object' && x ? x : { label: String(x), value: x },
                )}
                value={v}
                onChange={update}
              />
            ) : ['integer', 'number'].includes(f.type) ? (
              <InputNumber
                precision={f.type === 'integer' ? 0 : undefined}
                value={Number(v ?? 0)}
                onChange={update}
              />
            ) : (
              <Input value={String(v ?? '')} onChange={(e) => update(e.target.value)} />
            )}
          </label>
        )
      })}
      <details>
        <summary>{t('页面数据', 'Page data')}</summary>
        <pre>{pretty(data)}</pre>
      </details>
      {actions.length > 0 && (
        <label>
          {t('动作名', 'Action name')}
          <Select value={action} options={actions.map((value) => ({ value }))} onChange={edit} />
        </label>
      )}
      {action && (
        <Confirm
          disabled={!action.trim()}
          danger={false}
          label={t('执行动作', 'Run action')}
          question={page.title + ' / ' + action + '?'}
          action={async () =>
            show(pretty(await api(base + '/actions/' + id(action) + query, 'POST', values)))
          }
        />
      )}
      {result && <pre>{result}</pre>}
    </div>
  )
}
function PluginPages({ server }: { server: Server }) {
  const t = useText(),
    query = '?serverId=' + id(server.id),
    pages = useData<Page[]>('plugin-pages' + query)
  const [selected, select] = useState<Page>(),
    base = selected ? 'plugins/' + id(selected.pluginId) + '/pages/' + id(selected.id) : ''
  const detail = useData<{ page: Page; actions?: string[]; data: Record<string, unknown> }>(
    base ? base + query : '',
  )
  return (
    <Panel
      title={t('插件页面', 'Plugin pages')}
      extra={<Button onClick={pages.reload}>{t('刷新', 'Refresh')}</Button>}
    >
      <Load query={pages}>
        {(items) =>
          items?.length ? (
            items.map((p) => (
              <div className="line" key={p.pluginId + '/' + p.id}>
                <b>{p.title}</b>
                <Button onClick={() => select(p)}>{t('打开', 'Open')}</Button>
              </div>
            ))
          ) : (
            <Blank text={t('暂无已授权的插件页面', 'No authorized plugin pages')} />
          )
        }
      </Load>
      {selected && (
        <Modal open title={selected.title} footer={null} onCancel={() => select(undefined)}>
          <Load query={detail}>
            {(d) => <PageForm actions={d.actions} page={d.page} base={base} query={query} data={d.data} />}
          </Load>
        </Modal>
      )}
    </Panel>
  )
}
function PluginLogs({
  path,
  servers,
  serverId,
}: {
  path: string
  servers?: Server[]
  serverId?: string
}) {
  const t = useText()
  const [query, setQuery] = useState(serverId ? '?serverId=' + id(serverId) : '')
  const installation = t('安装日志', 'Installation logs')
  const unknown = t('未知服务器', 'Unknown server')
  const logs = useData<{ time: string; scope: 'install' | 'server'; serverId?: string; message: string }[]>(
    path + '/logs' + query,
  )
  return (
    <>
      <div className="row">
        <h3>{t('插件日志', 'Plugin logs')}</h3>
        {servers && (
          <Select
            aria-label={t('日志范围', 'Log scope')}
            style={{ minWidth: 180 }}
            value={query}
            onChange={setQuery}
            options={[
              { value: '', label: t('全部日志', 'All logs') },
              { value: '?scope=install', label: installation },
              { value: '?scope=server', label: t('全部服务器实例', 'All server instances') },
              ...servers.map((s) => ({ value: '?serverId=' + id(s.id), label: s.name })),
            ]}
          />
        )}
        <Button onClick={logs.reload}>{t('刷新', 'Refresh')}</Button>
      </div>
      {servers && (
        <p>
          <small>
            {t(
              '「安装日志」与「单服务器」筛选互斥；每 5 秒复核，仅显示最近 500 条。',
              'Installation and single-server scopes are mutually exclusive; the latest 500 entries are shown.',
            )}
          </small>
        </p>
      )}
      <Load query={logs}>
        {(rows) =>
          rows.length ? (
            rows.map((v, i) => (
              <div key={i}>
                <small>{date(v.time)}</small>{' '}
                {(!query || query === '?scope=server') && (
                  <Tag>
                    {v.scope === 'install'
                      ? installation
                      : servers?.find((s) => s.id === v.serverId)?.name ||
                        (v.serverId ? unknown + ' (' + v.serverId + ')' : '—')}
                  </Tag>
                )}
                {v.message}
              </div>
            ))
          ) : (
            <Blank />
          )
        }
      </Load>
    </>
  )
}

function Details({
  path,
  plugins,
  servers,
  serverId,
}: {
  path: string
  plugins: boolean
  servers: Servers
  serverId?: string
}) {
  const t = useText(),
    detail = useData<Resource>(path)
  return (
    <Load query={detail}>
      {(r) => (
        <div className="stack">
          <strong>
            {r.name} · {r.version}
          </strong>
          {r.author} {r.description}
          {r.error && <Alert type="error" title={r.error} />}
          {plugins ? (
            <>
              <h3>{t('声明的权限', 'Declared permissions')}</h3>
              <div className="row">
                {r.permissions?.length ? r.permissions.map((p) => <Tag key={p}>{p}</Tag>) : '—'}
              </div>
              <PluginLogs path={path} servers={servers.data ?? []} serverId={serverId} />
            </>
          ) : (
            <Preview resource={r} servers={servers} />
          )}
        </div>
      )}
    </Load>
  )
}
function ConfigFields({
  raw,
  change,
  resource,
}: {
  raw: string
  change: (v: string) => void
  resource?: Resource
}) {
  const t = useText(),
    [key, set] = useState('')
  let data: Record<string, unknown>
  try {
    data = JSON.parse(raw)
  } catch {
    return <Alert type="warning" title={t('请检查 JSON', 'Check the JSON')} />
  }
  if (!data || typeof data !== 'object' || Array.isArray(data))
    return <Alert type="warning" title={t('配置需要 JSON 对象', 'Expected a JSON object')} />
  const specs = resource?.configSchema?.properties || {}
  const keys = [...new Set([...Object.keys(specs), ...Object.keys(data)])]
  const write = (k: string, v: unknown) => change(pretty({ ...data, [k]: v }))
  return (
    <>
      {keys.map((k) => {
        const field = specs[k],
          v = data[k] ?? field?.default,
          kind = field?.type || typeof v
        if (kind === 'object' || kind === 'array')
          return (
            <small key={k}>
              {k} · {t('在高级配置中编辑', 'Edit in advanced settings')}
            </small>
          )
        return (
          <div key={k} className="line">
            <label>
              {field?.title || k}
              {kind === 'boolean' ? (
                <Switch checked={!!v} onChange={(value) => write(k, value)} />
              ) : kind === 'integer' || kind === 'number' ? (
                <InputNumber
                  precision={kind === 'integer' ? 0 : undefined}
                  value={Number(v ?? 0)}
                  onChange={(value) => write(k, value)}
                />
              ) : Array.isArray(field?.enum) ? (
                <Select
                  value={v}
                  options={field.enum.map((value) => ({ label: value, value }))}
                  onChange={(value) => write(k, value)}
                />
              ) : (
                <Input value={String(v ?? '')} onChange={(e) => write(k, e.target.value)} />
              )}
            </label>
            <Button type="link" disabled={!Object.hasOwn(data, k)} onClick={() => write(k, undefined)}>
              {t('重置', 'Reset')}
            </Button>
          </div>
        )
      })}
      <div className="row">
        <Input
          style={{ maxWidth: 215 }}
          placeholder={t('配置键', 'Setting key')}
          value={key}
          onChange={(e) => set(e.target.value)}
        />
        <Button
          disabled={!key.trim() || keys.includes(key.trim())}
          onClick={() => {
            write(key.trim(), '')
            set('')
          }}
        >
          {t('新增配置', 'Add setting')}
        </Button>
      </div>
    </>
  )
}
function Authorization({
  serverId,
  binding,
  resource,
  plugins,
  save,
  close,
}: {
  serverId: string
  binding?: Binding
  resource: Resource
  plugins: boolean
  save: (v: Binding) => Promise<void>
  close: () => void
}) {
  const t = useText(),
    { busy, run } = useAction(),
    [enabled, toggle] = useState(binding?.enabled || false)
  const [config, set] = useState(pretty((plugins ? binding?.config : binding?.settings) ?? {})),
    [permissions, grant] = useState(binding?.grantedPermissions || []),
    [hosts, allow] = useState(binding?.allowedHosts || [])
  const detail = useData<Resource>((plugins ? 'plugins/' : 'templates/') + id(resource.id))
  const events = useData<{ id: number; serverId: string; event: string; priority: number }[]>(
    plugins && binding?.enabled ? 'plugins/' + id(resource.id) + '/events' : '',
  )
  return (
    <Modal
      open
      title={resource.name}
      confirmLoading={busy}
      onCancel={close}
      onOk={() =>
        run(() =>
          save(
            plugins
              ? {
                  enabled,
                  config: JSON.parse(config),
                  grantedPermissions: permissions,
                  allowedHosts: hosts,
                }
              : { enabled, settings: JSON.parse(config) },
          ),
        )
      }
    >
      <div className="stack">
        <label>
          <Switch checked={enabled} onChange={toggle} /> {t('在本服启用', 'Enable on this server')}
        </label>
        {plugins && (
          <Load query={detail}>
            {(r) => (
              <>
                <h3>{t('仅勾选允许授予的权限', 'Grant only the permissions you trust')}</h3>
                <Checkbox.Group options={r.permissions || []} value={permissions} onChange={grant} />
                <label>
                  {t('允许的主机', 'Allowed hosts')}
                  <Select mode="tags" value={hosts} onChange={allow} />
                </label>
              </>
            )}
          </Load>
        )}
        {plugins && binding?.enabled && (
          <details>
            <summary>{t('本服事件订阅', 'Server subscriptions')}</summary>
            <Load query={events}>
              {(rows) =>
                rows.some((e) => e.serverId === serverId) ? (
                  rows
                    .filter((e) => e.serverId === serverId)
                    .map((e) => (
                      <p key={e.id}>
                        {e.event} · {e.priority}
                      </p>
                    ))
                ) : (
                  <Blank />
                )
              }
            </Load>
          </details>
        )}
        <ConfigFields raw={config} change={set} resource={detail.data} />
        <details>
          <summary>{t('高级配置', 'Advanced settings')} JSON</summary>
          <Input.TextArea rows={6} value={config} onChange={(e) => set(e.target.value)} />
        </details>
      </div>
    </Modal>
  )
}
function ServerPreview({ server, resource }: { server: Server; resource: Resource }) {
  const t = useText(),
    [open, show] = useState(false),
    query = useData<Resource>(open ? 'templates/' + id(resource.id) : '')
  return (
    <>
      <Button onClick={() => show(true)}>{t('预览', 'Preview')}</Button>
      {open && (
        <Modal open footer={null} title={resource.name} onCancel={() => show(false)}>
          <Load query={query}>
            {(r) => <Preview resource={r} servers={{ data: [server] }} fixed={server.id} />}
          </Load>
        </Modal>
      )}
    </>
  )
}
export function ScopedAssets({ server, plugins }: { server: Server; plugins: boolean }) {
  const t = useText(),
    kind = plugins ? 'plugins' : 'templates',
    base = 'servers/' + id(server.id) + '/' + kind
  const resources = useData<Resource[]>(kind),
    bindings = useData<Binding[]>(base),
    [edit, select] = useState<Resource>(),
    [logResource, showLogs] = useState<Resource>()
  return (
    <>
      <Panel
        title={plugins ? t('本服插件', 'Server plugins') : t('本服图片模板', 'Server templates')}
        extra={<a href={plugins ? '/#/plugins' : '/#/renderer'}>{t('管理本地资源', 'Manage local files')}</a>}
      >
        <Load query={resources}>
          {(list) => (
            <Load query={bindings}>
              {(values) => {
                const get = (r: Resource) =>
                  values?.find((b) => (plugins ? b.pluginId : b.templateId) === r.id)
                return (
                  <>
                    {list?.length ? (
                      list.map((r) => {
                        const v = get(r),
                          path = base + '/' + id(r.id)
                        return (
                          <div className="line" key={r.id}>
                            <div>
                              {r.name}{' '}
                              <Tag>
                                {v
                                  ? v.enabled
                                    ? t('启用', 'Enabled')
                                    : t('停用', 'Disabled')
                                  : t('未关联', 'Unlinked')}
                              </Tag>{' '}
                              {v?.status} {v?.error}
                            </div>
                            <div className="row">
                              {plugins && (
                                <Button onClick={() => showLogs(r)}>{t('日志', 'Logs')}</Button>
                              )}
                              {!plugins && v?.enabled && <ServerPreview server={server} resource={r} />}
                              <Button onClick={() => select(r)}>{t('配置', 'Configure')}</Button>
                              {v && plugins && (
                                <Confirm
                                  danger={false}
                                  label={t('重载', 'Reload')}
                                  question={r.name + '?'}
                                  action={async () => {
                                    await api(path + '/reload', 'POST')
                                    bindings.reload()
                                  }}
                                />
                              )}
                              {v && (
                                <Confirm
                                  label={t('解除关联', 'Unlink')}
                                  question={t('解除本服关联？', 'Remove this server link?')}
                                  action={async () => {
                                    await api(path, 'DELETE')
                                    bindings.reload()
                                  }}
                                />
                              )}
                            </div>
                          </div>
                        )
                      })
                    ) : (
                      <Blank />
                    )}
                    {edit && (
                      <Authorization
                        serverId={server.id}
                        resource={edit}
                        plugins={plugins}
                        binding={get(edit)}
                        close={() => select(undefined)}
                        save={async (v) => {
                          try {
                            await api(base + '/' + id(edit.id), 'PUT', v)
                            select(undefined)
                          } finally {
                            bindings.reload()
                          }
                        }}
                      />
                    )}
                  </>
                )
              }}
            </Load>
          )}
        </Load>
      </Panel>
      {plugins && logResource && (
        <Modal open footer={null} title={server.name + ' · ' + logResource.name} onCancel={() => showLogs(undefined)}>
          <PluginLogs key={server.id} path={'plugins/' + id(logResource.id)} serverId={server.id} />
        </Modal>
      )}
      {plugins && <PluginPages server={server} />}
    </>
  )
}
export default function Assets({ plugins, servers }: { plugins: boolean; servers: Servers }) {
  const t = useText(),
    kind = plugins ? 'plugins' : 'templates',
    list = useData<Resource[]>(kind)
  const [selected, select] = useState<Resource>(),
    [file, set] = useState<File>(),
    [upgrade, setUpgrade] = useState(false),
    { busy, run } = useAction()
  const [sid, pick] = useState<string>(),
    server = servers.data?.find((v) => v.id === sid)
  return (
    <>
      {!plugins && <Renderer />}
      <Panel
        title={plugins ? t('本地插件', 'Local plugins') : t('图片模板管理', 'Local templates')}
        extra={
          <label className="upload">
            <ImportOutlined /> {t('导入', 'Import')} {plugins ? 'JS / ZIP' : 'ZIP'}
            <input
              type="file"
              accept={plugins ? '.js,.zip' : '.zip'}
              onChange={(e) => {
                set(e.target.files?.[0])
                setUpgrade(false)
                e.target.value = ''
              }}
            />
          </label>
        }
      >
        <Load query={list}>
          {(rows) =>
            rows?.length ? (
              rows.map((r) => {
                const path = kind + '/' + id(r.id)
                const act = async (action: string) => {
                  await api(path + (action ? '/' + action : ''), action ? 'POST' : 'DELETE')
                  list.reload()
                }
                return (
                  <div className="line" key={r.id}>
                    <div>
                      <b>{r.name}</b> <small>{r.version}</small> <Tag>{r.status}</Tag>
                      <p>{r.description}</p>
                    </div>
                    <div className="row">
                      <Button onClick={() => select(r)}>
                        {plugins ? t('详情', 'Details') : t('详情与预览', 'Details & preview')}
                      </Button>
                      {plugins && (
                        <Confirm
                          danger={false}
                          label={r.enabled ? t('停用', 'Disable') : t('启用', 'Enable')}
                          question={
                            (r.enabled
                              ? t(
                                  '将停止所有服务器上的插件实例并停用关联。',
                                  'Stops the plugin and disables its bindings on all servers.',
                                )
                              : t('启用此插件？', 'Enable this plugin?')) +
                            ' ' +
                            r.name
                          }
                          action={() => act(r.enabled ? 'disable' : 'enable')}
                        />
                      )}
                      <Button disabled={busy} onClick={() => run(() => act('reload'))}>
                        {t('重载', 'Reload')}
                      </Button>
                      <Confirm
                        label={t('删除', 'Delete')}
                        question={t('永久删除本地资源 ', 'Permanently remove ') + r.name + '?'}
                        action={() => act('')}
                      />
                    </div>
                  </div>
                )
              })
            ) : (
              <Blank text={t('请导入本地文件', 'Import a local file to get started')} />
            )
          }
        </Load>
      </Panel>
      {plugins && (
        <>
          <Panel title={t('按服务器查看插件页面', 'Browse plugin pages by server')}>
            <Select
              placeholder={t('选择服务器', 'Select server')}
              value={sid}
              onChange={pick}
              options={servers.data?.map((v) => ({ label: v.name, value: v.id }))}
            />
          </Panel>
          {server && <PluginPages server={server} key={sid} />}
        </>
      )}
      {selected && (
        <Modal open width={720} footer={null} title={selected.name} onCancel={() => select(undefined)}>
          <Details path={kind + '/' + id(selected.id)} plugins={plugins} servers={servers} serverId={server?.id} />
        </Modal>
      )}
      {file && (
        <Modal
          open
          title={t('确认导入可信文件', 'Import trusted file')}
          confirmLoading={busy}
          onCancel={() => set(undefined)}
          onOk={() =>
            run(
              async () => {
                const data = new FormData()
                data.append('file', file)
                if (plugins && upgrade) data.append('upgrade', 'true')
                await api(kind + '/import', 'POST', data)
              },
              () => {
                set(undefined)
                setUpgrade(false)
                list.reload()
              },
            )
          }
        >
          {file.name} · {bytes(file.size)}
          {plugins && <Checkbox checked={upgrade} onChange={(event) => setUpgrade(event.target.checked)}>{t('明确升级同 ID 插件', 'Explicitly upgrade the installed plugin with the same ID')}</Checkbox>}
        </Modal>
      )}
    </>
  )
}
