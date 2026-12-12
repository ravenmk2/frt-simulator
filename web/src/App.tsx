import { useEffect, useMemo, useState, lazy, Suspense, useCallback } from 'react'
import { App as AntApp, Avatar, Button, Drawer, Dropdown, Result, Spin } from 'antd'
import {
  Activity,
  BookOpenText,
  ChevronDown,
  Database,
  FolderCog,
  GitCommitHorizontal,
  LayoutDashboard,
  ListChecks,
  LogOut,
  Menu,
  MonitorSmartphone,
  ScanFace,
  ShieldCheck,
  UsersRound,
} from 'lucide-react'
import {
  api,
  appendMessages,
  errorText,
  mergeDevices,
  useData,
  type Config,
  type Device,
  type Frame,
  type Group,
  type Packet,
  type Session,
  type Stats,
  type Template,
  type User,
} from './api'
import { Brand, Login } from './auth'
import { LoadError, Workspace } from './ui'

const Dashboard = lazy(() => import('./Monitor').then((m) => ({ default: m.Dashboard })))
const Messages = lazy(() => import('./Monitor').then((m) => ({ default: m.Messages })))
const Devices = lazy(() => import('./Devices'))
const Library = lazy(() => import('./Library'))
const People = lazy(() => import('./People'))
const Records = lazy(() => import('./Records'))
const Tasks = lazy(() => import('./Tasks'))
const Settings = lazy(() => import('./Settings'))

const pages = [
  { id: 'overview', label: '运行概览', icon: LayoutDashboard, group: '监控' },
  { id: 'messages', label: '实时消息', icon: Activity },
  { id: 'devices', label: '设备管理', icon: MonitorSmartphone, group: '模拟资源' },
  { id: 'library', label: '分组与模板', icon: FolderCog },
  { id: 'people', label: '人员管理', icon: UsersRound },
  { id: 'records', label: '识别调试', icon: ScanFace, group: '模拟运行' },
  { id: 'tasks', label: '模拟任务', icon: ListChecks },
  { id: 'storage', label: '文件存储', icon: Database, group: '系统' },
  { id: 'users', label: '账号管理', icon: ShieldCheck, admin: true },
  { id: 'audit', label: '操作审计', icon: BookOpenText, admin: true },
]

function useStream(setDevices: React.Dispatch<React.SetStateAction<Device[]>>, filter?: string) {
  const [live, setLive] = useState(false)
  const [stats, setStats] = useState<Stats>()
  const [messages, setMessages] = useState<Packet[]>([])
  const [samples, setSamples] = useState<(Stats & { t: number })[]>([])
  useEffect(() => {
    let closed = false
    let retry: number
    let socket: WebSocket
    function connect() {
      const scheme = location.protocol === 'https:' ? 'wss' : 'ws'
      socket = new WebSocket(
        scheme + '://' + location.host + '/api/ws' + (filter ? '?deviceId=' + encodeURIComponent(filter) : ''),
      )
      let first = true
      socket.onmessage = (event) => {
        if (closed) return
        const frame: Frame = JSON.parse(event.data)
        setLive(true)
        setStats(frame.stats)
        setSamples((old) => [...old.slice(-59), { ...frame.stats, t: Date.now() }])
        if (frame.devices?.length) setDevices((current) => mergeDevices(current, frame.devices))
        const initial = first
        first = false
        setMessages((current) => appendMessages(initial ? [] : current, frame.messages))
      }
      socket.onclose = () => {
        if (closed) return
        setLive(false)
        retry = window.setTimeout(connect, 3000)
      }
    }
    setLive(false)
    setMessages([])
    connect()
    return () => {
      closed = true
      clearTimeout(retry)
      socket.close()
    }
  }, [filter, setDevices])
  return { live, stats, messages, samples }
}

