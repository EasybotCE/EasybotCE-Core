import { createRoot } from 'react-dom/client'
import { useEffect, useState, lazy, Suspense } from 'react'
import {
  App,
  Button,
  ConfigProvider,
  Drawer,
  Dropdown,
  Input,
  Layout,
  Menu,
  Spin,
  Alert,
  theme,
  type MenuProps,
} from 'antd'
import {
  ApartmentOutlined,
  DatabaseOutlined,
  AppstoreOutlined,
  ApiOutlined,
  CloudServerOutlined,
  DashboardOutlined,
  DesktopOutlined,
  FileTextOutlined,
  GlobalOutlined,
  GithubOutlined,
  LockOutlined,
  LogoutOutlined,
  MenuFoldOutlined,
  MenuUnfoldOutlined,
  MoonFilled,
  MoonOutlined,
  PictureOutlined,
  RobotOutlined,
  SunOutlined,
  ArrowRightOutlined,
  PlusOutlined,
} from '@ant-design/icons'
import zh from 'antd/locale/zh_CN'
import en from 'antd/locale/en_US'
import { useTranslation } from 'react-i18next'
import icon from '../../assets/icon.svg'
import { preference, api, go, id, Load, PagePath, PageBoundary, useData, useText, type Server } from './common'
import Dashboard from './Dashboard'
import { legacyServerPath, serverPageLabels } from './serverRoutes'
import './style.css'
const Routes = lazy(() => import('./Routes'))
const Directory = lazy(() => import('./Directory'))
const Servers = lazy(() => import('./Servers'))
const Assets = lazy(() => import('./Assets'))
const Adapters = lazy(() => import('./Adapters'))
const Logs = lazy(() => import('./Logs'))
const AiModels = lazy(() => import('./AiModels'))
const AiChats = lazy(() => import('./AiChats'))
const AiSkills = lazy(() => import('./AiSkills'))

function media(query: string) {
  return matchMedia(query).matches
}
function useMedia(query: string) {
  const [matches, set] = useState(() => media(query))
  useEffect(() => {
    const m = matchMedia(query)
    const update = () => set(m.matches)
    m.addEventListener('change', update)
    return () => m.removeEventListener('change', update)
  }, [query])
  return matches
}
function Brand({ compact = false }: { compact?: boolean }) {
  return (
    <div className="brand">
      <img src={icon} alt="EasybotCE" />
      {!compact && (
        <strong>
          Easybot<span>CE</span>
        </strong>
      )}
    </div>
  )
}
function Preferences({ mode, setMode }: { mode: string; setMode: (mode: string) => void }) {
  const t = useText(),
    { i18n } = useTranslation()
  const modes = [
    { key: 'system', label: t('跟随系统', 'System'), icon: <DesktopOutlined /> },
    { key: 'light', label: t('浅色', 'Light'), icon: <SunOutlined /> },
    { key: 'dark', label: t('暗黑', 'Dark'), icon: <MoonOutlined /> },
    { key: 'oled', label: t('深色 OLED', 'OLED Dark'), icon: <MoonFilled /> },
  ]
  return (
    <div className="preferences">
      <Button
        type="text"
        aria-label="GitHub"
        href="https://github.com/EasybotCE/Core"
        target="_blank"
        rel="noreferrer"
        icon={<GithubOutlined />}
      />
      <Dropdown
        trigger={['click']}
        menu={{
          items: modes,
          selectable: true,
          selectedKeys: [mode],
          onClick: ({ key }) => {
            preference('mode', key)
            setMode(key)
          },
        }}
      >
        <Button type="text" aria-label={t('主题', 'Theme')} icon={modes.find((m) => m.key === mode)?.icon} />
      </Dropdown>
      <Dropdown
        trigger={['click']}
        menu={{
          items: [
            { key: 'zh-CN', label: '简体中文' },
            { key: 'en-US', label: 'English' },
          ],
          selectable: true,
          selectedKeys: [i18n.language],
          onClick: ({ key }) => {
            preference('language', key)
            void i18n.changeLanguage(key)
          },
        }}
      >
        <Button type="text" aria-label={t('语言', 'Language')} icon={<GlobalOutlined />} />
      </Dropdown>
    </div>
  )
}
function Login({ enter }: { enter: () => void }) {
  const t = useText(),
    setup = useData<{ initialized: boolean }>('setup/status')
  const [password, set] = useState(''),
    [error, fail] = useState(''),
    [busy, pending] = useState(false)
  return (
    <main className="login">
      <section className="illustration">
        <Brand />
        <img src={new URL('./island.svg', import.meta.url).href} alt="" />
      </section>
      <section className="login-right">
        <Brand />
        <form
          onSubmit={async (e) => {
            e.preventDefault()
            if (busy) return
            pending(true)
            fail('')
            try {
              await api('auth/login', 'POST', { password })
              enter()
            } catch (e) {
              fail(e instanceof Error ? e.message : String(e))
            } finally {
              pending(false)
            }
          }}
        >
          <h1>{t('登录管理台', 'Sign in')}</h1>
          <p>{t('使用本机 Core 管理密码登录。', 'Enter your local Core administrator password.')}</p>
          <label htmlFor="password">{t('管理密码', 'Admin password')}</label>
          <Input.Password
            id="password"
            size="large"
            autoComplete="current-password"
            prefix={<LockOutlined />}
            required
            value={password}
            onChange={(e) => set(e.target.value)}
            placeholder={t('请输入管理密码', 'Enter password')}
          />
          {error && <Alert type="error" showIcon title={error} />}
          <Button
            aria-label={t('登录', 'Sign in')}
            block
            size="large"
            type="primary"
            htmlType="submit"
            loading={busy}
            icon={<ArrowRightOutlined />}
            iconPlacement="end"
          >
            {t('登录', 'Sign in')}
          </Button>
          <Load query={setup}>
            {(s) => (
              <details open={!s.initialized}>
                <summary>{t('首次使用？', 'First time here?')}</summary>
                <p>
                  {t(
                    '启动 Core，查看启动终端首次显示的管理密码。若已配置密码，请使用配置中的 auth.password。登录后可从服务器页添加第一台服务器。',
                    'Start Core and find the initial password printed in the terminal, or use the configured auth.password. After signing in, add your first server under Servers.',
                  )}
                </p>
              </details>
            )}
          </Load>
        </form>
      </section>
    </main>
  )
}

