import { useState, useRef, useEffect } from 'react'
import { Alert, App, Button, Checkbox, Input, Modal, Select, Space, Tag, Progress, InputNumber, Switch, Table } from 'antd'
import {
  PlusOutlined, SendOutlined, CodeOutlined, PlayCircleOutlined, PauseCircleOutlined, ReloadOutlined,
  CloudDownloadOutlined, TeamOutlined, LinkOutlined, SafetyOutlined, AppstoreOutlined, PictureOutlined,
  MessageOutlined, KeyOutlined, SettingOutlined, ArrowRightOutlined, UploadOutlined,
  FolderOutlined, FileTextOutlined, ArrowUpOutlined,
} from '@ant-design/icons'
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
import Roles from './Roles'
import { Bindings, Commands, Links } from './ServerTools'
import { ScopedAssets } from './Assets'
import { serverHref, serverPageLabels, type ServerPage } from './serverRoutes'

type Player = string | Record<string, unknown> | null
type Core = { id: string; name: string; kind: string; source: string }
type GameVersion = { id: string; stable: boolean; source: string }
type CoreVersion = { id: string; core: string; minecraftVersion: string; build?: string; channel?: string; stable?: boolean; name?: string; size?: number; installer?: boolean; downloadUrl?: string; sha256?: string; source: string }
type ManagedJob = { id: string; serverId: string; state: string; stage: string; progress: number; message: string; error?: string }
type ManagedInstance = { serverId: string; mode: string; bridgeState?: string; state: string; directory: string; core: string; minecraftVersion: string; pid?: number; console: string[]; eulaAccepted: boolean; error?: string }
type ManagedBackup = { name: string; locked: boolean; size: number; createdAt: string }
type ManagedModule = {
  name: string
  directory: string
  enabled: boolean
  size: number
  modifiedAt: string
  meta?: { id?: string; name?: string; version?: string; description?: string; authors?: string[]; dependencies?: string[]; source?: string }
}
type ServerFileEntry = { name: string; path: string; isDir: boolean; size: number; modifiedAt: string }
type ServerFileList = { path: string; entries: ServerFileEntry[] }
type ServerFileContent = { path: string; size: number; content: string; modifiedAt: string }

// 与服务端 DefaultModuleDirectory 保持一致：Bukkit 系列/Velocity 使用 plugins，其余模组核心使用 mods。
function moduleKind(core?: string): 'plugins' | 'mods' {
  return ['fabric', 'forge', 'neoforge', 'quilt'].includes((core || '').toLowerCase()) ? 'mods' : 'plugins'
}

function ManagedModules({ base, core, running }: { base: string; core?: string; running: boolean }) {
  const t = useText()
  const { run } = useAction()
  const [kind, setKind] = useState<'plugins' | 'mods'>(() => moduleKind(core))
  useEffect(() => { setKind(moduleKind(core)) }, [core])
  const list = useData<ManagedModule[]>(base + 'modules/' + kind)
  const input = useRef<HTMLInputElement>(null)
  return <Panel
    title={t('插件与模组', 'Plugins and mods')}
    extra={<Space wrap>
      <Select aria-label={t('插件目录类型', 'Plugin directory')} value={kind} onChange={(v) => setKind(v as 'plugins' | 'mods')} options={[{ value: 'plugins', label: t('插件 (plugins)', 'Plugins (plugins)') }, { value: 'mods', label: t('模组 (mods)', 'Mods (mods)') }]} />
      <Button icon={<UploadOutlined />} onClick={() => input.current?.click()}>{t('上传', 'Upload')}</Button>
      <input ref={input} type="file" accept=".jar,.zip" style={{ display: 'none' }} aria-label={t('上传插件或模组文件', 'Upload plugin or mod file')} onChange={async (e) => {
        const file = e.target.files?.[0]
        e.target.value = ''
        if (!file) return
        const form = new FormData()
        form.append('file', file)
        await run(async () => { await api(base + 'modules/' + kind, 'POST', form); list.reload() })
      }} />
    </Space>}
  >
    <p className="muted">{t('支持 .jar / .zip；禁用通过在文件名追加 .disabled 实现，不修改文件内容。', 'Supports .jar / .zip. Disabling appends .disabled without changing file contents.')}{running ? t(' 当前服务器正在运行，变更将在重启后生效。', ' The server is running; changes apply after restart.') : ''}</p>
    <Load query={list}>
      {(items) => items.length ? <Table<ManagedModule>
        size="small"
        pagination={false}
        rowKey="name"
        dataSource={items}
        columns={[
          { title: t('文件名', 'File'), dataIndex: 'name', render: (_: unknown, row: ManagedModule) => <div><span>{row.name}</span>{row.meta && (row.meta.name || row.meta.version) && <div><small>{[row.meta.name, row.meta.version].filter(Boolean).join(' · ')}{row.meta.source ? ` (${row.meta.source})` : ''}</small></div>}{row.meta?.description && <div><small className="muted">{row.meta.description}</small></div>}</div> },
          { title: t('状态', 'State'), width: 90, render: (_: unknown, row: ManagedModule) => <Tag color={row.enabled ? 'success' : 'default'}>{row.enabled ? t('启用', 'Enabled') : t('已禁用', 'Disabled')}</Tag> },
          { title: t('大小', 'Size'), width: 100, render: (_: unknown, row: ManagedModule) => `${(row.size / 1024).toFixed(1)} KiB` },
          {
            title: t('操作', 'Actions'), width: 210, render: (_: unknown, row: ManagedModule) => <Space>
              <Button size="small" onClick={() => void run(async () => { await api(base + 'modules/' + kind + '/' + encodeURIComponent(row.name) + '/enabled', 'PUT', { enabled: !row.enabled }); list.reload() })}>{row.enabled ? t('禁用', 'Disable') : t('启用', 'Enable')}</Button>
              <Confirm label={t('删除文件', 'Delete file')} question={t('删除后无法恢复该插件文件。', 'This permanently deletes the plugin file.')} action={async () => { await api(base + 'modules/' + kind + '/' + encodeURIComponent(row.name), 'DELETE'); list.reload() }} />
            </Space>,
          },
        ]}
      /> : <Blank text={t('目录为空，尚无插件或模组', 'No plugins or mods in this directory')} />}
    </Load>
  </Panel>
}