function Console({ user, logout }: { user: User; logout: () => void }) {
  const [hash, setRoute] = useState(location.hash.slice(1))
  const [route, params] = hash.split('?')
  const deviceId = new URLSearchParams(params).get('deviceId') || undefined
  const [menu, setMenu] = useState(false)
  const [active, select] = useState<string>()
  const [devices, setDevices] = useState<Device[]>([])
  const nav = pages.filter((p) => !p.admin || user.role === 'admin')
  const page = nav.find((p) => p.id === route) || pages[0]
  const { live, stats, messages, samples } = useStream(setDevices, page.id === 'messages' ? deviceId : undefined)
  const catalog = useData<Device[]>('devices', live ? 60000 : 5000)
  const groups = useData<Group[]>('groups')
  const templates = useData<Template[]>('templates')
  const defaults = useData<Config>('defaults')
  const fallback = useData<Stats>(live ? undefined : 'stats', 5000)
  const { message } = AntApp.useApp()
  useEffect(() => {
    const change = () => {
      setRoute(location.hash.slice(1))
      setMenu(false)
      window.scrollTo(0, 0)
    }
    window.addEventListener('hashchange', change)
    return () => window.removeEventListener('hashchange', change)
  }, [])
  useEffect(() => {
    if (catalog.data) {
      setDevices(catalog.data)
      select((current) => (catalog.data?.some((d) => d.id === current) ? current : catalog.data?.[0]?.id))
    }
  }, [catalog.data])
  const refresh = useCallback(() => {
    catalog.reload()
    groups.reload()
    templates.reload()
    defaults.reload()
  }, [catalog.reload, groups.reload, templates.reload, defaults.reload])
  const workspace = useMemo(
    () => ({
      user,
      devices,
      active,
      select,
      groups: groups.data || [],
      templates: templates.data || [],
      defaults: defaults.data,
      refresh,
    }),
    [user, devices, active, groups.data, templates.data, defaults.data, refresh],
  )
  const sidebar = (
    <>
      <Brand />
      <nav>
        {nav.map((p) => (
          <div key={p.id}>
            {p.group && <small>{p.group}</small>}
            <a
              href={'#' + p.id}
              aria-current={p.id === page.id ? 'page' : undefined}
              onClick={() => setMenu(false)}
            >
              <p.icon size={17} />
              {p.label}
            </a>
          </div>
        ))}
      </nav>
      <a
        className="sidebar-foot"
        href="https://github.com/ravenmk2/frt-simulator"
        target="_blank"
        rel="noopener noreferrer"
        title="在 GitHub 查看项目"
      >
        <GitCommitHorizontal size={17} aria-hidden="true" />
        {import.meta.env.VITE_FRT_VERSION}
      </a>
    </>
  )
  return (
    <Workspace.Provider value={workspace}>
      <aside className="desktop">{sidebar}</aside>
      <Drawer
        className="mobile-drawer"
        placement="left"
        open={menu}
        size={232}
        onClose={() => setMenu(false)}
        closable={false}
      >
        <aside>{sidebar}</aside>
      </Drawer>
      <div className="workspace">
        <header>
          <Button
            className="mobile"
            type="text"
            aria-label="打开导航"
            icon={<Menu size={20} />}
            onClick={() => setMenu(true)}
          />
          <span className="crumb">
            控制台 <span>/</span>
          </span>
          <strong>{page.label}</strong>
          <div className="grow" />
          <span className={'connection' + (live ? ' live' : '')}>{live ? '实时连接' : '重连中'}</span>
          <Dropdown
            trigger={['click']}
            menu={{
              items: [
                { key: 'role', disabled: true, label: user.role === 'admin' ? '管理员' : '操作员' },
                {
                  key: 'logout',
                  label: '退出登录',
                  icon: <LogOut size={15} />,
                  onClick: async () => {
                    try {
                      await api('logout', {})
                      logout()
                    } catch (e) {
                      void message.error(errorText(e))
                    }
                  },
                },
              ],
            }}
          >
            <button className="account">
              <Avatar size={30}>{user.username.slice(0, 1).toUpperCase()}</Avatar>
              <span>{user.username}</span>
              <ChevronDown size={15} />
            </button>
          </Dropdown>
        </header>
        <main className="content">
          <LoadError error={catalog.error || groups.error || templates.error || defaults.error} retry={refresh} />
          <Suspense fallback={<Spin />}>
            {page.id === 'overview' && (
              <Dashboard stats={fallback.data || stats} samples={samples} messages={messages} />
            )}
            {page.id === 'messages' && (
              <Messages
                messages={messages}
                filter={deviceId}
                setFilter={(id) => {
                  location.hash = id ? 'messages?deviceId=' + encodeURIComponent(id) : 'messages'
                }}
              />
            )}
            {page.id === 'devices' && <Devices />}
            {page.id === 'library' && <Library />}
            {page.id === 'people' && <People />}
            {page.id === 'records' && <Records key={hash} initialDevice={deviceId} />}
            {page.id === 'tasks' && <Tasks key={hash} initialDevice={deviceId} />}
            {['storage', 'audit', 'users'].includes(page.id) && <Settings page={page.id} />}
          </Suspense>
        </main>
      </div>
    </Workspace.Provider>
  )
}

export default function App() {
  const { data, error, reload } = useData<Session>('me')
  const [current, set] = useState<User | null>()
  useEffect(() => {
    function expire() {
      set(null)
    }
    window.addEventListener('sessionExpired', expire)
    return () => window.removeEventListener('sessionExpired', expire)
  }, [])
  if (error)
    return (
      <Result
        status="error"
        title="无法连接到模拟服务"
        subTitle={error}
        extra={<Button onClick={reload}>重试</Button>}
      />
    )
  if (!data)
    return (
      <div className="loading">
        <Spin size="large" />
      </div>
    )
  const user = current === undefined ? data.user : current
  return user ? (
    <Console user={user} logout={() => set(null)} />
  ) : (
    <Login setup={current === undefined && data.setup} login={set} />
  )
}
