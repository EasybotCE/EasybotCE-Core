import { useState } from 'react'
import { Input, Select, Tag, Pagination, Drawer, Button } from 'antd'
import { useText, useData, Load, Blank, date, id, type Server, type Servers } from './common'
import { serverHref } from './serverRoutes'
type Profile = {
  key: string
  name: string
  identity: string
  platform: string
  servers: Record<string, boolean>
  online: Record<string, boolean>
  bindings?: {
    id: string
    serverId: string
    playerUuid: string
    playerName?: string
    displayName?: string
    platformType: string
    accountId: string
    boundAt: string
  }[]
  visits?: {
    serverId: string
    adapterId: string
    peerType: string
    peerId: string
    seen: string
    joined: boolean
    name: string
  }[]
  history?: { action: string; serverId: string; occurredAt: string; detail: string }[]
}
type Binding = NonNullable<Profile['bindings']>[number]

function profileRows(p: Profile) {
  const rows: { serverId: string; binding?: Binding }[] = []
  const grouped = new Map<string, Binding[]>(Object.keys(p.servers).map((s) => [s, []]))
  for (const b of p.bindings || []) {
    const list = grouped.get(b.serverId) || []
    list.push(b)
    grouped.set(b.serverId, list)
  }
  for (const [serverId, bindings] of grouped) {
    if (!bindings.length) rows.push({ serverId })
    else for (const binding of bindings) rows.push({ serverId, binding })
  }
  if (!rows.length) rows.push({ serverId: '' })
  return rows
}
export default function Directory({
  kind,
  servers,
  server,
}: {
  kind: 'players' | 'people'
  servers: Servers
  server?: Server
}) {
  const t = useText(),
    players = kind === 'players',
    people = kind === 'people',
    params = new URLSearchParams(server ? location.search : location.hash.split('?')[1]),
    selected = params.get('profile')
  const [, redraw] = useState(0)
  const filters = new URLSearchParams(params)
  filters.delete('profile')
  if (server) filters.set('serverId', server.id)
  const query = useData<{ items: Profile[]; total: number }>(
    'directory/' + (people ? 'accounts' : kind) + '?' + filters,
    20000,
  )
  const update = (key: string, value?: string) => {
    if (key !== 'profile') {
      params.delete('page')
      params.delete('profile')
    }
    if (value) params.set(key, value)
    else params.delete(key)
    const path = server ? location.pathname : location.hash.split('?')[0]
    history.replaceState(null, '', path + (params.size ? '?' + params : ''))
    redraw((v) => v + 1)
  }
  const profile = query.data?.items.find((p) => p.key === selected)
  const title = players ? t('玩家档案', 'Player profiles') : t('社交账号', 'Social accounts')
  const label = (sid: string) => servers.data?.find((s) => s.id === sid)?.name || sid
  const options = (yes: string, no: string) => [
    { value: 'true', label: yes },
    { value: 'false', label: no },
  ]
  const identity = (p: Profile) => (
    <div className="profile-identity">
      <div className="row">
        <b>{p.name || p.identity.replace(/^name:/, '')}</b>
        {p.platform && <Tag>{p.platform}</Tag>}
        {p.key.startsWith('unknown/') && <Tag color="warning">{t('待核实', 'Unverified')}</Tag>}
      </div>
      {p.identity !== p.name && <small>{p.identity}</small>}
    </div>
  )
  const status = (p: Profile, s: string) =>
    p.online[s] === undefined
      ? t('未上报', 'Unknown')
      : p.online[s]
        ? t('在线', 'Online')
        : t('离线', 'Offline')
  const bindingLink = (b: Binding) => serverHref(b.serverId, 'bindings') + '?focus=' + id(b.id)
  const target = (b: Binding) =>
    players
      ? [b.platformType, b.displayName, b.accountId].filter(Boolean).join(' · ')
      : b.playerName || b.playerUuid.replace(/^name:/, '')
  const unbound = <span className="muted">{t('未绑定', 'Unbound')}</span>
  return (
    <>
      <div className="between">
        <h2>{title}</h2>
        <Button onClick={query.reload}>{t('刷新', 'Refresh')}</Button>
      </div>
      <div className="fields">
        <Input
          allowClear
          placeholder={t('搜索名称、账号或 UUID', 'Name, account or UUID')}
          value={params.get('q') || ''}
          onChange={(e) => update('q', e.target.value)}
        />
        {!server && (
          <Select
            allowClear
            placeholder={t('全部服务器', 'All servers')}
            value={params.get('serverId') || undefined}
            options={servers.data?.map((s) => ({ label: s.name, value: s.id }))}
            onChange={(v) => update('serverId', v)}
          />
        )}
        {players && (
          <Select
            allowClear
            placeholder={t('在线状态', 'Status')}
            options={options(t('在线', 'Online'), t('离线', 'Offline'))}
            value={params.get('online') || undefined}
            onChange={(v) => update('online', v)}
          />
        )}

        <Select
          allowClear
          placeholder={t('绑定状态', 'Binding')}
          options={options(t('已绑定', 'Bound'), t('未绑定', 'Unbound'))}
          value={params.get('bound') || undefined}
          onChange={(v) => update('bound', v)}
        />
      </div>
      <Load query={query}>
        {(v) => (
          <>
            {!v.items.length && <Blank />}
            {!!v.items.length && (
              <div className="directory-scroll">
                <table className="directory-table" aria-label={title}>
                  <thead>
                    <tr>
                      <th>
                        {players ? t('玩家 / UUID', 'Player / UUID') : t('账号 / 平台', 'Account / Platform')}
                      </th>
                      <th>{t('关联服务器', 'Servers')}</th>
                      <th>
                        {t('绑定关系', 'Bindings')} ·{' '}
                        {players ? t('社交账号', 'Account') : t('玩家', 'Player')}
                      </th>
                      <th>{t('绑定时间', 'Bound at')}</th>
                      <th>{t('操作', 'Actions')}</th>
                    </tr>
                  </thead>
                  {v.items.map((p) => {
                    const rows = profileRows(p)
                    return (
                      <tbody key={p.key}>
                        {rows.map(({ serverId: s, binding: b }, i) => (
                          <tr key={b?.id || s}>
                            {i === 0 && <td rowSpan={rows.length}>{identity(p)}</td>}
                            <td>
                              <div className="profile-server">
                                {s ? label(s) : '—'}
                                {players && s && (
                                  <small className={p.online[s] ? 'is-online' : ''}>{status(p, s)}</small>
                                )}
                              </div>
                            </td>
                            <td>
                              {b ? (
                                <a className="binding-field" href={bindingLink(b)}>
                                  {target(b)}
                                </a>
                              ) : (
                                unbound
                              )}
                            </td>
                            <td>
                              <small>{date(b?.boundAt)}</small>
                            </td>
                            {i === 0 && (
                              <td rowSpan={rows.length} className="profile-actions">
                                <Button type="link" onClick={() => update('profile', p.key)}>
                                  {t('详情', 'Details')}
                                </Button>
                              </td>
                            )}
                          </tr>
                        ))}
                      </tbody>
                    )
                  })}
                </table>
              </div>
            )}
            <Pagination
              hideOnSinglePage
              current={Number(params.get('page')) || 1}
              total={v.total}
              showSizeChanger={false}
              pageSize={20}
              onChange={(p) => update('page', String(p))}
            />
          </>
        )}
      </Load>
      {profile && (
        <Drawer
          open
          size={580}
          onClose={() => update('profile')}
          title={players ? t('玩家详情', 'Player details') : t('账号详情', 'Account details')}
        >
          <div className="profile-detail">
            {identity(profile)}
            <section>
              <h3>
                {t('绑定关系', 'Bindings')} <small>{profile.bindings?.length || 0}</small>
              </h3>
              {profile.bindings?.length
                ? profile.bindings.map((b) => (
                    <div className="binding-field" key={b.id}>
                      <span>{label(b.serverId)}</span>
                      <div>
                        {target(b)}
                        <small>
                          {!players && b.playerName ? b.playerUuid + ' · ' : ''}
                          {date(b.boundAt)}
                        </small>
                      </div>
                      <a href={bindingLink(b)}>{t('前往管理', 'Manage')}</a>
                    </div>
                  ))
                : unbound}
            </section>
            {players && (
              <section>
                <h3>{t('服务器访问', 'Server access')}</h3>
                {Object.keys(profile.servers).map((s) => (
                  <div key={s} className="line">
                    <span>
                      {label(s)} · {status(profile, s)}
                    </span>
                    <a href={serverHref(s, 'lists') + '?player=' + id(profile.identity)}>
                      {t('访问控制', 'Access rules')}
                    </a>
                  </div>
                ))}
              </section>
            )}
            <section>
              <h3>{t('最近活动', 'Latest activity')}</h3>
              {profile.visits?.length ? (
                profile.visits.map((v, i) => (
                  <div key={i} className="line">
                    {v.serverId ? (
                      <a href={serverHref(v.serverId, 'players') + '?q=' + id(profile.identity)}>
                        {label(v.serverId)} · {v.name}
                      </a>
                    ) : v.peerType === 'private' ? (
                      v.peerId
                    ) : (
                      <a href={'/#/groups/' + [v.adapterId, v.peerType, v.peerId].map(id).join('/')}>
                        {v.peerType} · {v.peerId}
                      </a>
                    )}
                    <small>{date(v.seen)}</small>
                  </div>
                ))
              ) : (
                <p>{t('暂无活动', 'No activity')}</p>
              )}
            </section>
            <section>
              <h3>{t('操作历史', 'History')}</h3>
              {profile.history?.length ? (
                profile.history.map((h, i) => (
                  <div className="line" key={i}>
                    <div>
                      {label(h.serverId)} · {h.action}
                      {h.detail && <p>{h.detail}</p>}
                    </div>
                    <small>{date(h.occurredAt)}</small>
                  </div>
                ))
              ) : (
                <p>{t('暂无操作记录', 'No history')}</p>
              )}
            </section>
          </div>
        </Drawer>
      )}
    </>
  )
}