function HostedSetup({ done }: { done: (serverId: string) => void }) {
  const { modal } = App.useApp()
  const t = useText()
  const cores = useData<Core[]>('managed-servers/cores')
  const [core, setCore] = useState('paper'), [mc, setMC] = useState(''), [version, setVersion] = useState<CoreVersion>(), [name, setName] = useState(''), [directory, setDirectory] = useState('my-server'), [vendor, setVendor] = useState('temurin'), [min, setMin] = useState(1024), [max, setMax] = useState(4096), [jvmArgs, setJvmArgs] = useState(''), [eula, setEula] = useState(false), [jobId, setJobId] = useState(() => { try { return localStorage.getItem('easybot_managed_install_job') || '' } catch { return '' } }), [busy, setBusy] = useState(false)
  const gameVersions = useData<GameVersion[]>(`managed-servers/minecraft-versions?core=${encodeURIComponent(core)}`)
  const versions = useData<CoreVersion[]>(core && mc ? `managed-servers/versions?core=${encodeURIComponent(core)}&minecraftVersion=${encodeURIComponent(mc)}` : '')
  const job = useData<ManagedJob>(jobId ? `managed-jobs/${encodeURIComponent(jobId)}` : '', 1000)
  const terminal = job.data?.state === 'failed' || job.data?.state === 'cancelled'
  const missing = job.errorStatus === 404
  const dismiss = () => {
    try {
      if (localStorage.getItem('easybot_managed_install_job') === jobId)
        localStorage.removeItem('easybot_managed_install_job')
    } catch { /* Storage may be unavailable. */ }
    setJobId('')
  }
  const doneRef = useRef(done)
  useEffect(() => { doneRef.current = done }, [done])
  useEffect(() => { if (jobId) { try { localStorage.setItem('easybot_managed_install_job', jobId) } catch { void 0 } } }, [jobId])
  useEffect(() => { if (gameVersions.data?.length && !gameVersions.data.some(item => item.id === mc)) { setMC(gameVersions.data[0].id); setVersion(undefined) } }, [gameVersions.data, mc])
  useEffect(() => { if (job.data?.state === 'completed') { try { localStorage.removeItem('easybot_managed_install_job') } catch { void 0 }; doneRef.current(job.data.serverId) } }, [job.data?.state, job.data?.serverId])
  const buildLabel = (item: CoreVersion) => {
    const channel = item.stable ? t('稳定版', 'Stable') : item.channel || t('预览版', 'Preview')
    const build = item.build && item.build !== item.id ? `${t('构建', 'Build')} ${item.build}` : `${t('版本', 'Version')} ${item.id}`
    const artifact = item.installer ? t('安装器', 'Installer') : item.name
    return `${item.source} · MC ${item.minecraftVersion} · ${build} · ${channel}${artifact ? ` · ${artifact}` : ''}`
  }
  return <div className="stack">
    <Alert type="info" showIcon title={t('Core 会在本机管理服务端进程和文件。安装任务会持续显示下载、Java、Bridge 部署和失败原因。', 'Core manages the server process and files locally. The task shows download, Java, Bridge deployment, and failure details.')} />
    <div className="form-section">
      <h3>{t('基本信息', 'Basic information')}</h3>
      <div className="fields">
        <label>{t('服务器名称', 'Server name')}<Input value={name} onChange={e => setName(e.target.value)} /></label>
        <label>{t('服务器目录', 'Server directory')}<div className="managed-directory"><span>appdata/servers/</span><Input aria-label={t('托管服务器子目录', 'Managed server subdirectory')} value={directory} onChange={e => setDirectory(e.target.value)} placeholder="my-server" /></div></label>
      </div>
    </div>
    <div className="form-section">
      <h3>{t('核心与版本', 'Core and version')}</h3>
      <div className="fields">
        <label>{t('核心', 'Server core')}<Select value={core} onChange={v => { setCore(v); setMC(''); setVersion(undefined) }} options={(cores.data || []).map(c => ({ value: c.id, label: `${c.name} · ${c.source}` }))} loading={!cores.data && !cores.error} /></label>
        <label>{t('Minecraft 版本', 'Minecraft version')}<Select showSearch={{ optionFilterProp: 'label' }} value={mc || undefined} onChange={v => { setMC(v); setVersion(undefined) }} options={(gameVersions.data || []).map(v => ({ value: v.id, label: `${v.id}${v.stable ? '' : ` · ${t('预览版', 'preview')}`}` }))} loading={!gameVersions.data && !gameVersions.error} placeholder={t('选择核心后加载版本目录', 'Choose a core to load versions')} notFoundContent={gameVersions.error ? t('目录加载失败', 'Catalog failed to load') : t('暂无可用版本', 'No versions available')} /></label>
      </div>
      {cores.error && <Alert type="error" title={cores.error} action={<Button onClick={cores.reload}>{t('重试', 'Retry')}</Button>} />}
      {gameVersions.error && <Alert type="error" title={gameVersions.error} action={<Button onClick={gameVersions.reload}>{t('重试', 'Retry')}</Button>} />}
      <label>{t('可安装构建', 'Installable build')}<Select showSearch={{ optionFilterProp: 'label' }} value={version?.id} onChange={v => setVersion(versions.data?.find(x => x.id === v))} options={(versions.data || []).map(v => ({ value: v.id, label: buildLabel(v) }))} loading={versions.data === undefined && !versions.error} placeholder={mc ? t('选择版本后加载上游构建', 'Choose a version to load upstream builds') : t('先选择 Minecraft 版本', 'Choose a Minecraft version first')} notFoundContent={versions.error ? t('构建目录加载失败', 'Build catalog failed to load') : t('暂无可安装构建', 'No installable builds')} disabled={!mc} /></label>
      {versions.error && <Alert type="error" title={versions.error} action={<Button onClick={versions.reload}>{t('重试', 'Retry')}</Button>} />}
      {version && <div className="selection-summary"><Tag color="blue">{version.source}</Tag><span>{version.name || (version.installer ? t('上游安装器', 'Upstream installer') : version.id)}</span>{version.sha256 && <small>SHA-256 {version.sha256.slice(0, 12)}…</small>}</div>}
    </div>
    <div className="form-section">
      <h3>{t('运行参数', 'Runtime options')}</h3>
      <label>{t('Java 发行版', 'Java distribution')}<Select value={vendor} onChange={setVendor} options={[{ value: 'temurin', label: 'Eclipse Temurin' }, { value: 'microsoft', label: 'Microsoft Build of OpenJDK' }]} /></label>
      <Space wrap><label>{t('最小内存 MB', 'Minimum memory MB')}<InputNumber min={512} max={262144} value={min} onChange={v => setMin(Number(v || 512))} /></label><label>{t('最大内存 MB', 'Maximum memory MB')}<InputNumber min={512} max={262144} value={max} onChange={v => setMax(Number(v || 512))} /></label></Space>
      <label>{t('高级 JVM 参数（空格分隔）', 'Advanced JVM arguments (space separated)')}<Input value={jvmArgs} onChange={e => setJvmArgs(e.target.value)} placeholder="-XX:+UseG1GC -Dfile.encoding=UTF-8" /></label>
    </div>
    <Checkbox checked={eula} onChange={e => setEula(e.target.checked)}>{t('我已阅读并接受 Minecraft EULA', 'I have read and accept the Minecraft EULA')}</Checkbox>
    <a href="https://aka.ms/MinecraftEULA" target="_blank" rel="noreferrer">{t('查看 EULA', 'Review the EULA')}</a>
    {job.error && <Alert type="warning" title={missing ? t('找不到安装任务，可以新建任务。', 'Installation job not found. You can start a new job.') : job.error} />}
    {terminal && <Alert type="info" title={t('新建任务会保留原实例和文件，请选择其他空目录。', 'Starting a new job keeps the previous instance and files. Choose another empty directory.')} />}
    {job.data && <div><Tag color={job.data.state === 'failed' ? 'error' : job.data.state === 'completed' ? 'success' : 'processing'}>{job.data.stage}</Tag><p>{job.data.message}</p><Progress percent={job.data.progress} status={job.data.state === 'failed' ? 'exception' : undefined} />{job.data.error && <Alert type="error" title={job.data.error} />}</div>}
    <Space wrap>
      <Button type="primary" loading={busy} disabled={!name.trim() || !version || !eula || min > max || !directory.trim() || !!jobId} icon={<CloudDownloadOutlined />} onClick={async () => { setBusy(true); try { const result = await api<ManagedJob>('managed-servers/install', 'POST', { server: { kind: 'servers', name: name.trim(), enabled: true, detail: '{}' }, core, minecraftVersion: mc, version, subdirectory: directory.trim(), javaVendor: vendor, minMemoryMb: min, maxMemoryMb: max, jvmArgs: jvmArgs.trim() ? jvmArgs.trim().split(/\s+/) : [], eulaAccepted: eula }); setJobId(result.id) } catch (e) { modal.error({ title: t('安装任务创建失败', 'Could not start installation'), content: e instanceof Error ? e.message : String(e) }) } finally { setBusy(false) } }}>{t('开始下载并安装', 'Download and install')}</Button>
      {jobId && (job.data?.state === 'queued' || job.data?.state === 'running') && <Button danger disabled={busy} onClick={async () => { await api('managed-jobs/' + encodeURIComponent(jobId), 'DELETE'); job.reload() }}>{t('取消任务', 'Cancel task')}</Button>}
      {jobId && terminal && <Button disabled={busy} onClick={async () => {
        setBusy(true)
        try {
          const retried = await api<ManagedJob>('managed-jobs/' + encodeURIComponent(jobId) + '/retry', 'POST', {})
          job.setData(retried)
          job.reload()
        } catch (e) {
          modal.error({ title: t('重试失败', 'Retry failed'), content: e instanceof Error ? e.message : String(e) })
        } finally { setBusy(false) }
      }}>{t('重试安装', 'Retry installation')}</Button>}
      {jobId && (terminal || missing) && <Button disabled={busy} onClick={dismiss}>{t('结束查看并新建', 'Start a new installation')}</Button>}
    </Space>
  </div>
}

