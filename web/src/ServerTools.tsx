import {
  CloseOutlined,
  TeamOutlined,
  CodeOutlined,
  RocketOutlined,
  SaveOutlined,
  UndoOutlined,
  AppstoreOutlined,
  DeleteOutlined,
  EditOutlined,
  MessageOutlined,
  PictureOutlined,
  PlayCircleOutlined,
  PlusOutlined,
  SearchOutlined,
  UnorderedListOutlined,
} from '@ant-design/icons'
import { hasPapi } from './replyText'
import { BindingForm } from './Policy'
import { serverHref } from './serverRoutes'
import { Studio, DecisionView, type Decision, type EditorMode } from './Studio'
import { useCallback, useEffect, useRef, useState } from 'react'
import { Button, Input, Modal, Select, Switch, Tag, Segmented } from 'antd'
import { api, Blank, Confirm, date, id, Load, Panel, pretty, useAction, useData, useText, type Server } from './common'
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
      <Modal open={open} width={740} title={t('审计记录', 'Audit history')} footer={null} onCancel={() => show(false)}>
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
  const scrollToBinding = useCallback((el: HTMLDivElement | null) => el?.scrollIntoView?.({ block: 'center' }), [])
  const focus = new URLSearchParams(location.search).get('focus')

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
                  (
                    await api<{ code: string }>(path + '/challenges', 'POST', {
                      playerUuid: uuid.trim(),
                    })
                  ).code,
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
              await api(path + '/confirm', 'POST', {
                code,
                platformType: platform,
                accountId: account,
              })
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
                    ref={v.id === focus ? scrollToBinding : undefined}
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
      v.relayIds?.length ? t('将中断消息连接 ', 'Relays affected: ') + v.relayIds.join(', ') : '',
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
                    <a href={'/#/groups/' + [v.adapterId, v.peerType, v.peerId].map(id).join('/')}>
                      {t('群聊详情', 'Chat details')}
                    </a>
                  )}
                  {v.linked && (
                    <Confirm
                      label={t('解除关联', 'Unlink')}
                      question={[impact(v), t('确认解除关联？', 'Unlink this conversation?')].filter(Boolean).join(' ')}
                      action={() => save({ ...v, linked: false })}
                    />
                  )}
                  <Button
                    onClick={() =>
                      set({
                        ...v,
                        linked: true,
                        enabled: v.linked ? v.enabled : true,
                      })
                    }
                  >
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
      okButtonProps={{
        disabled: !group || !content.trim() || !senderId.trim(),
      }}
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
        <Input value={senderId} placeholder={t('发送者 ID', 'Sender ID')} onChange={(e) => set(e.target.value)} />
        <Input value={content} placeholder={t('输入测试消息', 'Test message')} onChange={(e) => edit(e.target.value)} />
        {result && <DecisionView decision={result} />}
      </div>
    </Modal>
  )
}
function commandSummary(record: { detail: string }) {
  try {
    const c = JSON.parse(record.detail)
    const image = c.action?.type === 'image-template'
    const game = c.action?.type === 'minecraft'
    const reply = game ? c.action.command : image ? c.action.itemKey : c.reply
    return {
      trigger: String(c.prefix || '') + String(c.keyword || ''),
      aliases: Array.isArray(c.aliases) ? c.aliases.join(' ') : '',
      reply: typeof reply === 'string' ? reply : '',
      image,
      game,
      papi: c.action?.type === 'papi',
    }
  } catch {
    return { trigger: '', aliases: '', reply: '', image: false }
  }
}

