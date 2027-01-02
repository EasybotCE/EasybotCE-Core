import { Component, useEffect, useState, useCallback, useRef, type ReactNode } from 'react'
import { App, Button, Alert, Spin, Empty, Modal, Tag, Breadcrumb, Tooltip } from 'antd'
import { ArrowLeftOutlined } from '@ant-design/icons'
import i18n from 'i18next'
import { initReactI18next, useTranslation } from 'react-i18next'

export function preference(key: string, value?: string) {
  try {
    if (value === undefined) return globalThis.localStorage?.getItem(key)
    globalThis.localStorage?.setItem(key, value)
  } catch {
    return null
  }
}
const preferred =
  preference('language') ||
  (typeof navigator !== 'undefined' && navigator.language.startsWith('en') ? 'en-US' : 'zh-CN')
void i18n.use(initReactI18next).init({
  lng: preferred,
  fallbackLng: 'zh-CN',
  resources: { 'zh-CN': { translation: {} }, 'en-US': { translation: {} } },
  initAsync: false,
})
// Keep each local label next to its translation, including dynamically composed labels.
export function useText() {
  const { i18n } = useTranslation()
  return (zh: string, en: string) =>
    i18n.t(zh, {
      defaultValue: i18n.language === 'en-US' ? en : zh,
      keySeparator: false,
      nsSeparator: false,
    })
}
export class PageBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false }
  static getDerivedStateFromError() {
    return { failed: true }
  }
  render() {
    return this.state.failed ? (
      <Alert
        type="error"
        title={i18n.language === 'en-US' ? 'Page failed to load' : '页面加载失败'}
        action={
          <Button onClick={() => location.reload()}>
            {i18n.language === 'en-US' ? 'Reload' : '重新加载'}
          </Button>
        }
      />
    ) : (
      this.props.children
    )
  }
}
export const id = encodeURIComponent
export const pretty = (value: unknown) => JSON.stringify(value, null, 2)
export function date(value?: string) {
  return !value || value.startsWith('0001') ? '—' : new Date(value).toLocaleString(i18n.language)
}
export function bytes(n?: number) {
  if (n == null) return '—'
  const p = Math.min(4, Math.floor(Math.log2(Math.max(n, 1)) / 10))
  return (n / 1024 ** p).toFixed(p === 0 ? 0 : 1) + ' ' + ['B', 'KiB', 'MiB', 'GiB', 'TiB'][p]
}
export function go(path: string) {
  if (path === 'servers' || path.startsWith('servers/')) location.assign('/' + path)
  else location.assign('/#/' + path)
}
class HttpError extends Error {
  constructor(readonly status: number, message: string) {
    super(message)
  }
}