function ManagedFiles({ base, running }: { base: string; running: boolean }) {
  const t = useText()
  const { message } = App.useApp()
  const [path, setPath] = useState('')
  const list = useData<ServerFileList>(base + 'files?path=' + encodeURIComponent(path))
  const [editing, setEditing] = useState<{ path: string; content: string } | null>(null)
  const [saving, setSaving] = useState(false)
  async function open(entry: ServerFileEntry) {
    if (entry.isDir) {
      setPath(entry.path)
      return
    }
    try {
      const file = await api<ServerFileContent>(base + 'files/content?path=' + encodeURIComponent(entry.path))
      setEditing({ path: file.path, content: file.content })
    } catch (e) {
      void message.error(e instanceof Error ? e.message : t('读取文件失败', 'Could not read file'))
    }
  }
  async function save() {
    if (!editing) return
    setSaving(true)
    try {
      await api(base + 'files/content', 'PUT', { path: editing.path, content: editing.content })
      setEditing(null)
      void message.success(t('已保存配置文件；重启服务器后生效', 'Config saved; restart the server to apply'))
      list.reload()
    } catch (e) {
      void message.error(e instanceof Error ? e.message : t('保存文件失败', 'Could not save file'))
    } finally {
      setSaving(false)
    }
  }
  const parent = path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : ''
  return <Panel
    title={t('服务器文件', 'Server files')}
    extra={<Space wrap>
      <Button size="small" icon={<ArrowUpOutlined />} disabled={!path} onClick={() => setPath(parent)}>{t('上级目录', 'Parent')}</Button>
      <Button size="small" onClick={() => list.reload()}>{t('刷新', 'Refresh')}</Button>
    </Space>}
  >
    <p className="muted">{t('按服务器目录浏览配置文件；仅支持 UTF-8 文本配置文件（如 .yml/.json/.properties/.toml/.txt），单个文件上限 512 KiB。', 'Browse configuration files in the server directory. Only UTF-8 text files (e.g. .yml/.json/.properties/.toml/.txt) up to 512 KiB are supported.')}{running ? t(' 当前服务器正在运行，保存后需重启生效。', ' The server is running; restart to apply changes.') : ''}</p>
    <p className="muted"><b>{t('当前目录', 'Current directory')}:</b> /{path}</p>
    <Load query={list}>
      {(data) => data.entries.length ? <Table<ServerFileEntry>
        size="small"
        pagination={false}
        rowKey="path"
        dataSource={data.entries}
        columns={[
          { title: t('名称', 'Name'), render: (_: unknown, row: ServerFileEntry) => <Button type="link" size="small" icon={row.isDir ? <FolderOutlined /> : <FileTextOutlined />} onClick={() => void open(row)}>{row.name}</Button> },
          { title: t('类型', 'Type'), width: 80, render: (_: unknown, row: ServerFileEntry) => row.isDir ? t('目录', 'Folder') : t('文件', 'File') },
          { title: t('大小', 'Size'), width: 100, render: (_: unknown, row: ServerFileEntry) => row.isDir ? '—' : `${(row.size / 1024).toFixed(1)} KiB` },
          { title: t('修改时间', 'Modified'), width: 170, render: (_: unknown, row: ServerFileEntry) => date(row.modifiedAt) },
        ]}
      /> : <Blank text={t('目录为空', 'Directory is empty')} />}
    </Load>
    <Modal
      open={!!editing}
      width={820}
      title={editing?.path}
      confirmLoading={saving}
      okText={t('保存', 'Save')}
      cancelText={t('取消', 'Cancel')}
      onCancel={() => setEditing(null)}
      onOk={() => void save()}
    >
      {editing && <Input.TextArea aria-label={t('文件内容', 'File content')} value={editing.content} onChange={(e) => setEditing({ ...editing, content: e.target.value })} rows={18} spellCheck={false} style={{ fontFamily: 'monospace' }} />}
      {running && <Alert type="info" showIcon style={{ marginTop: 8 }} title={t('保存后需重启服务器生效。', 'Restart the server to apply changes.')} />}
    </Modal>
  </Panel>
}

