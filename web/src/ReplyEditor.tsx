import { useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type RefObject } from 'react'
import { Button, ColorPicker, Empty, Input, Modal, Segmented, Tag, Tooltip } from 'antd'
import {
  AimOutlined,
  BoldOutlined,
  ClearOutlined,
  CodeOutlined,
  DownOutlined,
  EditOutlined,
  EyeOutlined,
  FontColorsOutlined,
  ItalicOutlined,
  RedoOutlined,
  SearchOutlined,
  StrikethroughOutlined,
  UnderlineOutlined,
  UndoOutlined,
} from '@ant-design/icons'
import { useText } from './common'
import MinecraftText, { palette } from './MinecraftText'
import {
  byteLength,
  completion,
  example,
  gradient,
  hasPapi,
  replyVariables,
  stripFormat,
  type Variable,
} from './replyText'

type EditorProps = {
  papi?: boolean
  value: string
  fallback: boolean
  change: (value: string) => void
}
type Selection = { start: number; end: number }
type Snapshot = Selection & { value: string }
type InputRef = RefObject<HTMLTextAreaElement | null>

function selection(el: HTMLTextAreaElement): Selection {
  return { start: el.selectionStart, end: el.selectionEnd }
}

function replace(value: string, range: Selection, insert: string): Snapshot {
  const end = range.start + insert.length
  return { value: value.slice(0, range.start) + insert + value.slice(range.end), start: end, end }
}

