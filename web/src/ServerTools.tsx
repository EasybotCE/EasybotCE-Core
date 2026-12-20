import { BindingForm } from './Policy'
import { Studio, DecisionView, type Decision } from './Studio'
import { useState } from 'react'
import { Button, Input, Modal, Select, Switch, Tag } from 'antd'
import {
  api,
  Blank,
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
} from './common'
type Props = { base: string }
type Binding = {
  id: string
  playerUuid: string
  playerName?: string
  platformType: string
  accountId: string
  boundAt: string
}
type Link = {
  adapterId: string
  peerType: string
  peerId: string
  name: string
  enabled: boolean
  linked: boolean
  commandsEnabled: boolean
  allowedCommands: string[]
  cleanupReferenced?: boolean
  relayIds?: string[]
}
function Audit({ path }: { path: string }) {
  const t = useText(),
    [open, show] = useState(false)
  const data = useData<
    {
      action?: string
      occurredAt?: string
      platformType?: string
      accountId?: string
      playerUuid?: string
      detail?: string
      state?: string
      reason?: string
      senderId?: string
      peerId?: string
      adapterId?: string
      commandId?: string
      updatedAt?: string
      durationMs?: number
    }[]
  >(open ? path : '')
  return (
    <>
      <Button onClick={() => show(true)}>{t('审计', 'Audit')}</Button>
      <Modal
        open={open}
        width={740}
        title={t('审计记录', 'Audit history')}
        footer={null}
        onCancel={() => show(false)}
      >
        <Load query={data}>
          {(v) =>
            v?.length ? (
              v.map((row, i) => (
                <div className="line" key={i}>
                  <div>
                    {row.action ? (
                      <>
                        <Tag>
                          {row.action === 'bind'
                            ? t('绑定', 'Bind')
                            : row.action === 'unbind'
                              ? t('解绑', 'Unbind')
                              : row.action}
                        </Tag>
                        {row.platformType} · {row.accountId} ↔ {row.playerUuid}
                        {row.detail && <p>{row.detail}</p>}
                      </>
                    ) : (
                      <>
                        <Tag>{row.state}</Tag>
                        {row.reason} · {row.durationMs} ms
                        <p>
                          {row.adapterId} / {row.peerId} · {row.senderId}
                        </p>
                        <small>
                          {t('命令', 'Command')} · {row.commandId}
                        </small>
                      </>
                    )}
                  </div>
                  <small>{date(row.occurredAt || row.updatedAt)}</small>
                </div>
              ))
            ) : (
              <Blank />
            )
          }
        </Load>
      </Modal>
    </>
  )
}
export function Bindings({ base }: Props) {
  const t = useText(),
    path = base + 'bindings',
    list = useData<Binding[]>(path)
  const focus = new URLSearchParams(location.hash.split('?')[1]).get('focus')

  const [uuid, set] = useState(''),
    [code, show] = useState(''),
    [account, edit] = useState(''),
    [platform, choose] = useState('qq'),
    { run, busy } = useAction()
  return (
    <>
      <BindingForm path={path + '/settings'} />
      <Panel title={t('玩家绑定', 'Player bindings')} extra={<Audit path={path + '/audit'} />}>
        <div className="fields">
          <Input placeholder="Player UUID" value={uuid} onChange={(e) => set(e.target.value)} />
          <Button
            loading={busy}
            disabled={!uuid.trim()}
            onClick={() =>
              run(async () =>
                show(
                  (await api<{ code: string }>(path + '/challenges', 'POST', { playerUuid: uuid.trim() }))
                    .code,
                ),
              )
            }
          >
            {t('生成绑定码', 'Generate code')}
          </Button>
        </div>
        <div className="fields">
          <Input placeholder={t('绑定码', 'Code')} value={code} onChange={(e) => show(e.target.value)} />
          <Select value={platform} options={['qq', 'qqbot'].map((value) => ({ value }))} onChange={choose} />
          <Input
            value={account}
            onChange={(e) => edit(e.target.value)}
            placeholder={t('平台账号 ID', 'Platform account ID')}
          />
          <Confirm
            disabled={!account.trim() || !code.trim()}
            danger={false}
            label={t('确认绑定', 'Bind')}
            question={t('将验证该绑定码并关联账号 ', 'Verify the code and link account ') + account + '?'}
            action={async () => {
              await api(path + '/confirm', 'POST', { code, platformType: platform, accountId: account })
              show('')
              edit('')
              list.reload()
            }}
          />
        </div>
        <Load query={list}>
          {(rows) =>
            rows?.length ? (
              [...rows]
                .sort((a, b) => Number(b.id === focus) - Number(a.id === focus))
                .map((v) => (
                  <div
                    key={v.id}
                    className={v.id === focus ? 'line highlighted' : 'line'}
                    ref={(el) => {
                      if (el && v.id === focus) el.scrollIntoView?.({ block: 'center' })
                    }}
                  >
                    <div>
                      {v.playerName || v.playerUuid} · {v.platformType} {v.accountId}
                      <br />
                      <small>{date(v.boundAt)}</small>
                    </div>
                    <Confirm
                      label={t('解绑', 'Unbind')}
                      question={t('解除此绑定？', 'Remove this binding?')}
                      action={async () => {
                        await api(path + '/' + id(v.id), 'DELETE')
                        list.reload()
                      }}
                    />
                  </div>
                ))
            ) : (
              <Blank />
            )
          }
        </Load>
      </Panel>
    </>
  )
}
export function Links({ base }: Props) {
  const t = useText(),
    list = useData<Link[]>(base + 'groups'),
    cmd = useData<Server[]>(base + 'commands'),
    accounts = useData<Server[]>('adapter/list')
  const [draft, set] = useState<Link>(),
    [account, choose] = useState<string>(),
    [peer, edit] = useState(''),
    { run, busy } = useAction()
  const impact = (v: Link) =>
    [
      v.relayIds?.length ? t('将中断互通规则 ', 'Relays affected: ') + v.relayIds.join(', ') : '',
      v.cleanupReferenced ? t('该群清理策略将暂停。', 'This group’s cleanup policy will be paused.') : '',
    ]
      .filter(Boolean)
      .join(' · ')
  const save = async (d: Link) => {
    await api(base + 'groups/' + [d.adapterId, d.peerType, d.peerId].map(id).join('/'), 'PUT', {
      linked: d.linked,
      enabled: d.enabled,
      commandsEnabled: d.commandsEnabled,
      allowedCommands: d.allowedCommands,
    })
    list.reload()
  }
  return (
    <Panel title={t('会话关联', 'Linked conversations')}>
      <div className="fields">
        <Select
          placeholder={t('适配器', 'Adapter')}
          value={account}
          onChange={choose}
          options={accounts.data?.map((a) => ({ label: a.name, value: a.id }))}
        />
        <Input
          placeholder={t('私聊账号 ID', 'Private account ID')}
          value={peer}
          onChange={(e) => edit(e.target.value)}
        />
        <Confirm
          danger={false}
          disabled={!account || !peer.trim()}
          label={t('关联私聊', 'Link private chat')}
          question={t('允许此私聊账号执行命令？', 'Allow commands from this private account?')}
          action={async () => {
            await api(base + 'private-accounts/' + id(account!) + '/' + id(peer.trim()), 'PUT', {
              enabled: true,
            })
            edit('')
            list.reload()
          }}
        />
      </div>
      <Load query={list}>
        {(rows) =>
          rows?.length ? (
            rows.map((v) => (
              <div className="line" key={[v.adapterId, v.peerType, v.peerId].join('/')}>
                <div>
                  {v.name || v.peerId} <Tag>{v.peerType}</Tag>
                  <br />
                  <small>
                    {accounts.data?.find((a) => a.id === v.adapterId)?.name || v.adapterId} · {v.peerId}
                  </small>
                </div>
                <div className="row">
                  {v.peerType !== 'private' && (
                    <a href={'#/groups/' + [v.adapterId, v.peerType, v.peerId].map(id).join('/')}>
                      {t('群聊详情', 'Chat details')}
                    </a>
                  )}
                  {v.linked && (
                    <Confirm
                      label={t('解除关联', 'Unlink')}
                      question={[impact(v), t('确认解除关联？', 'Unlink this conversation?')]
                        .filter(Boolean)
                        .join(' ')}
                      action={() => save({ ...v, linked: false })}
                    />
                  )}
                  <Button onClick={() => set({ ...v, linked: true, enabled: v.linked ? v.enabled : true })}>
                    {v.linked ? t('配置', 'Configure') : t('关联', 'Link')}
                  </Button>
                </div>
              </div>
            ))
          ) : (
            <Blank text={t('请先在群聊管理中发现会话', 'Discover conversations in Groups first')} />
          )
        }
      </Load>
      {draft && (
        <Modal
          open
          title={draft.name || draft.peerId}
          confirmLoading={busy}
          onOk={() =>
            run(
              () => save(draft),
              () => set(undefined),
            )
          }
          onCancel={() => set(undefined)}
        >
          <div className="stack">
            <label>
              <Switch checked={draft.enabled} onChange={(enabled) => set({ ...draft, enabled })} />{' '}
              {t('启用关联', 'Enable link')}
            </label>
            {!draft.enabled && <p>{impact(draft)}</p>}
            <label>
              <Switch
                checked={draft.commandsEnabled}
                onChange={(commandsEnabled) => set({ ...draft, commandsEnabled })}
              />{' '}
              {t('允许命令', 'Allow commands')}
            </label>
            <label>
              {t('允许的命令（留空允许全部）', 'Allowed commands (empty allows all)')}
              <Select
                mode="multiple"
                value={draft.allowedCommands || []}
                options={cmd.data?.map((v) => ({ label: v.name, value: v.id }))}
                onChange={(allowedCommands) => set({ ...draft, allowedCommands })}
              />
            </label>
          </div>
        </Modal>
      )}
    </Panel>
  )
}
type Draft = { id?: string; name: string; enabled: boolean; detail: string }
function Simulation({ base, command, close }: Props & { command: Server; close: () => void }) {
  const t = useText(),
    { run, busy } = useAction(),
    groups = useData<Link[]>(base + 'groups'),
    adapters = useData<Server[]>('adapter/list')
  const [content, edit] = useState(''),
    [senderId, set] = useState(''),
    [key, pick] = useState<string>(),
    [result, display] = useState<Decision>()
  const options = (groups.data || [])
    .filter((v) => v.linked)
    .map((v) => ({
      label: v.name + ' · ' + v.peerType + ' / ' + v.peerId + ' · ' + v.adapterId,
      value: JSON.stringify([v.adapterId, v.peerType, v.peerId]),
      peer: v,
    }))
  const group = options.find((v) => v.value === key)?.peer
  return (
    <Modal
      open
      title={command.name}
      okText={t('模拟', 'Simulate')}
      confirmLoading={busy}
      okButtonProps={{ disabled: !group || !content.trim() || !senderId.trim() }}
      onCancel={close}
      onOk={() =>
        run(async () => {
          const adapter = adapters.data?.find((a) => a.id === group?.adapterId)
          const event = {
            type: 'message',
            platform: adapter && JSON.parse(adapter.detail).adapterType === 'QQBot' ? 'qqbot' : 'qq',
            senderName: senderId,
            content,
            senderId,
            adapterId: group?.adapterId,
            messageType: group?.peerType,
            peerId: group?.peerId,
          }
          display(await api<Decision>(base + 'commands/' + id(command.id) + '/simulate', 'POST', event))
        })
      }
    >
      <div className="stack">
        <Load query={groups}>
          {() =>
            options.length ? (
              <Select
                placeholder={t('选择关联会话', 'Select a linked chat')}
                options={options}
                value={key}
                onChange={pick}
              />
            ) : (
              <Blank text={t('请先关联会话', 'Link a conversation first')} />
            )
          }
        </Load>
        <Input
          value={senderId}
          placeholder={t('发送者 ID', 'Sender ID')}
          onChange={(e) => set(e.target.value)}
        />
        <Input
          value={content}
          placeholder={t('输入测试消息', 'Test message')}
          onChange={(e) => edit(e.target.value)}
        />
        {result && <DecisionView decision={result} />}
      </div>
    </Modal>
  )
}
function Records({ base, identity = false }: Props & { identity?: boolean }) {
  const t = useText(),
    path = base + (identity ? 'records/command-identities' : 'commands'),
    rows = useData<Server[]>(path)
  const [target, choose] = useState(''),
    [draft, set] = useState<Draft>(),
    { run, busy } = useAction(),
    [simulation, show] = useState<Server>()
  const editBase = target ? 'servers/' + id(target) + '/' : base
  const title = identity ? t('命令身份', 'Identities') : t('文本命令', 'Commands')
  return (
    <Panel
      title={title}
      extra={
        <div className="row">
          {!identity && <Audit path={path + '/audit'} />}
          <Button
            type="primary"
            onClick={() =>
              set({
                name: '',
                enabled: true,
                detail: pretty(
                  identity
                    ? { rule: { type: 'bound' } }
                    : { keyword: '', match: 'exact', permission: 'all', reply: '', perMinute: 30 },
                ),
              })
            }
          >
            {t('新建', 'New')}
          </Button>
        </div>
      }
    >
      <Load query={rows}>
        {(list) =>
          list?.length ? (
            list.map((v) => (
              <div className="line" key={v.id}>
                <div>
                  {v.name} <Tag>{v.enabled ? t('启用', 'Enabled') : t('停用', 'Disabled')}</Tag>
                  <br />
                  <small>{v.id}</small>
                </div>
                <div className="row">
                  {!identity && (
                    <Button
                      onClick={() => {
                        show(v)
                      }}
                    >
                      {t('模拟', 'Simulate')}
                    </Button>
                  )}
                  <Button onClick={() => set({ ...v, detail: pretty(JSON.parse(v.detail)) })}>
                    {t('编辑', 'Edit')}
                  </Button>
                  <Confirm
                    label={t('删除', 'Delete')}
                    question={t('永久删除 ', 'Permanently delete ') + v.name + '?'}
                    action={async () => {
                      await api(path + '/' + id(v.id), 'DELETE')
                      rows.reload()
                    }}
                  />
                </div>
              </div>
            ))
          ) : (
            <Blank />
          )
        }
      </Load>
      {draft && (
        <Modal
          open
          title={title}
          width={810}
          className="command-editor-modal"
          mask={{ closable: false }}
          confirmLoading={busy}
          onCancel={() => {
            set(undefined)
            choose('')
          }}
          onOk={() =>
            run(
              async () => {
                const detail = JSON.parse(draft.detail)
                if (!identity) {
                  if (target && !detail.conversations?.length)
                    throw Error(t('请为副本选择目标会话', 'Choose target conversations for the copy'))
                  await api(editBase + 'commands/validate', 'POST', { detail: draft.detail })
                }
                return api(
                  (target ? editBase + 'commands' : path) + (draft.id ? '/' + id(draft.id) : ''),
                  draft.id ? 'PUT' : 'POST',
                  {
                    name: draft.name,
                    enabled: draft.enabled,
                    detail: JSON.stringify(detail),
                  },
                )
              },
              () => {
                set(undefined)
                if (target) location.hash = '/servers/' + id(target) + '/commands'
                choose('')
                rows.reload()
              },
            )
          }
        >
          <div className="stack command-editor-body">
            <label>
              {t('名称', 'Name')}
              <Input value={draft.name} onChange={(e) => set({ ...draft, name: e.target.value })} />
            </label>
            <label>
              <Switch checked={draft.enabled} onChange={(enabled) => set({ ...draft, enabled })} />{' '}
              {t('启用', 'Enabled')}
            </label>
            <Studio
              key={editBase}
              base={editBase}
              identity={identity}
              draft={draft}
              change={set}
              copy={
                !identity && draft.id
                  ? (sid, d) => {
                      choose(sid)
                      set(d)
                    }
                  : undefined
              }
              target={target}
            />
            <details>
              <summary>{t('高级配置', 'Advanced settings')} JSON</summary>
              <Input.TextArea
                rows={12}
                value={draft.detail}
                onChange={(e) => set({ ...draft, detail: e.target.value })}
              />
            </details>
          </div>
        </Modal>
      )}
      {simulation && <Simulation base={base} command={simulation} close={() => show(undefined)} />}
    </Panel>
  )
}
export function Commands(props: Props) {
  return (
    <>
      <UnassignedCommands base={props.base} />
      <Records {...props} />
      <Records {...props} identity />
    </>
  )
}

function UnassignedCommands({ base }: Props) {
  const t = useText()
  const rows = useData<{ id: string; name: string; detail: string }[]>('commands/unassigned')
  const { run, busy } = useAction()
  const serverId = base.split('/')[1]
  return (
    <Load query={rows}>
      {(items) => items.length ? (
        <Panel title={t('待迁移的旧全局命令', 'Unassigned legacy commands')}>
          <p>{t('选择迁入当前服务器。迁入后默认停用，并按当前命令规则校验。', 'Assign a legacy command to this server. It will remain disabled and be validated against current rules.')}</p>
          {items.map((item) => (
            <div className="line" key={item.id}>
              <span>{item.name}</span>
              <Button disabled={busy} onClick={() => run(
                () => api(`commands/unassigned/${id(item.id)}/assign`, 'POST', { serverId }),
                () => rows.reload(),
              )}>{t('迁入当前服务器', 'Assign to this server')}</Button>
            </div>
          ))}
        </Panel>
      ) : null}
    </Load>
  )
}