function ManagedOverview({ record, servers, state }: {
  record: Server
  servers: Servers
  state: ReturnType<typeof useData<ManagedInstance[]>>
}) {
  const t = useText(), base = `managed-servers/${id(record.id)}/`
  const instance = state.data?.find(x => x.serverId === record.id)
  const { run } = useAction()
  const [command, setCommand] = useState('')
  const [retention, setRetention] = useState(() => Number(config(record).backupRetention || 10))
  const backups = useData<ManagedBackup[]>(base + 'backups?details=1')
  const call = (operation: string) => run(async () => { await api(base + operation, 'POST', {}); state.reload(); servers.reload() })
  const running = instance?.state === 'running'
  const operationButtons = <Space wrap>
    <Button type="primary" icon={<PlayCircleOutlined />} disabled={running} onClick={() => void call('start')}>{t('启动', 'Start')}</Button>
    <Button icon={<PauseCircleOutlined />} disabled={!running} onClick={() => void call('stop')}>{t('停止', 'Stop')}</Button>
    <Button icon={<ReloadOutlined />} onClick={() => void call('restart')}>{t('重启', 'Restart')}</Button>
  </Space>
  return <div className="managed-overview-grid">
    <div className="managed-main">
      <Panel className="managed-console-panel" title={<span><CodeOutlined /> {t('本机进程控制台', 'Local process console')}</span>} extra={<Space><Tag color={running ? 'success' : 'default'}>{instance?.state || t('已停止', 'Stopped')}</Tag>{instance?.pid && <small>PID {instance.pid}</small>}</Space>}>
        {instance?.error && <Alert type="error" showIcon title={t('托管进程异常退出', 'Managed process exited unexpectedly')} description={instance.error} />}
        {instance?.bridgeState === 'not_available' && <Alert type="warning" showIcon title={t('普通托管模式', 'Standard hosting mode')} description={t('当前核心没有可用的 Bridge 制品。进程、控制台和备份仍可用，玩家事件、聊天、绑定和在线玩家等游戏内能力暂不可用。', 'No Bridge artifact is available for this core. Process management, console, and backups remain available. In-game capabilities such as player events, chat, bindings, and online player data are unavailable.')} />}
        {instance?.bridgeState === 'installed' && <Alert type="success" showIcon title={t('Bridge 已部署', 'Bridge deployed')} description={t('游戏事件能力由对应的插件或 Mod 提供，控制台仍直接使用本机进程流。', 'In-game capabilities are provided by the matching plugin or mod. The console still uses the local process streams directly.')} />}
        {instance?.bridgeState === 'pending' && <Alert type="info" showIcon title={t('Bridge 状态待确认', 'Bridge status pending')} />}
        <div className="terminal" role="log">{(instance?.console || []).map((line, i) => <div key={i}><MinecraftText text={line} /></div>)}</div>
        <form className="prompt" onSubmit={e => { e.preventDefault(); void run(async () => { await api(base + 'console', 'POST', { command }); setCommand(''); state.reload() }) }}>
          <span>›</span><input aria-label={t('控制台指令', 'Console command')} value={command} onChange={e => setCommand(e.target.value)} disabled={!running} placeholder={t('输入服务器指令', 'Enter a server command')} /><Button type="primary" htmlType="submit" disabled={!running || !command.trim()} icon={<SendOutlined />} />
        </form>
      </Panel>
      <Panel title={t('停服备份', 'Stopped-server backups')}><Space style={{ marginBottom: 12 }}><span>{t('保留数量', 'Retention')}</span><InputNumber min={1} max={100} value={retention} onChange={v => setRetention(Number(v || 10))} /><Button size="small" onClick={() => void run(() => api(base + 'backup-settings', 'PUT', { retention }))}>{t('保存策略', 'Save policy')}</Button><Button size="small" onClick={() => void run(async () => { await api(base + 'backups', 'POST', {}); backups.reload() })}>{t('立即备份', 'Back up now')}</Button></Space><Load query={backups}>{items => items.length ? <Table size="small" pagination={false} dataSource={items.map(file => ({ ...file, key: file.name }))} columns={[{ title: t('文件', 'File'), dataIndex: 'name' }, { title: t('大小', 'Size'), render: (_: unknown, row: ManagedBackup) => `${Math.round(row.size / 1024 / 1024 * 10) / 10} MiB` }, { title: t('操作', 'Actions'), render: (_: unknown, row: ManagedBackup) => <Space><a href={'/api/v1/' + base + 'backups/' + encodeURIComponent(row.name)}>{t('下载', 'Download')}</a><Button size="small" onClick={() => void run(async () => { await api(base + 'backups/' + encodeURIComponent(row.name) + '/restore', 'POST', {}); state.reload(); backups.reload() })}>{t('恢复', 'Restore')}</Button><Button size="small" onClick={() => void run(async () => { await api(base + 'backups/' + encodeURIComponent(row.name) + '/lock', 'PUT', { locked: !row.locked }); backups.reload() })}>{row.locked ? t('解锁', 'Unlock') : t('锁定', 'Lock')}</Button><Confirm label={t('删除备份', 'Delete backup')} question={row.locked ? t('该备份已锁定，不能删除。', 'This backup is locked and cannot be deleted.') : t('删除后无法恢复该备份文件。', 'This permanently deletes the backup file.')} disabled={row.locked} action={async () => { await api(base + 'backups/' + encodeURIComponent(row.name), 'DELETE'); backups.reload() }} /></Space> }]} /> : <Blank text={t('暂无备份', 'No backups')} />}</Load></Panel>
      <ManagedModules base={base} core={instance?.core} running={!!running} />
      <ManagedFiles base={base} running={!!running} />
    </div>
    <aside className="managed-sidebar">
      <Panel title={t('进程操作', 'Process actions')}><div className="managed-actions">{operationButtons}</div><p className="muted">{t('Core 重启后托管服务器保持停止，需要从此处逐服启动。', 'Hosted servers stay stopped after Core restarts and must be started here.')}</p></Panel>
      <Panel title={t('危险操作', 'Danger zone')}><ManagedDelete record={record} reload={servers.reload} /></Panel>
    </aside>
    <Load query={state}>{items => items.length ? null : <Blank text={t('本机托管状态尚未加载', 'Managed process state is unavailable')} />}</Load>
  </div>
}

