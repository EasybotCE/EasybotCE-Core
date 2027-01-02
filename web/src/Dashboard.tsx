import { Alert, Button, Progress, Tag } from 'antd'
import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  ReloadOutlined,
  RightOutlined,
  ClockCircleOutlined,
  CheckCircleFilled,
} from '@ant-design/icons'
import {
  Blank,
  bytes,
  date,
  id,
  Load,
  Panel,
  Status,
  useData,
  useText,
  type Servers,
  type Server,
} from './common'
import { serverHref } from './serverRoutes'

type Usage = { used: number; total: number }
type Sample = {
  at: string
  cpu: number | null
  memory: Usage | null
  disk: Usage | null
  rx?: number
  tx?: number
}
type Overview = {
  uptimeSeconds: number
  startedAt: string
  resources?: Sample[]
  recent: { id: string; time: string; source: string; level: string; message: string }[]
}
const percent = (v?: Usage | null) => (v?.total ? (100 * v.used) / v.total : null)
const pct = (n?: number | null) => (n == null ? '—' : n.toFixed(1) + '%')
function Graph({ data }: { data: Sample[] }) {
  const t = useText()
  const lastTime = Date.parse(data.at(-1)?.at || '')
  const elapsed = (lastTime - Date.parse(data[0]?.at || '')) / 1000
  const duration = Math.max(12, Math.ceil((elapsed || 0) / 4) * 4)
  const x = (i: number) => 600 * (1 - (lastTime - Date.parse(data[i].at)) / 1000 / duration)
  return (
    <div className="chart">
      <svg
        viewBox="0 0 600 170"
        preserveAspectRatio="none"
        role="img"
        aria-label={t('最近两分钟 CPU 和内存使用率', 'CPU and memory over two minutes')}
      >
        {[0, 25, 50, 75, 100].map((n) => (
          <line
            key={n}
            x1="0"
            x2="600"
            y1={165 - 1.6 * n}
            y2={165 - 1.6 * n}
            stroke="currentColor"
            strokeDasharray="4 4"
          />
        ))}
        {['#6557ed', '#19b6ad'].map((color, index) => {
          let move = true
          let path = ''
          data.forEach((s, i) => {
            const n = index ? percent(s.memory) : s.cpu
            if (n == null) {
              move = true
              return
            }
            path += (move ? 'M' : 'L') + x(i) + ' ' + (165 - n * 1.6) + ' '
            move = false
          })
          const last = data.at(-1),
            n = index ? percent(last?.memory) : last?.cpu
          return (
            <g key={color}>
              <path
                d={path}
                stroke={color}
                vectorEffect="non-scaling-stroke"
                strokeWidth="2.5"
                fill="none"
              />
              {n != null && <circle cx="598" cy={165 - n * 1.6} r="3" fill={color} />}
            </g>
          )
        })}
      </svg>
      <div className="axis">
        {[100, 75, 50, 25, 0].map((n) => (
          <span key={n}>{n}%</span>
        ))}
      </div>
      <div className="between">
        {[4, 3, 2, 1].map((n) => (
          <span key={n}>−{(duration * n) / 4} s</span>
        ))}
        <span>{t('现在', 'Now')}</span>
      </div>
    </div>
  )
}
function AdapterRow({ account }: { account: Server }) {
  const t = useText()
  const status = useData<{ state: string; lastError?: string }>(
    'adapter/' + id(account.id) + '/status',
    10000,
  )
  return (
    <div className="line">
      <a href="#/accounts">{account.name}</a>
      {account.enabled ? (
        <Load query={status}>
          {(s) => (
            <span title={s.lastError}>
              <Status online={s.state === 'connected'} />
            </span>
          )}
        </Load>
      ) : (
        <Tag>{t('已停用', 'Disabled')}</Tag>
      )}
    </div>
  )
}
export default function Dashboard({ servers }: { servers: Servers }) {
  const t = useText(),
    overview = useData<Overview>('dashboard/data', 3000),
    adapters = useData<Server[]>('adapter/list', 15000)
  return (
    <Load query={overview}>
      {(d) => {
        const data = d.resources || [],
          s = data.at(-1),
          disk = percent(s?.disk)
        const notes = (d.recent || []).filter((l) => ['warn', 'error'].includes(l.level.toLowerCase()))
        const offline = (servers.data || []).filter((v) => v.enabled && v.bridge?.state !== 'online')
        const time = d.uptimeSeconds
        return (
          <>
            <div className="between">
              <div>
                <h1>{t('运行概览', 'Overview')}</h1>
                <span className="muted" title={date(d.startedAt)}>
                  <ClockCircleOutlined /> {t('已运行', 'Uptime')} {Math.floor(time / 86400)}d{' '}
                  {Math.floor(time / 3600) % 24}h {Math.floor(time / 60) % 60}m {time % 60}s
                </span>
              </div>
              <Button
                icon={<ReloadOutlined />}
                onClick={() => {
                  overview.reload()
                  servers.reload()
                  adapters.reload()
                }}
              >
                {t('刷新', 'Refresh')}
              </Button>
            </div>
            <Panel
              title={t('主机资源', 'Host resources')}
              extra={<span className="muted">{s ? date(s.at) : t('采样中', 'Sampling')}</span>}
            >
              <div className="metrics">
                <div>
                  <div className="row">
                    <div>
                      <i className="key" /> CPU <strong>{pct(s?.cpu)}</strong>
                    </div>
                    <div>
                      <i className="key green" /> {t('内存', 'Memory')}{' '}
                      <strong>{pct(percent(s?.memory))}</strong>{' '}
                      <small>
                        {bytes(s?.memory?.used)} / {bytes(s?.memory?.total)}
                      </small>
                    </div>
                  </div>
                  <Graph data={data} />
                </div>
                <div className="rates">
                  <h3>{t('数据盘', 'Data volume')}</h3>
                  <div className="between">
                    <strong>{pct(disk)}</strong>
                    <small>
                      {bytes(s?.disk?.used)} / {bytes(s?.disk?.total)}
                    </small>
                  </div>
                  <Progress percent={disk ?? 0} showInfo={false} strokeColor="#6557ed" />
                  <h3>{t('网络速率', 'Network')}</h3>
                  <div className="between">
                    <span>
                      <ArrowDownOutlined /> {t('接收', 'Inbound')}
                    </span>
                    <b>{s?.rx == null ? '—' : bytes(s.rx) + '/s'}</b>
                  </div>
                  <div className="between">
                    <span>
                      <ArrowUpOutlined /> {t('发送', 'Outbound')}
                    </span>
                    <b>{s?.tx == null ? '—' : bytes(s.tx) + '/s'}</b>
                  </div>
                </div>
              </div>
            </Panel>
            <div className="columns">
              <Panel title={t('连接状态', 'Connections')}>
                <div className="line">
                  <h3>{t('服务器', 'Servers')}</h3>
                  <a href="/servers">
                    {t('管理', 'Manage')} <RightOutlined />
                  </a>
                </div>
                <Load query={servers}>
                  {(list) =>
                    list.length ? (
                      list.map((v) => (
                        <div className="line" key={v.id}>
                          <a href={serverHref(v.id)}>{v.name}</a>
                          <Status online={v.bridge?.state === 'online'} />
                        </div>
                      ))
                    ) : (
                      <Blank text={t('尚未添加服务器', 'No servers configured')} />
                    )
                  }
                </Load>
                <div className="line">
                  <h3>{t('适配器', 'Adapters')}</h3>
                  <a href="#/accounts">
                    {t('管理', 'Manage')} <RightOutlined />
                  </a>
                </div>
                <Load query={adapters}>
                  {(list) =>
                    list?.length ? (
                      list.map((v) => <AdapterRow key={v.id} account={v} />)
                    ) : (
                      <Blank text={t('尚未添加账号', 'No accounts configured')} />
                    )
                  }
                </Load>
              </Panel>
              <div className="stack">
                <Panel
                  title={t('重要提醒', 'Important alerts')}
                  extra={<a href="#/logs">{t('查看日志', 'View logs')}</a>}
                >
                  {offline.map((v) => (
                    <Alert
                      key={v.id}
                      type="warning"
                      showIcon
                      title={v.name + t(' 尚未连接 Bridge', ' is disconnected from Bridge')}
                    />
                  ))}
                  {notes.map((v) => (
                    <Alert
                      key={v.id}
                      type={v.level.toLowerCase() === 'error' ? 'error' : 'warning'}
                      showIcon
                      title={v.message}
                      description={v.source + ' · ' + date(v.time)}
                    />
                  ))}
                  {!offline.length && !notes.length && (
                    <p>
                      <CheckCircleFilled style={{ color: '#1ead88' }} />{' '}
                      {t('近期没有新的告警', 'No recent alerts')}
                    </p>
                  )}
                </Panel>
                <Panel title={t('公告', 'Announcements')}>
                  <span className="muted">{t('暂未开放', 'Coming soon')}</span>
                </Panel>
              </div>
            </div>
          </>
        )
      }}
    </Load>
  )
}
