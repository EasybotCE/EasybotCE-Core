import { useEffect, useState, type ReactNode } from 'react'
import { App, Button, Input, InputNumber, Modal, Select, Space, Switch, Table, Tag } from 'antd'
import { DownloadOutlined, SettingOutlined, SearchOutlined } from '@ant-design/icons'
import { api, Blank, date, Load, Panel, useAction, useData, useText, type Servers, type Server } from './common'
type Settings = { level: string; persistent: boolean; retentionDays: number; maxRows: number }
type Log = { id: string; level: string; source: string; message: string; requestId: string; time: string }
const levels = ['debug', 'info', 'warn', 'error'].map((value) => ({ value, label: value.toUpperCase() }))
const pageSize = 30
const quickRanges: { key: string; zh: string; en: string; minutes: number }[] = [
  { key: '15m', zh: '最近 15 分钟', en: 'Last 15 minutes', minutes: 15 },
  { key: '1h', zh: '最近 1 小时', en: 'Last hour', minutes: 60 },
  { key: '24h', zh: '最近 24 小时', en: 'Last 24 hours', minutes: 24 * 60 },
  { key: '7d', zh: '最近 7 天', en: 'Last 7 days', minutes: 7 * 24 * 60 },
]
// datetime-local 使用本地时间且精确到分钟；toISOString 在提交时统一转换。
function localInput(date: Date) {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}
function buildQuery(filters: Record<string, string>) {
  const q = new URLSearchParams()
  for (const [k, v] of Object.entries(filters))
    if (v) q.set(k, ['from', 'to'].includes(k) ? new Date(v).toISOString() : v)
  return q.toString()
}
// highlight 把关键词在消息正文中高亮为 mark，大小写不敏感，不拼接 HTML。
function highlight(text: string, keyword: string): ReactNode {
  const needle = keyword.trim()
  if (!needle) return text
  const lower = text.toLowerCase()
  const target = needle.toLowerCase()
  const parts: ReactNode[] = []
  let start = 0
  let index = lower.indexOf(target, start)
  while (index >= 0) {
    if (index > start) parts.push(text.slice(start, index))
    parts.push(<mark key={index}>{text.slice(index, index + needle.length)}</mark>)
    start = index + needle.length
    index = lower.indexOf(target, start)
  }
  if (start < text.length) parts.push(text.slice(start))
  return parts
}
function selectedLevels(value?: string) {
  return (value || '').split(',').map((item) => item.trim()).filter(Boolean)
}
function Editor({ close, initial }: { close: () => void; initial: Settings }) {
  const t = useText(),
    { run, busy } = useAction(),
    [v, set] = useState(initial)
  return (
    <Modal
      open
      title={t('日志设置', 'Log settings')}
      confirmLoading={busy}
      onCancel={close}
      onOk={() =>
        run(
          () =>
            api('logs/settings', 'PUT', {
              persistent: v.persistent,
              level: v.level,
              retentionDays: v.retentionDays,
              maxRows: v.maxRows,
            }),
          close,
        )
      }
    >
      <div className="stack">
        <label>
          {t('记录级别', 'Minimum level')}
          <Select value={v.level} options={levels} onChange={(level) => set({ ...v, level })} />
        </label>
        <label>
          <Switch checked={v.persistent} onChange={(persistent) => set({ ...v, persistent })} />{' '}
          {t('持久化日志', 'Persist logs')}
        </label>
        <label>
          {t('保留天数', 'Days to retain')}
          <InputNumber
            min={1}
            max={3650}
            precision={0}
            value={v.retentionDays}
            onChange={(n) => n && set({ ...v, retentionDays: n })}
          />
        </label>
        <label>
          {t('最大记录数', 'Maximum entries')}
          <InputNumber
            min={1000}
            max={10000000}
            precision={0}
            value={v.maxRows}
            onChange={(n) => n && set({ ...v, maxRows: n })}
          />
        </label>
      </div>
    </Modal>
  )
}
export default function Logs({ servers }: { servers: Servers }) {
  const t = useText(),
    { message } = App.useApp(),
    [open, show] = useState(false),
    [filters, set] = useState<Record<string, string>>({}),
    [query, apply] = useState(''),
    [page, turn] = useState(1),
    [auto, setAuto] = useState(false),
    [exporting, setExporting] = useState(false),
    [live, setLive] = useState(false),
    [liveItems, setLiveItems] = useState<Log[]>([]),
    [presets, setPresets] = useState<{ name: string; filters: Record<string, string> }[]>(() => {
      try {
        const raw = localStorage.getItem('easybot_log_presets')
        if (raw) {
          const parsed = JSON.parse(raw)
          if (Array.isArray(parsed)) return parsed
        }
      } catch {
        /* ignore corrupted local presets */
      }
      return []
    }),
    [presetOpen, showPreset] = useState(false),
    [presetName, setPresetName] = useState('')
  const list = useData<{ items: Log[]; total: number }>(
      'logs?limit=' + pageSize + '&offset=' + (page - 1) * pageSize + '&' + query,
      auto ? 5000 : 0,
    ),
    adapters = useData<Server[]>('adapter/list')
  const settings = useData<Settings>(open ? 'logs/status' : '')
  const appliedKeyword = new URLSearchParams(query).get('q') || ''
  // 实时流使用 SSE：切换筛选或离开页面时关闭连接。
  useEffect(() => {
    if (!live) return
    const source = new EventSource('/api/v1/logs/stream?' + query)
    source.onmessage = (event) => {
      try {
        const item = JSON.parse(event.data) as Log
        if (!item.id) return
        setLiveItems((previous) =>
          previous.some((row) => row.id === item.id) ? previous : [item, ...previous].slice(0, 200),
        )
      } catch {
        /* ignore malformed frame */
      }
    }
    return () => source.close()
  }, [live, query])
  function search(next: Record<string, string>, resetPage = true) {
    set(next)
    apply(buildQuery(next))
    if (resetPage) turn(1)
    setLiveItems([])
    list.reload()
  }
  function savePreset() {
    const name = presetName.trim()
    if (!name) {
      void message.warning(t('请输入预设名称', 'Enter a preset name'))
      return
    }
    const next = [...presets.filter((item) => item.name !== name), { name, filters: { ...filters } }].slice(-20)
    setPresets(next)
    try {
      localStorage.setItem('easybot_log_presets', JSON.stringify(next))
    } catch {
      /* ignore storage quota errors */
    }
    setPresetName('')
    showPreset(false)
    void message.success(t('已保存筛选预设', 'Filter preset saved'))
  }
  function quickRange(minutes: number) {
    const to = new Date()
    const from = new Date(to.getTime() - minutes * 60_000)
    search({ ...filters, from: localInput(from), to: localInput(to) })
  }
  async function exportLogs() {
    setExporting(true)
    try {
      const response = await fetch('/api/v1/logs/export?' + query, { credentials: 'same-origin' })
      if (!response.ok) {
        let detail = ''
        try {
          const parsed = await response.json()
          detail = parsed?.message || ''
        } catch {
          detail = ''
        }
        throw new Error(detail || response.statusText || 'export failed')
      }
      const blob = await response.blob()
      const url = URL.createObjectURL(blob)
      const link = document.createElement('a')
      link.href = url
      link.download = 'easybot-logs-' + Date.now() + '.csv'
      document.body.appendChild(link)
      link.click()
      link.remove()
      URL.revokeObjectURL(url)
      void message.success(t('已导出当前筛选结果（最多 10000 条）', 'Exported matching entries (up to 10000)'))
    } catch (e) {
      void message.error(e instanceof Error ? e.message : t('导出失败', 'Export failed'))
    } finally {
      setExporting(false)
    }
  }
  function field(key: string, label: string, options?: { label: string; value: string }[], type = 'text') {
    const update = (v: string) => set({ ...filters, [key]: v || '' })
    return (
      <label>
        {label}
        {options ? (
          <Select
            allowClear
            placeholder={t('全部', 'All')}
            options={options}
            value={filters[key] || undefined}
            onChange={update}
          />
        ) : (
          <Input
            type={type}
            allowClear
            value={filters[key] || ''}
            onChange={(e) => update(e.target.value)}
          />
        )}
      </label>
    )
  }
  const options = (a?: Server[]) => (a || []).map((v) => ({ label: v.name, value: v.id }))
  return (
    <>
      <Panel
        title={t('Core 运行日志', 'Core logs')}
        extra={
          <Button icon={<SettingOutlined />} onClick={() => show(true)}>
            {t('设置', 'Settings')}
          </Button>
        }
      >
        <div className="row" style={{ marginBottom: 12, flexWrap: 'wrap' }}>
          <Space wrap>
            <span>{t('快捷范围', 'Quick range')}</span>
            {quickRanges.map((range) => (
              <Button key={range.key} size="small" onClick={() => quickRange(range.minutes)}>
                {t(range.zh, range.en)}
              </Button>
            ))}
            <Button
              size="small"
              onClick={() => {
                const next = { ...filters }
                delete next.from
                delete next.to
                search(next)
              }}
            >
              {t('不限时间', 'Any time')}
            </Button>
            <Select
              allowClear
              size="small"
              style={{ width: 150 }}
              aria-label={t('筛选预设', 'Filter preset')}
              placeholder={t('筛选预设', 'Filter preset')}
              options={presets.map((preset) => ({ value: preset.name, label: preset.name }))}
              onChange={(name: string) => {
                const preset = presets.find((item) => item.name === name)
                if (preset) search(preset.filters)
              }}
            />
            <Button size="small" onClick={() => showPreset(true)}>
              {t('保存预设', 'Save preset')}
            </Button>
          </Space>
          <Space wrap>
            <Switch
              size="small"
              aria-label={t('自动刷新', 'Auto refresh')}
              checked={auto}
              onChange={(checked) => setAuto(checked)}
            />
            <span>{t('自动刷新（5 秒）', 'Auto refresh (5s)')}</span>
            <Switch
              size="small"
              aria-label={t('实时流', 'Live stream')}
              checked={live}
              onChange={(checked) => setLive(checked)}
            />
            <span>{t('实时流', 'Live stream')}</span>
            <Button icon={<DownloadOutlined />} loading={exporting} onClick={() => void exportLogs()}>
              {t('导出 CSV', 'Export CSV')}
            </Button>
          </Space>
        </div>
        <form
          className="fields"
          onSubmit={(e) => {
            e.preventDefault()
            search(filters)
          }}
        >
          {field('from', t('开始时间', 'From'), undefined, 'datetime-local')}
          {field('to', t('结束时间', 'To'), undefined, 'datetime-local')}
          <label>
            {t('级别', 'Level')}
            <Select
              mode="multiple"
              allowClear
              placeholder={t('全部', 'All')}
              options={levels}
              value={selectedLevels(filters.level)}
              onChange={(values: string[]) => set({ ...filters, level: values.join(',') })}
            />
          </label>
          {field('component', t('组件', 'Component'))}
          {field('q', t('关键词', 'Keyword'))}
          {field('requestId', 'Request ID')}
          {field('serverId', t('服务器', 'Server'), options(servers.data))}
          {field('adapterId', t('适配器', 'Adapter'), options(adapters.data))}
          <div className="row">
            <Button type="primary" htmlType="submit" icon={<SearchOutlined />}>
              {t('查询', 'Search')}
            </Button>
            <Button onClick={() => search({})}>{t('重置', 'Reset')}</Button>
          </div>
        </form>
      </Panel>
      <Panel>
        <Load query={list}>
          {(data) => (
            <Table<Log>
              size="small"
              scroll={{ x: 740 }}
              rowKey="id"
              dataSource={data.items || []}
              pagination={{
                current: page,
                pageSize,
                total: data.total,
                showSizeChanger: false,
                onChange: turn,
              }}
              columns={[
                { title: t('时间', 'Time'), dataIndex: 'time', width: 173, render: date },
                {
                  title: t('级别', 'Level'),
                  dataIndex: 'level',
                  width: 90,
                  render: (level: string) => (
                    <Tag color={level === 'warn' ? 'orange' : level === 'error' ? 'red' : 'blue'}>
                      {level}
                    </Tag>
                  ),
                },
                { title: t('组件', 'Component'), dataIndex: 'source', width: 115 },
                {
                  title: t('消息', 'Message'),
                  render: (_, l) => (
                    <div className="break">
                      {highlight(l.message, appliedKeyword)}
                      <br />
                      <small>{l.requestId}</small>
                    </div>
                  ),
                },
              ]}
            />
          )}
        </Load>
      </Panel>
      {live && (
        <Panel title={t('实时日志流', 'Live log stream')} extra={<Tag color="processing">{t('SSE 实时', 'SSE live')}</Tag>}>
          {liveItems.length ? (
            <Table<Log>
              size="small"
              scroll={{ x: 740 }}
              rowKey="id"
              pagination={false}
              dataSource={liveItems}
              columns={[
                { title: t('时间', 'Time'), dataIndex: 'time', width: 173, render: date },
                {
                  title: t('级别', 'Level'),
                  dataIndex: 'level',
                  width: 90,
                  render: (level: string) => (
                    <Tag color={level === 'warn' ? 'orange' : level === 'error' ? 'red' : 'blue'}>{level}</Tag>
                  ),
                },
                { title: t('组件', 'Component'), dataIndex: 'source', width: 115 },
                {
                  title: t('消息', 'Message'),
                  render: (_, l) => (
                    <div className="break">
                      {highlight(l.message, appliedKeyword)}
                      <br />
                      <small>{l.requestId}</small>
                    </div>
                  ),
                },
              ]}
            />
          ) : (
            <Blank text={t('等待新日志…', 'Waiting for new logs…')} />
          )}
        </Panel>
      )}
      <Modal
        open={presetOpen}
        title={t('保存筛选预设', 'Save filter preset')}
        okText={t('保存', 'Save')}
        cancelText={t('取消', 'Cancel')}
        onCancel={() => showPreset(false)}
        onOk={savePreset}
      >
        <Input
          aria-label={t('预设名称', 'Preset name')}
          value={presetName}
          onChange={(e) => setPresetName(e.target.value)}
          placeholder={t('例如：错误日志', 'e.g. Errors')}
        />
      </Modal>
      {open && <Load query={settings}>{(s) => <Editor initial={s} close={() => show(false)} />}</Load>}
    </>
  )
}