function OverviewDetails({ record, managed, instance, online, bridge, gameVersion, onlinePlayers }: { record: Server; managed: boolean; instance?: ManagedInstance; online: boolean; bridge?: Server['bridge']; gameVersion?: string; onlinePlayers?: number }) {
  const t = useText()
  const values: [string, string | number | undefined][] = managed ? [
    [t('运行状态', 'Process status'), instance?.state || t('状态加载中', 'Loading status')],
    [t('服务端核心', 'Server core'), instance?.core || t('未上报', 'Not reported')],
    [t('Minecraft 版本', 'Minecraft version'), instance?.minecraftVersion || t('未上报', 'Not reported')],
    [t('进程 ID', 'Process ID'), instance?.pid ? `PID ${instance.pid}` : t('未运行', 'Stopped')],
    [t('安装目录', 'Install directory'), instance?.directory || config(record).directory || t('未上报', 'Not reported')],
    [t('控制台连接', 'Console connection'), t('本机进程标准输入/输出', 'Local process stdin/stdout')],
    [t('游戏内能力', 'In-game capabilities'), instance?.bridgeState === 'installed' ? t('Bridge 已部署', 'Bridge deployed') : t('普通托管模式', 'Standard hosting mode')],
    [t('服务器 ID', 'Server ID'), record.id],
  ] : [
    [t('运行状态', 'Runtime status'), online ? t('在线', 'Online') : t('离线', 'Offline')],
    [t('服务器地址', 'Server address'), config(record).address || t('未配置', 'Not configured')],
    [t('Bridge 状态', 'Bridge status'), bridge?.state || t('未连接', 'Disconnected')],
    [t('游戏版本', 'Game version'), gameVersion || t('未上报', 'Not reported')],
    [t('插件版本', 'Plugin version'), bridge?.pluginVersion || t('未上报', 'Not reported')],
    [t('在线玩家', 'Players online'), onlinePlayers ?? t('未上报', 'Not reported')],
    [t('最近心跳', 'Last heartbeat'), date(bridge?.lastSeenAt)],
    [t('服务器 ID', 'Server ID'), record.id],
  ]
  return (
    <Panel title={t('基本信息', 'Basic information')}>
      <div className="server-basic-info">{values.map(([label, value]) => <div className="server-basic-row" key={label}><span>{label}</span><b>{value ?? t('未上报', 'Not reported')}</b></div>)}</div>
    </Panel>
  )
}