export function Commands({ base, serverName }: Props & { serverName?: string }) {
  const t = useText(),
    path = base + 'commands',
    rows = useData<Server[]>(path)
  const [target, choose] = useState(''),
    [draft, set] = useState<Draft>(),
    { run, busy } = useAction(),
    [simulation, show] = useState<Server>()
  const editBase = target ? 'servers/' + id(target) + '/' : base
  const [search, filter] = useState('')
  const [layout, switchLayout] = useState('grid')
  const mode: EditorMode =
    draft && commandSummary(draft).game ? 'command' : draft && commandSummary(draft).papi ? 'papi' : 'text'
  const serverId = decodeURIComponent(base.split('/')[1])
  const card = useRef<HTMLDivElement>(null)
  const editing = !!draft
  useEffect(() => {
    if (editing) card.current?.scrollIntoView?.({ block: 'start' })
  }, [editing])
  const close = () => {
    set(undefined)
    choose('')
  }
  const create = () => {
    set({
      name: '',
      enabled: true,
      detail: pretty({
        keyword: '',
        match: 'exact',
        permission: 'all',
        reply: '',
        perMinute: 30,
      }),
    })
  }
  const save = () => {
    if (!draft || (mode === 'command' && !commandSummary(draft).reply.trim())) return
    run(
      async () => {
        const detail = JSON.parse(draft.detail)
        if (!draft.name.trim()) throw Error(t('请填写命令名称', 'Enter a command name'))
        if (target && !detail.conversations?.length)
          throw Error(t('请为副本选择目标会话', 'Choose target conversations for the copy'))
        await api(editBase + 'commands/validate', 'POST', {
          detail: draft.detail,
        })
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
        if (target) location.assign(serverHref(target, 'commands'))
        choose('')
        rows.reload()
      },
    )
  }
  const editor = draft && (
    <div className="stack command-editor-body" inert={busy}>
      <Studio
        mode={mode}
        key={editBase}
        base={editBase}

        draft={draft}
        change={set}
        copy={
          draft.id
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
        <Input.TextArea rows={12} value={draft.detail} onChange={(e) => set({ ...draft, detail: e.target.value })} />
      </details>
    </div>
  )
  const kind = mode === 'command' ? t('指令', 'Command') : mode === 'papi' ? 'PAPI' : t('文本', 'Text')
  const enabled = draft && (
    <label className="command-enabled">
      <Switch size="small" disabled={busy} checked={draft.enabled} onChange={(enabled) => set({ ...draft, enabled })} />{' '}
      {t('启用', 'Enabled')}
    </label>
  )
  const name = draft && (
    <Input
      aria-label={t('名称', 'Name')}
      placeholder={t('新命令', 'New command')}
      variant="borderless"
      disabled={busy}
      value={draft.name}
      onChange={(e) => set({ ...draft, name: e.target.value })}
    />
  )
  return (
    <Panel
      className="command-page"
      title={
        <>
          {t('命令管理', 'Command management')}
          <small>
            {t('全部命令', 'Total commands')} · {rows.data?.length ?? '—'}
          </small>
        </>
      }
      extra={
        <div className="row">
          <Button
            icon={<TeamOutlined />}
            href={serverHref(target || serverId, 'roles')}
            target={draft ? '_blank' : undefined}
            rel="noopener"
          >
            {t('角色管理', 'Roles')}
          </Button>
          <Segmented
            value={layout}
            onChange={switchLayout}
            options={[
              {
                value: 'grid',
                icon: <AppstoreOutlined aria-label={t('卡片', 'Grid')} />,
              },
              {
                value: 'list',
                icon: <UnorderedListOutlined aria-label={t('列表', 'List')} />,
              },
            ]}
          />
          <Audit path={path + '/audit'} />
        </div>
      }
    >
      <div ref={card} className="command-toolbar">
        <Input
          variant="filled"
          allowClear
          prefix={<SearchOutlined />}
          value={search}
          placeholder={t('搜索名称、关键词或别名', 'Search name, keyword or alias')}
          onChange={(e) => filter(e.target.value)}
        />
        <Button disabled={!draft || busy} icon={<UndoOutlined />} onClick={close}>
          {t('撤销', 'Discard')}
        </Button>
        <Button
          aria-label={t('保存', 'Save')}
          type="primary"
          icon={<SaveOutlined />}
          loading={busy}
          disabled={!draft || (mode === 'command' && !commandSummary(draft).reply.trim())}
          onClick={save}
        >
          {t('保存', 'Save')}
        </Button>
        <Button type="primary" icon={<PlusOutlined />} disabled={!!draft} onClick={create}>
          {t('新建命令', 'New command')}
        </Button>
      </div>
      {draft && (
        <section className={'command-draft ' + mode}>
          <div className="command-stripe">
            {mode === 'command' ? <RocketOutlined /> : mode === 'papi' ? <CodeOutlined /> : <MessageOutlined />}
            {name}
            {enabled}
            <span className="command-kind">{kind}</span>
            <Button
              type="text"
              title={t('放弃草稿', 'Discard draft')}
              aria-label={t('放弃草稿', 'Discard draft')}
              disabled={busy}
              icon={<CloseOutlined />}
              onClick={close}
            />
          </div>
          {editor}
        </section>
      )}
      <UnassignedCommands key={base} base={base} serverName={serverName} refresh={rows.reload} />
      <Load query={rows}>
        {(list) => {
          if (draft && (!list?.length || list.every((v) => v.id === draft.id))) return null
          if (!list?.length) return <Blank text={t('当前服务器还没有命令', 'No commands on this server')} />
          const records = list
            .filter((v) => v.id !== draft?.id)
            .map((v) => ({ v, ...commandSummary(v) }))
            .filter(({ v, trigger, aliases }) =>
              [v.name, trigger, aliases].join(' ').toLowerCase().includes(search.trim().toLowerCase()),
            )
          return records.length ? (
            <div className={'command-cards ' + layout}>
              {records.map(({ v, image, papi, trigger, reply }) => (
                <div className={'line command-card' + (image ? ' is-image' : '')} key={v.id}>
                  <div className="command-name">
                    {image ? <PictureOutlined /> : <MessageOutlined />}
                    <strong title={v.id}>{v.name}</strong>
                    <Tag color={v.enabled ? 'success' : 'default'}>
                      {v.enabled ? t('启用', 'Enabled') : t('停用', 'Disabled')}
                    </Tag>
                  </div>
                  <div className="command-snippet">
                    <code>{trigger}</code>
                    <span>{reply}</span>
                    {papi ? (
                      <Tag color="orange">PAPI</Tag>
                    ) : (
                      !image && hasPapi(reply) && <Tag color="orange">{t('PAPI 原文', 'Literal PAPI')}</Tag>
                    )}
                  </div>
                  <div className="row">
                    <Button type="text" icon={<PlayCircleOutlined />} onClick={() => show(v)}>
                      {t('模拟', 'Simulate')}
                    </Button>
                    <Button
                      disabled={!!draft}
                      type="text"
                      icon={<EditOutlined />}
                      onClick={() => {
                        set({ ...v, detail: migrationDraft(v.detail) })
                      }}
                    >
                      {t('编辑', 'Edit')}
                    </Button>
                    <Confirm
                      disabled={!!draft}
                      icon={<DeleteOutlined />}
                      label={t('删除', 'Delete')}
                      question={t('永久删除 ', 'Permanently delete ') + v.name + '?'}
                      action={async () => {
                        await api(path + '/' + id(v.id), 'DELETE')
                        rows.reload()
                      }}
                    />
                  </div>
                </div>
              ))}
            </div>
          ) : (
            <Blank text={t('没有匹配的命令', 'No matching commands')} />
          )
        }}
      </Load>
      {simulation && <Simulation base={base} command={simulation} close={() => show(undefined)} />}
    </Panel>
  )
}

type LegacyCommand = {
  id: string
  name: string
  detail: string
  reason?: string
}

function migrationDraft(raw: string) {
  try {
    return pretty(JSON.parse(raw))
  } catch {
    // Keep malformed definitions available for manual repair.
  }
  return raw
}

function UnassignedCommands({ base, serverName, refresh }: Props & { serverName?: string; refresh: () => void }) {
  const t = useText()
  const serverId = decodeURIComponent(base.split('/')[1])
  const [offset, page] = useState(0)
  const rows = useData<LegacyCommand[]>(`commands/unassigned?serverId=${id(serverId)}&limit=21&offset=${offset}`)
  const { run, busy } = useAction()
  const [selected, select] = useState<LegacyCommand>()
  const [detail, edit] = useState('')
  function reload() {
    if (offset && rows.data?.length === 1) page(offset - 20)
    else rows.reload()
    refresh()
  }
  return (
    <>
      <Load query={rows}>
        {(items) =>
          items.length || offset ? (
            <Panel title={t('待迁移的旧全局命令', 'Unassigned legacy commands')}>
              {items.slice(0, 20).map((item) => (
                <div className="line" key={item.id}>
                  <div>
                    {item.name}
                    {item.reason && (
                      <div>
                        <small>{item.reason}</small>
                      </div>
                    )}
                  </div>
                  <div className="row">
                    <Button
                      disabled={busy}
                      onClick={() => {
                        select(item)
                        edit(item.reason ? migrationDraft(item.detail) : item.detail)
                      }}
                    >
                      {t('查看并迁入', 'Review and assign')}
                    </Button>
                    <Confirm
                      label={t('放弃迁移', 'Discard')}
                      disabled={busy}
                      question={
                        t(
                          '从所有服务器的待迁移列表移除这条旧定义？',
                          'Remove this legacy definition from all migration lists?',
                        ) +
                        ' ' +
                        item.name
                      }
                      action={async () => {
                        await api('commands/unassigned/' + id(item.id), 'DELETE', { confirm: true })
                        reload()
                      }}
                    />
                  </div>
                </div>
              ))}
              {offset > 0 && <Button onClick={() => page(offset - 20)}>{t('上一页', 'Previous')}</Button>}
              {items.length > 20 && <Button onClick={() => page(offset + 20)}>{t('下一页', 'Next')}</Button>}
            </Panel>
          ) : null
        }
      </Load>
      {selected && (
        <Modal
          open
          title={selected.name}
          confirmLoading={busy}
          onCancel={() => !busy && select(undefined)}
          okText={t('确认迁入并停用', 'Assign disabled')}
          onOk={() =>
            run(
              async () => {
                try {
                  await api('commands/unassigned/' + id(selected.id) + '/assign', 'POST', {
                    serverId,
                    detail,
                  })
                } finally {
                  reload()
                }
              },
              () => select(undefined),
            )
          }
        >
          <p>
            {t('目标服务器', 'Target server')} · {serverName || serverId} ({serverId})
          </p>
          {selected.reason && <p>{selected.reason}</p>}
          <label>
            {t('原始配置（可复制）', 'Original configuration')}
            <Input.TextArea readOnly rows={4} value={selected.detail} onFocus={(e) => e.target.select()} />
          </label>
          <Button
            disabled={busy || !navigator.clipboard}
            onClick={() => run(() => navigator.clipboard.writeText(selected.detail))}
          >
            {t('复制原配置', 'Copy original')}
          </Button>
          <p>
            {t(
              '请核对匹配方式、权限和频率限制。迁入后需手动启用。',
              'Check matching, permissions and rate limits. Enable manually after migration.',
            )}
          </p>
          <label>
            {t('迁入配置', 'Configuration to assign')}
            <Input.TextArea disabled={busy} rows={10} value={detail} onChange={(e) => edit(e.target.value)} />
          </label>
        </Modal>
      )}
    </>
  )
}
