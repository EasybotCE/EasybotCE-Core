import { useState } from 'react'
import { Button, Input, InputNumber, Modal, Select, Switch, Table, Tag } from 'antd'
import { SettingOutlined, SearchOutlined } from '@ant-design/icons'
import { api, date, Load, Panel, useAction, useData, useText, type Servers, type Server } from './common'
type Settings = { level: string; persistent: boolean; retentionDays: number; maxRows: number }
type Log = { id: string; level: string; source: string; message: string; requestId: string; time: string }
const levels = ['debug', 'info', 'warn', 'error'].map((value) => ({ value, label: value.toUpperCase() }))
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
    [open, show] = useState(false),
    [filters, set] = useState<Record<string, string>>({}),
    [query, apply] = useState(''),
    [page, turn] = useState(1)
  const list = useData<{ items: Log[]; total: number }>(
      'logs?limit=30&offset=' + (page - 1) * 30 + '&' + query,
    ),
    adapters = useData<Server[]>('adapter/list')
  const settings = useData<Settings>(open ? 'logs/status' : '')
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
        <form
          className="fields"
          onSubmit={(e) => {
            e.preventDefault()
            const q = new URLSearchParams()
            for (const [k, v] of Object.entries(filters))
              if (v) q.set(k, ['from', 'to'].includes(k) ? new Date(v).toISOString() : v)
            apply(q.toString())
            turn(1)
            list.reload()
          }}
        >
          {field('from', t('开始时间', 'From'), undefined, 'datetime-local')}
          {field('to', t('结束时间', 'To'), undefined, 'datetime-local')}
          {field('level', t('级别', 'Level'), levels)}
          {field('component', t('组件', 'Component'))}
          {field('q', t('关键词', 'Keyword'))}
          {field('requestId', 'Request ID')}
          {field('serverId', t('服务器', 'Server'), options(servers.data))}
          {field('adapterId', t('适配器', 'Adapter'), options(adapters.data))}
          <div className="row">
            <Button type="primary" htmlType="submit" icon={<SearchOutlined />}>
              {t('查询', 'Search')}
            </Button>
            <Button
              onClick={() => {
                set({})
                apply('')
                turn(1)
                list.reload()
              }}
            >
              {t('重置', 'Reset')}
            </Button>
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
                pageSize: 30,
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
                      {l.message}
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
      {open && <Load query={settings}>{(s) => <Editor initial={s} close={() => show(false)} />}</Load>}
    </>
  )
}