export async function api<T = unknown>(
  path: string,
  method = 'GET',
  body?: unknown,
  signal?: AbortSignal,
): Promise<T> {
  const binary = body instanceof FormData || body instanceof Blob
  const r = await fetch('/api/v1/' + path, {
    method,
    signal,
    credentials: 'same-origin',
    headers: binary || body === undefined ? {} : { 'Content-Type': 'application/json' },
    body: binary ? body : JSON.stringify(body),
  })
  if (r.ok && r.headers.get('content-type')?.startsWith('image/')) return (await r.blob()) as T
  const raw = await r.text()
  let data
  try {
    data = JSON.parse(raw)
  } catch {
    data = raw
  }
  if (!r.ok) {
    if (
      r.status === 401 &&
      path !== 'auth/session' &&
      path !== 'auth/login' &&
      (data?.message === 'authentication required' ||
        !(await api<{ authenticated: boolean }>('auth/session')).authenticated)
    )
      window.dispatchEvent(new Event('expired'))
    if (path === 'auth/login' && (r.status === 401 || r.status === 429)) {
      const en = i18n.language === 'en-US'
      throw new Error(
        r.status === 401
          ? en
            ? 'Incorrect administrator password'
            : '管理密码错误'
          : en
            ? 'Too many attempts. Try again later.'
            : '尝试次数过多，请稍后重试',
      )
    }
    throw new HttpError(r.status, (data?.message || data?.error || raw || r.statusText) + ' (' + r.status + ')')
  }
  return data as T
}
export function useData<T>(path: string, interval = 0) {
  const [state, set] = useState<{ path: string; data?: T; error?: string; errorStatus?: number }>({ path })
  const [rev, bump] = useState(0)
  const requestVersion = useRef(0)
  const reload = useCallback(() => {
    requestVersion.current++
    bump((n) => n + 1)
  }, [])
  const setData = useCallback(
    (data: T) => {
      requestVersion.current++
      set({ path, data })
    },
    [path],
  )
  useEffect(() => {
    if (!path) {
      set({ path })
      return
    }
    const controller = new AbortController()
    const version = ++requestVersion.current
    let timer: number
    let timeout: number
    const load = async () => {
      const requestController = new AbortController()
      const abortRequest = () => requestController.abort()
      controller.signal.addEventListener('abort', abortRequest, { once: true })
      timeout = window.setTimeout(() => requestController.abort(), 20000)
      try {
        const data = await api<T>(path, 'GET', undefined, requestController.signal)
        if (!controller.signal.aborted && requestVersion.current === version) set({ path, data })
      } catch (e) {
        if (!controller.signal.aborted && requestVersion.current === version) {
          set({
            path,
            errorStatus: e instanceof HttpError ? e.status : undefined,
            error: requestController.signal.aborted ? '请求超时，请重试' : e instanceof Error ? e.message : String(e),
          })
        }
      } finally {
        clearTimeout(timeout)
        controller.signal.removeEventListener('abort', abortRequest)
      }
      if (interval && !controller.signal.aborted && requestVersion.current === version)
        timer = window.setTimeout(load, interval)
    }
    void load()
    return () => {
      controller.abort()
      clearTimeout(timer)
      clearTimeout(timeout)
    }
  }, [path, interval, rev])
  return { ...(state.path === path ? state : {}), reload, setData }
}
export function useAction() {
  const { message } = App.useApp()
  const [busy, set] = useState(false)
  const lock = useRef(false)
  const t = useText()
  const run = async (task: () => Promise<unknown>, done?: () => void) => {
    if (lock.current) return
    lock.current = true
    set(true)
    try {
      await task()
      done?.()
      return true
    } catch (e) {
      void message.error(e instanceof Error ? e.message : t('操作失败', 'Action failed'))
      return false
    } finally {
      set(false)
      lock.current = false
    }
  }
  return { run, busy }
}
export function Load<T>({
  query,
  children,
}: {
  query: Pick<ReturnType<typeof useData<T>>, 'path' | 'data' | 'error' | 'reload'>
  children: (data: T) => ReactNode
}) {
  const t = useText()
  return query.error ? (
    <Alert
      showIcon
      type="error"
      title={query.error}
      action={<Button onClick={query.reload}>{t('重试', 'Retry')}</Button>}
    />
  ) : query.data === undefined ? (
    <div className="center">
      <Spin />
    </div>
  ) : (
    children(query.data)
  )
}
export function Blank({ text }: { text?: string }) {
  const t = useText()
  return <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={text || t('暂无数据', 'No data')} />
}
export function Panel({
  title,
  extra,
  children,
  className = '',
}: {
  title?: ReactNode
  extra?: ReactNode
  children: ReactNode
  className?: string
}) {
  return (
    <section className={'panel ' + className}>
      {(title || extra) && (
        <div className="between">
          <h2>{title}</h2>
          {extra}
        </div>
      )}
      {children}
    </section>
  )
}
type Crumb = { title: string; href?: string }
export function PagePath({ items }: { items: Crumb[] }) {
  const t = useText()
  const trail: Crumb[] = items.length ? items : [{ title: t('仪表盘', 'Dashboard') }]
  const parent = trail
    .slice(0, -1)
    .reverse()
    .find((item) => item.href)
  return (
    <div className="page-path">
      {parent && (
        <Button
          type="text"
          size="small"
          aria-label={t('返回', 'Back to ') + parent.title}
          href={parent.href}
          icon={<ArrowLeftOutlined />}
        />
      )}
      <Breadcrumb items={trail} />
    </div>
  )
}

export function Confirm({
  icon,
  label,
  question,
  action,
  danger = true,
  disabled = false,
}: {
  icon?: ReactNode
  label: string
  question: string
  action: () => Promise<unknown>
  danger?: boolean
  disabled?: boolean
}) {
  const [open, set] = useState(false)
  const { run, busy } = useAction()
  return (
    <>
      {icon ? (
        <Tooltip title={label}>
          <Button
            type="text"
            aria-label={label}
            icon={icon}
            disabled={disabled}
            danger={danger}
            onClick={() => set(true)}
          />
        </Tooltip>
      ) : (
        <Button disabled={disabled} danger={danger} onClick={() => set(true)}>
          {label}
        </Button>
      )}
      <Modal
        open={open}
        title={label}
        okButtonProps={{ danger }}
        confirmLoading={busy}
        onCancel={() => set(false)}
        onOk={() => run(action, () => set(false))}
      >
        {question}
      </Modal>
    </>
  )
}
export function Status({ online }: { online: boolean }) {
  const t = useText()
  return (
    <Tag color={online ? 'success' : 'default'}>{online ? t('在线', 'Online') : t('离线', 'Offline')}</Tag>
  )
}
export type Server = {
  id: string
  name: string
  detail: string
  enabled: boolean
  bridge?: {
    state: string
    connectionId?: string
    pluginVersion?: string
    onlinePlayers: number
    playersKnown: boolean
    lastSeenAt?: string
  }
}
export type Servers = Omit<ReturnType<typeof useData<Server[]>>, 'setData'>
