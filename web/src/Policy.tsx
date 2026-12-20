import { useEffect, useState } from 'react'
import { Button, Input, InputNumber, Switch, Alert, Select, Tag, App } from 'antd'
import { api, Confirm, Load, Panel, useAction, useData, useText, date } from './common'

const defaults = {
  requireBinding: false,
  maxPlayersPerAccount: 2,
  lifetimeSeconds: 300,
  maxAttempts: 5,
  kickMessage: '',
  success: '',
  expired: '',
  conflict: '',
  limit: '',
}
type Policy = typeof defaults
function useDirty(dirty: boolean) {
  const t = useText()
  useEffect(() => {
    if (!dirty) return
    const before = (e: BeforeUnloadEvent) => {
      e.preventDefault()
      e.returnValue = true
    }
    const current = location.href
    const change = (e: HashChangeEvent) => {
      if (!window.confirm(t('放弃未保存的修改？', 'Discard unsaved changes?'))) {
        e.stopImmediatePropagation()
        history.replaceState(null, '', current)
      }
    }
    window.addEventListener('beforeunload', before)
    window.addEventListener('hashchange', change, true)
    return () => {
      window.removeEventListener('beforeunload', before)
      window.removeEventListener('hashchange', change, true)
    }
  }, [dirty, t])
}
export function BindingForm({ path }: { path: string }) {
  const t = useText(),
    q = useData<Policy>(path),
    [draft, set] = useState<Policy>(),
    { run, busy } = useAction(),
    { message } = App.useApp()
  const p = draft || q.data || defaults
  const update = (v: Partial<Policy>) => set({ ...p, ...v })
  useDirty(!!draft)
  const fields = [
    ['kickMessage', t('拒绝进服', 'Join rejected'), t('请先绑定账号：在群内发送 绑定 #code', 'Send 绑定 #code in the group to link your account.')],
    ['success', t('绑定成功', 'Success'), t('绑定成功。', 'Account linked.')],
    ['expired', t('验证码失效', 'Expired'), ''],
    ['conflict', t('身份冲突', 'Conflict'), ''],
    ['limit', t('达到上限', 'Limit reached'), ''],
  ] as const
  return (
    <Panel
      title={t('绑定策略', 'Binding policy')}
      extra={<Tag color="geekblue">{t('游戏验证码 · 群聊确认', 'Game code · Chat confirmation')}</Tag>}
    >
      <Load query={q}>
        {() => (
          <div className="stack">
            <div className="fields">
              <label>
                {t('进服要求', 'Joining')}
                <Select
                  disabled={busy}
                  value={p.requireBinding ? 'yes' : 'no'}
                  options={[
                    { value: 'yes', label: t('必须绑定', 'Binding required') },
                    { value: 'no', label: t('自由进入', 'Open') },
                  ]}
                  onChange={(v) => update({ requireBinding: v === 'yes' })}
                />
              </label>
              <label>
                {t('每个账号最多绑定玩家数', 'Players per account')}
                <InputNumber
                  disabled={busy}
                  min={1}
                  max={32}
                  precision={0}
                  value={p.maxPlayersPerAccount}
                  onChange={(v) => update({ maxPlayersPerAccount: v || 2 })}
                />
              </label>
              <label>
                {t('有效期（分钟）', 'Lifetime (minutes)')}
                <InputNumber
                  disabled={busy}
                  min={1}
                  max={30}
                  precision={0}
                  value={p.lifetimeSeconds / 60}
                  onChange={(v) => update({ lifetimeSeconds: 60 * (v || 5) })}
                />
              </label>
              <label>
                {t('最大验证次数', 'Attempts')}
                <InputNumber
                  disabled={busy}
                  min={1}
                  max={10}
                  precision={0}
                  value={p.maxAttempts}
                  onChange={(v) => update({ maxAttempts: v || 5 })}
                />
              </label>
            </div>
            <details>
              <summary>{t('提示消息与预览', 'Messages and preview')}</summary>
              {fields.map(([key, label, placeholder]) => (
                <div className="stack" key={key}>
                  <label>
                    {label}
                    <Input
                      disabled={busy}
                      maxLength={500}
                      placeholder={placeholder || t('留空使用默认提示', 'Use default message')}
                      value={p[key]}
                      onChange={(e) => update({ [key]: e.target.value })}
                    />
                  </label>
                  {key === 'kickMessage' && (
                    <div className="row">
                      {['#code', '#time'].map((v) => (
                        <Button
                          disabled={busy}
                          size="small"
                          key={v}
                          onClick={() => update({ kickMessage: p.kickMessage + v })}
                        >
                          {v}
                        </Button>
                      ))}
                    </div>
                  )}
                  <small>
                    {t('预览', 'Preview')} ·{' '}
                    {(p[key] || placeholder || t('绑定失败：验证码无效、已过期或账号冲突。', 'Link failed. Invalid or expired code, or account conflict.'))
                      .replaceAll('#code', 'ABCD')
                      .replaceAll('#time', p.lifetimeSeconds / 60 + 'm')}
                    {key === 'kickMessage' && p[key] && !p[key].includes('#code')
                      ? t('（群内发送：绑定 ABCD）', '(Send 绑定 ABCD in the group)')
                      : ''}
                  </small>
                </div>
              ))}
            </details>
            <div className="row">
              <Button
                type="primary"
                disabled={!draft}
                loading={busy}
                onClick={() =>
                  run(async () => {
                    const saved = await api<Policy>(path, 'PUT', p)
                    q.setData(saved)
                    q.reload()
                    set(undefined)
                    void message.success(t('已保存', 'Saved'))
                  })
                }
              >
                {t('保存', 'Save')}
              </Button>
              <Button disabled={busy} onClick={() => set(defaults)}>{t('恢复默认值', 'Defaults')}</Button>
              {draft && <Button disabled={busy} onClick={() => set(undefined)}>{t('撤销修改', 'Discard changes')}</Button>}
            </div>
          </div>
        )}
      </Load>
    </Panel>
  )
}
type Entry = { identity: string; allow: boolean; reason: string; expiresAt: string | null }
type AccessPolicy = { whitelist: boolean; entries: Entry[] | null }
export function Access({ base }: { base: string }) {
  const t = useText(),
    { message } = App.useApp(),
    path = base + 'access',
    q = useData<{ policy: AccessPolicy; audit: { at: string; detail: AccessPolicy }[] }>(path)
  const [draft, set] = useState<AccessPolicy>(),
    [identity, type] = useState(new URLSearchParams(location.hash.split('?')[1]).get('player') || ''),
    [allow, toggle] = useState(false),
    [reason, edit] = useState(''),
    [until, setUntil] = useState('')
  const p = draft || q.data?.policy || { whitelist: false, entries: [] },
    rows = p.entries || []
  useDirty(!!draft)
  return (
    <Panel title={t('本服访问控制', 'Server access')}>
      <Load query={q}>
        {(v) => (
          <div className="stack">
            <label>
              <Switch checked={p.whitelist} onChange={(whitelist) => set({ ...p, whitelist })} />{' '}
              {t('仅允许白名单玩家进入', 'Only allow listed players')}
            </label>
            <Alert
              type={p.whitelist ? 'warning' : 'info'}
              title={t(
                '黑名单始终优先。白名单开启后，未列入的玩家将无法进入。',
                'Deny entries take priority. An active allowlist blocks all unlisted players.',
              )}
            />
            <div className="fields">
              <Input
                placeholder={t('UUID 或玩家名', 'UUID or player name')}
                value={identity}
                onChange={(e) => type(e.target.value)}
              />
              <Select
                value={allow ? 'allow' : 'deny'}
                onChange={(v) => toggle(v === 'allow')}
                options={[
                  { label: t('黑名单', 'Deny'), value: 'deny' },
                  { label: t('白名单', 'Allow'), value: 'allow' },
                ]}
              />
              <Input
                placeholder={t('原因', 'Reason')}
                value={reason}
                onChange={(e) => edit(e.target.value)}
              />
              <label>
                {t('到期时间（可选）', 'Expiry (optional)')}
                <Input type="datetime-local" value={until} onChange={(e) => setUntil(e.target.value)} />
              </label>
              <Button
                disabled={!identity.trim()}
                onClick={() => {
                  const value = identity.trim().toLowerCase()
                  const key = /^[a-z0-9_]{1,16}$/.test(value) ? 'name:' + value : value
                  set({
                    ...p,
                    entries: [
                      ...rows.filter((r) => r.identity !== key),
                      {
                        identity: key,
                        allow,
                        reason,
                        expiresAt: until ? new Date(until).toISOString() : null,
                      },
                    ],
                  })
                  type('')
                  edit('')
                  setUntil('')
                }}
              >
                {t('添加或替换', 'Add or replace')}
              </Button>
            </div>
            {rows.map((r) => (
              <div className="line" key={r.identity}>
                <div>
                  <Tag color={r.allow ? 'green' : 'red'}>
                    {r.allow ? t('允许', 'Allow') : t('拒绝', 'Deny')}
                  </Tag>
                  {r.identity} · {r.reason} · {r.expiresAt ? date(r.expiresAt) : t('永久', 'Permanent')}
                </div>
                <Button onClick={() => set({ ...p, entries: rows.filter((x) => x !== r) })}>
                  {t('移除', 'Remove')}
                </Button>
              </div>
            ))}
            <Confirm
              disabled={!draft}
              label={t('应用访问控制', 'Apply access rules')}
              question={t(
                '保存后会立即请求插件踢出新加入黑名单的在线玩家，其他规则在下次进服时检查。确认应用？',
                'Request immediate removal of online players newly banned on this server? Other rules apply on join.',
              )}
              action={async () => {
                const { enforcement: r } = await api<{
                  enforcement: { state: string; acknowledged: number; failed: number }
                }>(path, 'PUT', p)
                if (r.state === 'offline')
                  void message.warning(
                    t(
                      '名单已保存。Bridge 离线，无法检查在线玩家。',
                      'Rules saved. Bridge offline, unable to check online players.',
                    ),
                  )
                else if (r.state === 'failed')
                  void message.warning(
                    t(
                      '名单已保存，在线检查或踢出请求未全部确认。已收到的回执数为 ',
                      'Rules saved. Live check or removal incomplete. Acknowledged: ',
                    ) + r.acknowledged,
                    8,
                  )
                else if (r.state === 'acknowledged')
                  void message.success(
                    t(
                      '名单已保存，插件已接收的踢出请求数为 ',
                      'Rules saved. Removal requests acknowledged: ',
                    ) + r.acknowledged,
                  )
                else if (r.state === 'no_match')
                  void message.info(
                    t('名单已保存，未匹配到需要踢出的在线玩家。', 'Rules saved. No matching players online.'),
                  )
                else void message.success(t('访问控制已保存', 'Access rules saved'))
                set(undefined)
                q.reload()
              }}
            />
            <details>
              <summary>{t('变更历史', 'Change history')}</summary>
              {v.audit.map((h, i) => (
                <div key={i}>
                  {date(h.at)} ·{' '}
                  {h.detail.whitelist ? t('白名单开启', 'Allowlist on') : t('白名单关闭', 'Allowlist off')}
                  <p>
                    {h.detail.entries
                      ?.map((r) => (r.allow ? '+' : '−') + r.identity + ' ' + r.reason)
                      .join(' / ')}
                  </p>
                </div>
              ))}
            </details>
          </div>
        )}
      </Load>
    </Panel>
  )
}