function FeatureGroups({ serverId }: { serverId: string }) {
  const t = useText()
  const labels = serverPageLabels(t)
  const icons = {
    players: <TeamOutlined />, bindings: <LinkOutlined />, lists: <SafetyOutlined />,
    plugins: <AppstoreOutlined />, templates: <PictureOutlined />, commands: <CodeOutlined />,
    links: <MessageOutlined />, token: <KeyOutlined />, settings: <SettingOutlined />,
  }
  const groups: [string, (keyof typeof icons)[]][] = [
    [t('玩家与访问', 'Players and access'), ['players', 'bindings', 'lists']],
    [t('服务器功能', 'Server features'), ['plugins', 'templates', 'commands']],
    [t('连接与配置', 'Connections and settings'), ['links', 'token', 'settings']],
  ]
  return (
    <Panel title={t('功能组', 'Feature groups')}>
      <div className="server-feature-groups">
        {groups.map(([name, pages]) => (
          <section className="server-feature-group" key={name}>
            <h3>{name}</h3>
            <div className="server-feature-grid">
              {pages.map((page) => (
                <a className="server-feature-tile" key={page} href={serverHref(serverId, page)}>
                  <span className="server-feature-icon" aria-hidden>{icons[page]}</span>
                  <b>{labels[page]}</b>
                  <span className="server-feature-open" aria-hidden>{t('前往', 'Open')} <ArrowRightOutlined /></span>
                </a>
              ))}
            </div>
          </section>
        ))}
      </div>
    </Panel>
  )
}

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
function config(record?: Server): { address?: string; directory?: string; requireBinding?: boolean; kickMessage?: string; mode?: string; backupRetention?: number } {
  return JSON.parse(record?.detail || '{}') || {}
}
function ManagedDelete({ record, reload }: { record: Server; reload: () => void }) {
  const t = useText()
  const remove = async (deleteFiles: boolean) => {
    await api('managed-servers/' + id(record.id), 'DELETE', { confirm: true, deleteFiles })
    reload()
    go('servers')
  }
  return <Space wrap>
    <Confirm label={t('保留文件并删除记录', 'Delete record and keep files')} question={t('服务器进程会先停止，服务器文件会保留。', 'The process will stop first and server files will be kept.')} action={() => remove(false)} />
    <Confirm label={t('永久删除服务器', 'Delete server files permanently')} question={t('服务器进程会先停止，目录和配置将永久删除。', 'The process will stop first and its directory will be permanently removed.')} action={() => remove(true)} />
  </Space>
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
              if (!record) location.assign(serverHref(result.id))
            })
          }
        >
          {t('保存', 'Save')}
        </Button>
        {record && config(record).mode === 'managed' && <ManagedDelete record={record} reload={reload} />}
        {record && config(record).mode !== 'managed' && (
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
type ServerProps = { record: Server; servers: Servers }

function useBridgeSnapshot(record: Server) {
  const snapshot = useData<Snapshot>('servers/' + id(record.id) + '/bridge', 12000)
  const bridge = record.bridge || snapshot.data?.connection
  const online = bridge?.state === 'online' && record.enabled
  const connection = snapshot.data?.connection
  const current = online && connection?.state === 'online' && connection.connectionId === bridge.connectionId
  return { snapshot, bridge, online, current }
}

function OnlinePlayers({ snapshot, current }: ReturnType<typeof useBridgeSnapshot>) {
  const t = useText()
  return (
    <Panel title={t('在线玩家', 'Online players')}>
      <Load query={snapshot}>
        {({ players: p }) =>
          current && p.items?.length ? (
            p.items.map((v, i) => <PlayerRow player={v} key={i} />)
          ) : (
            <Blank text={p.error || (!current || !p.summary.listKnown
              ? t('未上报', 'Not reported') : t('暂无在线玩家', 'No players online'))} />
          )
        }
      </Load>
    </Panel>
  )
}

function Overview({ record, servers }: ServerProps) {
  const t = useText()
  const status = useBridgeSnapshot(record)
  const { snapshot, bridge, online, current } = status
  const managed = config(record).mode === 'managed'
  const hosted = useData<ManagedInstance[]>(managed ? 'managed-servers' : '', 2000)
  const instance = hosted.data?.find((item) => item.serverId === record.id)
  const refresh = () => {
    snapshot.reload()
    if (managed) hosted.reload()
    servers.reload()
  }
  return (
    <>
      <div className="between">
        <PagePath items={[
          { title: t('服务器管理', 'Manage servers'), href: '/servers' },
          { title: record.name },
          { title: t('概览', 'Overview') },
        ]} />
        <div className="row">
          <Tag color={managed ? 'blue' : 'purple'}>{managed ? t('本机托管', 'Local hosting') : t('远程 Bridge', 'Remote Bridge')}</Tag>
          {managed ? (
            <Tag color={instance?.state === 'running' ? 'success' : 'default'}>
              {instance?.state || t('状态加载中', 'Loading status')}
            </Tag>
          ) : <Status online={online} />}
          <Button icon={<ReloadOutlined />} onClick={refresh}>{t('刷新', 'Refresh')}</Button>
        </div>
      </div>
      {managed ? (
        <ManagedOverview record={record} servers={servers} state={hosted} />
      ) : (
        <div className="workspace-grid">
          <Console base={'servers/' + id(record.id) + '/'} online={online} />
          <OnlinePlayers {...status} />
        </div>
      )}
      <div className="server-overview-details">
        <OverviewDetails
          record={record}
          managed={managed}
          instance={instance}
          online={online}
          bridge={bridge}
          gameVersion={current ? snapshot.data?.profile.data?.server_version : undefined}
          onlinePlayers={current ? snapshot.data?.players.summary.online ?? (bridge?.playersKnown ? bridge.onlinePlayers : undefined) : undefined}
        />
        <FeatureGroups serverId={record.id} />
      </div>
    </>
  )
}

function PlayersPage({ record, servers }: ServerProps) {
  const status = useBridgeSnapshot(record)
  return (
    <>
      <OnlinePlayers {...status} />
      <Directory kind="players" servers={servers} server={record} />
    </>
  )
}

function CredentialsPage({ base }: { base: string }) {
  const snapshot = useData<Snapshot>(base + 'bridge')
  return <Load query={snapshot}>{(data) => <Token base={base} snapshot={data} />}</Load>
}

function FeaturePage({ record, servers, section }: ServerProps & { section: string }) {
  const t = useText()
  const base = 'servers/' + id(record.id) + '/'
  const labels = serverPageLabels(t)
  const pages: Record<Exclude<ServerPage, 'overview'>, React.ReactNode> = {
    players: <PlayersPage record={record} servers={servers} />,
    lists: <Access base={base} />,
    token: <CredentialsPage base={base} />,
    settings: <Panel title={t('服务器设置', 'Server settings')}><Settings record={record} reload={servers.reload} /></Panel>,
    bindings: <Bindings base={base} />,
    links: <Links base={base} />,
    roles: <Roles key={base} base={base} />,
    commands: <Commands base={base} serverName={record.name} />,
    plugins: <ScopedAssets server={record} plugins />,
    templates: <ScopedAssets server={record} plugins={false} />,
  }
  const page = Object.hasOwn(pages, section) ? section as keyof typeof pages : undefined
  const missing = t('页面不存在', 'Page not found')
  return (
    <>
      <PagePath items={[
        { title: t('服务器管理', 'Manage servers'), href: '/servers' },
        { title: record.name, href: serverHref(record.id) },
        ...(page === 'roles' ? [{ title: labels.commands, href: serverHref(record.id, 'commands') }] : []),
        { title: page ? labels[page] : missing },
      ]} />
      {page ? pages[page] : <Blank text={missing} />}
    </>
  )
}

export default function ServersPage({ sid, servers, section = 'overview' }: { sid?: string; servers: Servers; section?: string }) {
  const t = useText(),
    [open, show] = useState(false), [mode, setMode] = useState<'remote'|'managed'>('remote')
  return (
    <Load query={servers}>
      {(list) => {
        const server = list.find((v) => id(v.id) === sid)
        if (server) return section === 'overview'
          ? <Overview record={server} servers={servers} />
          : <FeaturePage record={server} servers={servers} section={section} />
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
                  <a href={serverHref(v.id)}>{v.name}</a>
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
              title={t('创建服务器', 'Create server')}
              footer={null}
              onCancel={() => { show(false); setMode('remote') }}
            >
              <div className="row" style={{ marginBottom: 16 }}>
                <Button type={mode === 'managed' ? 'primary' : 'default'} onClick={() => setMode('managed')}>{t('安装并托管', 'Install and manage')}</Button>
                <Button type={mode === 'remote' ? 'primary' : 'default'} onClick={() => setMode('remote')}>{t('远程接入', 'Remote connection')}</Button>
              </div>
              {mode === 'managed' ? <HostedSetup done={serverId => location.assign(serverHref(serverId))} /> : <Settings reload={() => { show(false); servers.reload() }} />}
            </Modal>
          </Panel>
        )
      }}
    </Load>
  )
}