function route() {
  if (location.pathname === '/servers' || location.pathname.startsWith('/servers/')) {
    return location.pathname.slice(1).replace(/\/$/, '')
  }
  return location.hash.slice(2) || 'dashboard'
}

function Shell({ logout, dark }: { logout: () => void; dark: boolean }) {
  const t = useText(),
    { message } = App.useApp()
  const servers = useData<Server[]>('servers', 10000)
  const mobile = useMedia('(max-width: 800px)')
  const [fold, collapse] = useState(false),
    [drawer, show] = useState(false)
  const reloadServers = servers.reload
  const [path, set] = useState(route)
  useEffect(() => {
    const change = () => {
      const legacy = legacyServerPath(location.hash)
      if (legacy) return location.replace(legacy)
      if (['groups', 'routes'].includes(route().split(/[/?]/)[0])) reloadServers()
      set(route())
      show(false)
      window.scrollTo(0, 0)
    }
    window.addEventListener('hashchange', change)
    return () => window.removeEventListener('hashchange', change)
  }, [reloadServers])
  useEffect(() => {
    if (path.split('?')[0] !== 'bindings') return
    const params = new URLSearchParams(path.split('?')[1])
    params.set('bound', 'true')
    params.delete('page')
    location.replace('#/players?' + params)
  }, [path])
  const [rawPage, sid, section = 'overview'] = path.split('?')[0].split('/')
  // 旧的一级“AI 运维”入口指向二级菜单中的 AI 运维页。
  const page = rawPage === 'ai' ? 'ai-ops' : rawPage
  const serverDetail = page === 'servers' && !!sid
  const drawerNavigation = mobile || serverDetail
  const selected = page === 'servers' && sid ? page + '/' + sid : page
  const labels: Record<string, string> = {
    dashboard: t('仪表盘', 'Dashboard'),
    ai: t('AI', 'AI'),
    'ai-models': t('AI 模型配置', 'AI model settings'),
    'ai-chat': t('AI 对话', 'AI chat'),
    'ai-ops': t('AI 运维', 'AI operations'),
    'ai-skills': t('Skill 配置', 'Skills'),
    templates: t('图片模板', 'Image templates'),
    renderer: t('渲染器', 'Renderer'),
    market: t('模板市场', 'Template market'),
    extensions: t('插件', 'Plugins'),
    plugins: t('插件管理', 'Manage plugins'),
    store: t('插件市场', 'Plugin market'),
    adapters: t('适配器', 'Adapters'),
    accounts: t('账号', 'Accounts'),
    groups: t('群聊管理', 'Group chats'),
    routes: t('路由', 'Routing'),
    data: t('数据中心', 'Data center'),
    players: t('玩家档案', 'Player profiles'),
    people: t('社交账号', 'Social accounts'),
    fleet: t('服务器', 'Servers'),
    servers: t('服务器管理', 'Manage servers'),
    logs: t('日志', 'Logs'),
  }
  const item = (key: string, icon?: React.ReactNode, children?: MenuProps['items']) => ({
    key,
    label: labels[key],
    icon,
    children,
  })
  const soon = (key: string) => ({
    ...item(key),
    disabled: true,
    label: (
      <span title={t('暂未开放', 'Coming soon')}>
        {labels[key]} <small>{t('暂未开放', 'Soon')}</small>
      </span>
    ),
  })
  const items: MenuProps['items'] = [
    item('dashboard', <DashboardOutlined />),
    item('ai', <RobotOutlined />, [item('ai-models'), item('ai-chat'), soon('ai-ops'), item('ai-skills')]),
    item('templates', <PictureOutlined />, [item('renderer'), soon('market')]),
    item('extensions', <AppstoreOutlined />, [item('plugins'), soon('store')]),
    item('adapters', <ApiOutlined />, [item('accounts'), item('groups')]),
    item('fleet', <CloudServerOutlined />, [
      item('servers', <PlusOutlined />),
      ...(servers.data || []).map((s) => ({
        key: 'servers/' + id(s.id),
        label: s.name,
        icon: <i className={'dot ' + s.bridge?.state} />,
      })),
    ]),
    item('routes', <ApartmentOutlined />),
    item('data', <DatabaseOutlined />, [item('players'), item('people')]),
    item('logs', <FileTextOutlined />),
  ]
  const current = page === 'servers' && servers.data?.find((s) => id(s.id) === sid)
  const parent = items.find(
    (i) => i && 'children' in i && i.children?.some((child) => child?.key === page),
  )?.key
  const nav = (
    <div className="nav">
      <Brand compact={!drawerNavigation && fold} />
      <Menu
        key={page}
        items={items}
        mode="inline"
        inlineIndent={17}
        selectedKeys={[selected]}
        defaultOpenKeys={
          page === 'servers'
            ? ['fleet']
            : items
                .filter((i) => i && 'children' in i && i.children?.some((x) => x?.key === selected))
                .map((i) => String(i?.key))
        }
        onClick={(e) => {
          go(e.key.startsWith('servers/') ? e.key + '/overview' : e.key)
          show(false)
        }}
      />
      <Button
        className="logout"
        type="text"
        title={t('退出登录', 'Sign out')}
        onClick={async () => {
          try {
            await api('auth/logout', 'POST')
            logout()
          } catch (e) {
            void message.error(e instanceof Error ? e.message : String(e))
          }
        }}
        icon={<LogoutOutlined />}
      >
        {(drawerNavigation || !fold) && t('退出登录', 'Sign out')}
      </Button>
    </div>
  )
  let title = (current && current.name) || labels[page] || labels.dashboard
  if (current && section !== 'overview') {
    const titles: Record<string, string> = serverPageLabels(t)
    title = Object.hasOwn(titles, section) ? titles[section] : t('页面不存在', 'Page not found')
  }
  const documentTitle = current && section !== 'overview' ? title + ' · ' + current.name : title
  useEffect(() => {
    document.title = documentTitle + ' · EasybotCE'
  }, [documentTitle])
  return (
    <Layout className="shell">
      {drawerNavigation ? (
        <Drawer
          placement="left"
          styles={{ body: { padding: 0 } }}
          closable={false}
          size={248}
          open={drawer}
          onClose={() => show(false)}
        >
          {nav}
        </Drawer>
      ) : (
        <Layout.Sider theme={dark ? 'dark' : 'light'} width={225} collapsedWidth={70} collapsed={fold}>
          {nav}
        </Layout.Sider>
      )}
      <Layout style={{ minWidth: 0 }}>
        <Layout.Header>
          <Button
            type="text"
            aria-label={t('切换导航', 'Toggle navigation')}
            icon={drawerNavigation || fold ? <MenuUnfoldOutlined /> : <MenuFoldOutlined />}
            onClick={() => (drawerNavigation ? show(true) : collapse(!fold))}
          />
          {serverDetail ? <h1>{title}</h1> : <b>{title}</b>}
        </Layout.Header>
        <Layout.Content>
          <div className="workspace" key={path.split('?')[0]}>
            <PageBoundary>
              {!(current || (page === 'groups' && sid)) && (
                <PagePath
                  items={
                    page === 'dashboard'
                      ? []
                      : [...(parent ? [{ title: labels[String(parent)] }] : []), { title }]
                  }
                />
              )}
              <Suspense fallback={<Spin />}>
                {page === 'ai-models' ? (
                  <AiModels />
                ) : page === 'ai-chat' ? (
                  <AiChats />
                ) : page === 'ai-skills' ? (
                  <AiSkills />
                ) : page === 'bindings' ? (
                  <Spin />
                ) : page === 'routes' ? (
                  <Routes servers={servers} />
                ) : page === 'players' || page === 'people' ? (
                  <Directory kind={page} servers={servers} />
                ) : page === 'servers' ? (
                  <Servers servers={servers} sid={sid} section={section} />
                ) : page === 'logs' ? (
                  <Logs servers={servers} />
                ) : page === 'accounts' || page === 'groups' ? (
                  <Adapters groups={page === 'groups'} servers={servers} />
                ) : page === 'renderer' || page === 'plugins' ? (
                  <Assets plugins={page === 'plugins'} servers={servers} />
                ) : page === 'dashboard' ? (
                  <Dashboard servers={servers} />
                ) : (
                  <Alert title={t('暂未开放', 'Coming soon')} />
                )}
              </Suspense>
            </PageBoundary>
          </div>
        </Layout.Content>
      </Layout>
    </Layout>
  )
}