function ReplyInput({
  input,
  value,
  set,
  label,
  variables,
  onShortcut,
}: {
  input: InputRef
  value: string
  set: (next: Snapshot) => void
  label: string
  variables: Variable[]
  onShortcut?: (redo: boolean) => void
}) {
  const t = useText()
  const listId = useId()
  const [menu, show] = useState<ReturnType<typeof completion>>()
  const [active, highlight] = useState(0)
  const list = useRef<HTMLDivElement>(null)
  const composing = useRef(false)
  useLayoutEffect(() => {
    list.current?.children[active]?.scrollIntoView?.({ block: 'nearest' })
  }, [active, menu])
  function suggest(el: HTMLTextAreaElement) {
    highlight(0)
    show(
      !composing.current && el.selectionStart === el.selectionEnd
        ? completion(el.value, el.selectionStart, variables)
        : undefined,
    )
  }
  function choose(v: Variable) {
    if (menu) set(replace(value, menu, v.token))
    show(undefined)
  }
  function keys(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (e.nativeEvent.isComposing || composing.current) return
    const key = e.key.toLowerCase()
    if (onShortcut && (e.ctrlKey || e.metaKey) && (key === 'z' || key === 'y')) {
      e.preventDefault()
      show(undefined)
      onShortcut(key === 'y' || e.shiftKey)
      return
    }
    if (!menu) return
    const count = menu.choices.length
    if (key === 'arrowdown' || key === 'arrowup') {
      e.preventDefault()
      highlight((active + (key === 'arrowup' ? -1 : 1) + count) % count)
    } else if (key === 'enter' || key === 'tab') {
      e.preventDefault()
      choose(menu.choices[active])
    } else if (key === 'escape') {
      e.preventDefault()
      e.stopPropagation()
      show(undefined)
    } else if (['arrowleft', 'arrowright', 'home', 'end'].includes(key)) show(undefined)
  }
  return (
    <div className="reply-input">
      <textarea
        ref={input}
        value={value}
        aria-label={label}
        aria-autocomplete="list"
        aria-controls={menu && listId}
        aria-activedescendant={menu && listId + '-' + active}
        spellCheck={false}
        placeholder={t('输入回复，键入 { 或 % 补全变量', 'Write a reply. Type { or % for suggestions')}
        onChange={(e) => {
          set({ value: e.target.value, ...selection(e.target) })
          suggest(e.target)
        }}
        onClick={(e) => suggest(e.currentTarget)}
        onSelect={(e) => {
          if (
            menu &&
            (e.currentTarget.selectionStart !== e.currentTarget.selectionEnd ||
              e.currentTarget.selectionEnd !== menu.caret)
          )
            show(undefined)
        }}
        onBlur={() => show(undefined)}
        onCompositionStart={() => {
          composing.current = true
          show(undefined)
        }}
        onCompositionEnd={(e) => {
          composing.current = false
          suggest(e.currentTarget)
        }}
        onKeyDown={keys}
      />
      {menu && (
        <div className="reply-suggestions" role="listbox" id={listId} ref={list}>
          {menu.choices.map((v, i) => (
            <button
              type="button"
              role="option"
              id={listId + '-' + i}
              key={v.token}
              tabIndex={-1}
              aria-selected={active === i}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => choose(v)}
            >
              <code>{v.token}</code>
              <span>{v.description}</span>
              {v.group !== 'core' && <small>PAPI</small>}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

function Variables({
  variables,
  insert,
  close,
  fallback,
  papi,
}: {
  papi?: boolean
  variables: Variable[]
  insert: (token: string) => void
  close: () => void
  fallback: boolean
}) {
  const t = useText()
  const [query, search] = useState('')
  const [group, filter] = useState('all')
  const [selection, choose] = useState<Variable>()
  const term = query.trim().toLowerCase()
  const categories = {
    core: 'Core',
    player: t('玩家', 'Player'),
    server: t('服务器', 'Server'),
  }
  const matches = variables.filter(
    (v) =>
      (group === 'all' || group === v.group) &&
      (v.token + ' ' + v.description + ' ' + categories[v.group] + (v.group === 'core' ? '' : ' papi'))
        .toLowerCase()
        .includes(term),
  )
  const selected = matches.find((v) => v.token === selection?.token)
  const literal = fallback || selected?.group !== 'core'
  return (
    <Modal
      open
      centered
      width={820}
      className="command-editor-modal variable-modal"
      title={
        <span className="row">
          <CodeOutlined /> {t('插入变量', 'Insert variable')}
        </span>
      }
      onCancel={close}
      okText={t('插入到光标处', 'Insert at caret')}
      okButtonProps={{ disabled: !selected }}
      onOk={() => selected && insert(selected.token)}
    >
      <div className="reply-variables">
        <Input
          allowClear
          prefix={<SearchOutlined />}
          placeholder={t('搜索变量名或描述', 'Search tokens or descriptions')}
          value={query}
          onChange={(e) => {
            search(e.target.value)
            choose(undefined)
          }}
          onPressEnter={(e) => {
            if (!e.nativeEvent.isComposing && matches.length) choose(matches[0])
          }}
        />
        <div className="variable-columns">
          <section className="variable-catalog">
            <Segmented
              block
              value={group}
              onChange={(v) => {
                filter(v)
                choose(undefined)
              }}
              options={[
                { value: 'all', label: t('全部', 'All') },
                ...Object.entries(categories).map(([value, label]) => ({ value, label })),
              ]}
            />
            <div className="reply-var-list" key={group + ':' + term}>
              {matches.map((v) => (
                <button
                  type="button"
                  key={v.token}
                  aria-pressed={selected?.token === v.token}
                  onClick={() => choose(v)}
                  onDoubleClick={() => insert(v.token)}
                >
                  <span className="variable-name">
                    <code>{v.token}</code>
                    <small>{v.description}</small>
                  </span>
                  <Tag color={v.group === 'core' ? 'blue' : 'orange'}>
                    {v.group === 'core' ? 'Core' : 'PAPI'}
                  </Tag>
                </button>
              ))}
              {!matches.length && (
                <Empty
                  image={Empty.PRESENTED_IMAGE_SIMPLE}
                  description={t('未找到匹配变量', 'No variables found')}
                />
              )}
            </div>
          </section>
          <section className="variable-detail">
            {selected ? (
              <>
                <div>
                  <Tag color={selected.group === 'core' ? 'blue' : 'orange'}>
                    {selected.group === 'core' ? 'EasybotCE' : 'PlaceholderAPI'}
                  </Tag>
                  {categories[selected.group]}
                </div>
                <strong>{selected.description}</strong>
                <code>{selected.token}</code>
                <div>
                  <small>
                    {literal
                      ? papi
                        ? t('运行时变量', 'Runtime token')
                        : t('发送内容', 'Sent as')
                      : t('示例值', 'Sample value')}
                  </small>
                  <p>
                    {literal
                      ? selected.token
                      : (selected.sample ??
                        t(
                          '取决于命令参数，缺失时保留原文',
                          'Depends on command arguments. Missing arguments remain literal.',
                        ))}
                  </p>
                </div>
                {literal ? (
                  <Notice fallback={fallback} papi={papi} />
                ) : (
                  <small>
                    {t(
                      '由 Core 根据触发命令的消息替换。',
                      'Core substitutes values from the triggering message.',
                    )}
                  </small>
                )}
              </>
            ) : (
              <Empty
                image={Empty.PRESENTED_IMAGE_SIMPLE}
                description={t('选择变量查看详情', 'Select a variable to see details')}
              />
            )}
          </section>
        </div>
      </div>
    </Modal>
  )
}

function Notice({ fallback, papi }: { fallback: boolean; papi?: boolean }) {
  const t = useText()
  return (
    <small className="reply-warning">
      {fallback
        ? t(
            '图片失败时原样发送回退文本，所有变量均不展开。',
            'Fallback text is sent literally, including all variables.',
          )
        : papi
          ? t(
              '发送时由本服 Bridge 和 PlaceholderAPI 解析。预览与模拟保留占位符。',
              'Bridge and PlaceholderAPI resolve tokens on send. Preview and simulation show tokens.',
            )
          : t('未开启 PAPI 解析，%变量% 将按原文发送。', 'PAPI is off. %tokens% are sent literally.')}
    </small>
  )
}

const initialGradient = [
  { color: '#51ccff', percent: 0 },
  { color: '#9554ef', percent: 100 },
]

function Composer({
  value,
  fallback,
  papi,
  change,
  close,
  initial,
  variables,
}: EditorProps & {
  close: () => void
  initial: Selection
  variables: Variable[]
}) {
  const t = useText()
  const [draft, update] = useState(value)
  const [stops, setStops] = useState(initialGradient)
  const [browsing, browse] = useState(false)
  const [sample, preview] = useState(!fallback)
  const [range, select] = useState(initial)
  const input = useRef<HTMLTextAreaElement>(null)
  const undo = useRef<Snapshot[]>([]),
    redo = useRef<Snapshot[]>([])
  const size = byteLength(draft)
  const restore = useRef<Selection | null>(initial)
  useLayoutEffect(() => {
    if (restore.current && input.current) {
      input.current.focus()
      input.current.setSelectionRange(restore.current.start, restore.current.end)
      restore.current = null
    }
  })
  function current() {
    return { value: draft, ...range }
  }
  function load(next: Snapshot) {
    update(next.value)
    select({ start: next.start, end: next.end })
    restore.current = next
  }
  function write(next: Snapshot) {
    if (next.value !== draft) {
      undo.current.push(current())
      if (undo.current.length > 100) undo.current.shift()
      redo.current = []
    }
    // Native edits already have the correct caret, including during IME composition.
    if (input.current?.value === next.value) {
      update(next.value)
      select({ start: next.start, end: next.end })
    } else load(next)
  }
  function travel(forward: boolean) {
    const next = (forward ? redo : undo).current.pop()
    if (!next) return
    ;(forward ? undo : redo).current.push(current())
    load(next)
  }
  function insertVariable(token: string) {
    const pending = range.start === range.end ? completion(draft, range.start, variables) : undefined
    const target = pending?.choices.some((v) => v.token === token) ? pending : range
    browse(false)
    write(replace(draft, target, token))
  }
  const selected = draft.slice(range.start, range.end)
  function format(code: string) {
    write(replace(draft, range, '§' + code + (selected ? selected + '§r' : '')))
  }
  const tools = [
    ['l', t('粗体', 'Bold'), <BoldOutlined />],
    ['o', t('斜体', 'Italic'), <ItalicOutlined />],
    ['n', t('下划线', 'Underline'), <UnderlineOutlined />],
    ['m', t('删除线', 'Strikethrough'), <StrikethroughOutlined />],
  ] as const
  const shown = sample ? example(draft, variables) : draft
  return (
    <Modal
      open
      centered
      className="command-editor-modal reply-modal"
      width={1080}
      title={
        <span className="row">
          <FontColorsOutlined />
          {t('高级文本编辑器', 'Advanced text editor')}
        </span>
      }
      mask={{ closable: false }}
      onCancel={close}
      onOk={() => change(draft)}
      okText={t('应用到草稿', 'Apply to draft')}
      okButtonProps={{ disabled: size > 4000 }}
    >
      <div className="reply-layout">
        <section
          className="reply-tools"
          onSelect={() => {
            if (input.current && document.activeElement === input.current) select(selection(input.current))
          }}
        >
          <div className="between">
            <strong>{fallback ? t('失败回退文本', 'Fallback text') : t('回复内容', 'Reply content')}</strong>
            <div className="reply-format">
              <Button
                type="text"
                size="small"
                aria-label={t('撤销', 'Undo')}
                icon={<UndoOutlined />}
                disabled={!undo.current.length}
                onClick={() => travel(false)}
              />
              <Button
                type="text"
                size="small"
                aria-label={t('重做', 'Redo')}
                icon={<RedoOutlined />}
                disabled={!redo.current.length}
                onClick={() => travel(true)}
              />
            </div>
          </div>
          <div className="reply-palette">
            {palette.map((color, i) => {
              const code = i.toString(16)
              return (
                <button
                  key={code}
                  type="button"
                  style={{ backgroundColor: color }}
                  title={'§' + code + ' · ' + color}
                  aria-label={'§' + code}
                  onClick={() => format(code)}
                />
              )
            })}
          </div>
          <div className="reply-format">
            {tools.map(([code, title, icon]) => (
              <Tooltip key={code} title={title}>
                <Button
                  type="text"
                  size="small"
                  aria-label={title}
                  icon={icon}
                  onClick={() => format(code)}
                />
              </Tooltip>
            ))}
            <Button
              type="text"
              size="small"
              icon={<ClearOutlined />}
              onClick={() => {
                const target = selected ? range : { start: 0, end: draft.length }
                write(replace(draft, target, stripFormat(selected || draft)))
              }}
            >
              {t('清除格式', 'Clear formatting')}
            </Button>
          </div>
          <div className="reply-gradient">
            <ColorPicker
              mode="gradient"
              disabledAlpha
              defaultValue={initialGradient}
              onChange={(color) =>
                setStops(
                  color.getColors().map(({ color, percent }) => ({ color: color.toHexString(), percent })),
                )
              }
              showText={() => (
                <>
                  {t('渐变色', 'Gradient')} <DownOutlined />
                </>
              )}
              styles={{ body: { width: 52 } }}
              presets={[
                {
                  label: t('预设渐变', 'Gradient presets'),
                  colors: [
                    initialGradient,
                    [
                      { color: '#ffaf58', percent: 0 },
                      { color: '#f25189', percent: 50 },
                      { color: '#9554ef', percent: 100 },
                    ],
                    [
                      { color: '#45e5bf', percent: 0 },
                      { color: '#3889ff', percent: 100 },
                    ],
                  ],
                },
              ]}
            />
            <Tooltip title={!selected.trim() ? t('请先选中要着色的文字', 'Select text first') : undefined}>
              <Button
                type="primary"
                ghost
                disabled={!selected.trim() || size > 4000}
                onClick={() => write(replace(draft, range, gradient(selected, stops)))}
              >
                {t('应用渐变', 'Apply gradient')}
              </Button>
            </Tooltip>
            <Button className="variable-trigger" icon={<CodeOutlined />} onClick={() => browse(true)}>
              {t('插入变量', 'Insert variable')}
            </Button>
          </div>
          <ReplyInput
            input={input}
            value={draft}
            set={write}
            label={t('编辑回复文本', 'Edit reply text')}
            variables={variables}
            onShortcut={travel}
          />
          <div className="between">
            <small>
              {t('选中文字设置格式，输入 { 或 % 补全', 'Select text to style it. Type { or % to complete.')}
            </small>
            <small className={size > 4000 ? 'reply-danger' : ''}>
              {size} / 4000 {t('字节', 'bytes')}
            </small>
          </div>
        </section>
        <section className="reply-preview">
          <div className="between">
            <strong>
              <EyeOutlined /> {t('实时预览', 'Live preview')}
            </strong>
            {!fallback && (
              <Segmented
                size="small"
                value={sample ? 'sample' : 'raw'}
                onChange={(v) => preview(v === 'sample')}
                options={[
                  { label: t('示例值', 'Sample'), value: 'sample' },
                  { label: t('变量名', 'Tokens'), value: 'raw' },
                ]}
              />
            )}
          </div>
          <div className="reply-canvas">
            {shown ? (
              <MinecraftText text={shown} />
            ) : (
              <span>{t('输入文本后在这里预览', 'Start typing to preview')}</span>
            )}
          </div>
          <small>
            {t(
              'Minecraft 格式预览，聊天平台可能显示原始格式码。',
              'Minecraft preview. Chat platforms may show formatting codes.',
            )}
          </small>
          {(fallback || hasPapi(draft)) && <Notice fallback={fallback} papi={papi} />}
        </section>
        {browsing && (
          <Variables
            papi={papi}
            variables={variables}
            insert={insertVariable}
            fallback={fallback}
            close={() => browse(false)}
          />
        )}
      </div>
    </Modal>
  )
}

export function ReplyEditor(props: EditorProps) {
  const t = useText()
  const { value, change, fallback, papi } = props
  const input = useRef<HTMLTextAreaElement>(null)
  const [initial, open] = useState<Selection>()
  const variables = replyVariables(t)
  if (props.papi) variables.sort((a, b) => Number(a.group === 'core') - Number(b.group === 'core'))
  const restore = useRef<Selection | null>(null)
  useLayoutEffect(() => {
    if (restore.current && input.current) {
      input.current.setSelectionRange(restore.current.start, restore.current.end)
      restore.current = null
    }
  })
  const size = byteLength(value)
  return (
    <div className="reply-compact">
      <div className="between">
        <strong>{fallback ? t('失败回退文本', 'Fallback text') : t('回复内容', 'Reply content')}</strong>
        <Button icon={<EditOutlined />} size="small" onClick={() => open(selection(input.current!))}>
          {t('高级文本编辑器', 'Advanced text editor')}
        </Button>
      </div>
      <ReplyInput
        input={input}
        value={value}
        set={(next) => {
          if (input.current?.value !== next.value) restore.current = next
          change(next.value)
        }}
        variables={variables}
        label={t('回复文本', 'Reply text')}
      />
      <div className="between">
        <small>
          <AimOutlined /> {t('输入 { 补全 Core 变量，% 补全 PAPI', 'Type { for Core or % for PAPI')}
        </small>
        <small className={size > 4000 ? 'reply-danger' : ''}>
          {size} / 4000 {t('字节', 'bytes')}
        </small>
      </div>
      {(fallback || props.papi || hasPapi(value)) && <Notice fallback={fallback} papi={papi} />}
      {value && (
        <div className="reply-example">
          <small>{t('示例预览', 'Example')}</small>
          {fallback ? value : example(value, variables)}
        </div>
      )}
      {initial && (
        <Composer
          {...props}
          variables={variables}
          initial={initial}
          close={() => open(undefined)}
          change={(v) => {
            change(v)
            open(undefined)
          }}
        />
      )}
    </div>
  )
}