function Root() {
  const { i18n } = useTranslation()
  const [mode, setMode] = useState(preference('mode') || 'system')
  const darkSystem = useMedia('(prefers-color-scheme: dark)')
  const oled = mode === 'oled'
  const dark = oled || mode === 'dark' || (mode === 'system' && darkSystem)
  const [signed, set] = useState<boolean>()
  const session = useData<{ authenticated: boolean }>('auth/session')
  useEffect(() => {
    const expire = () => set(false)
    window.addEventListener('expired', expire)
    return () => window.removeEventListener('expired', expire)
  }, [])
  useEffect(() => {
    document.documentElement.lang = i18n.language
    document.documentElement.dataset.theme = oled ? 'oled' : dark ? 'dark' : 'light'
  }, [oled, dark, i18n.language])
  return (
    <ConfigProvider
      button={{ autoInsertSpace: false }}
      locale={i18n.language === 'en-US' ? en : zh}
      theme={{
        algorithm: dark ? theme.darkAlgorithm : theme.defaultAlgorithm,
        token: {
          colorPrimary: '#6055e8',
          borderRadius: 8,
          fontFamily: '"Segoe UI", "Microsoft YaHei UI", system-ui, sans-serif',
          colorBgLayout: oled ? '#000' : dark ? '#0f0f0f' : '#f3f5fb',
          colorBgContainer: oled ? '#0d0d0d' : dark ? '#1b1b1b' : '#fff',
          colorBgElevated: oled ? '#141414' : dark ? '#232323' : '#fff',
          colorFillAlter: oled ? '#141414' : dark ? '#232323' : '#f0f2f9',
          colorFillTertiary: oled ? '#141414' : dark ? '#232323' : '#f0f2f9',
          colorBorder: oled ? '#1c1c1c' : dark ? '#2a2a2a' : '#dfe3ef',
          colorBorderSecondary: oled ? '#141414' : dark ? '#232323' : '#eef0f7',
          controlHeight: 35,
        },
        components: {
          Menu: {
            itemHeight: 44,
            itemSelectedBg: oled ? '#1a162e' : dark ? '#2b2742' : '#eceafe',
            itemSelectedColor: dark ? '#b9b3ff' : '#5042d7',
          },
          Button: { primaryShadow: 'none' },
        },
      }}
    >
      <App>
        <Preferences mode={mode} setMode={setMode} />
        <Load query={session}>
          {(s) =>
            (signed ?? s.authenticated) ? (
              <Shell logout={() => set(false)} dark={dark} />
            ) : (
              <Login enter={() => set(true)} />
            )
          }
        </Load>
      </App>
    </ConfigProvider>
  )
}
const legacy = legacyServerPath(location.hash)
if (legacy) location.replace(legacy)
else createRoot(document.getElementById('root')!).render(<Root />)
