import { useState, type ReactNode } from 'react'
import { Button, Drawer, Input, Segmented, Space, Table, Tooltip } from 'antd'
import {
  ArrowDownLeft,
  ArrowRight,
  ArrowUpRight,
  CheckCheck,
  CircleAlert,
  Clock3,
  Cpu,
  Database,
  Gauge,
  HardDrive,
  Layers,
  ListChecks,
  MonitorSmartphone,
  Pause,
  Play,
  Plus,
  ScanFace,
  Search,
  UsersRound,
  Zap,
} from 'lucide-react'
import type { Packet, Stats } from './api'
import { bytes, DeviceSelect, fmt, Heading, NoData, Panel, time, useWorkspace } from './ui'

type Sample = Stats & { t: number }
type Series = 'rate' | 'messages'
const series: { field: Series; label: string; color: string }[] = [
  { field: 'rate', label: '识别记录 / 秒', color: '#005989' },
  { field: 'messages', label: 'MQTT 消息 / 秒', color: '#517be2' },
]

function Chart({ samples }: { samples: Sample[] }) {
  const [hover, setHover] = useState<number>()
  const max = Math.max(4, ...samples.flatMap((p) => [p.rate, p.messages]))
  const step = Math.ceil(max / 4)
  const x = (i: number) => (100 * i) / Math.max(1, samples.length - 1)
  const y = (value: number) => 100 - (value / (4 * step)) * 100
  const point = hover !== undefined && samples[hover]
  return (
    <Panel title="实时吞吐量" extra={<small>最近 60 个采样点</small>} className="chart">
      <div className="legend">
        {series.map((s) => (
          <span key={s.field}>
            <i style={{ background: s.color }} />
            {s.label}
            <b>{fmt(samples.at(-1)?.[s.field])}</b>
          </span>
        ))}
      </div>
      <div
        className="graph"
        onPointerLeave={() => setHover(undefined)}
        onPointerMove={(e) => {
          const rect = e.currentTarget.getBoundingClientRect()
          setHover(Math.round(((e.clientX - rect.left) / rect.width) * (samples.length - 1)))
        }}
      >
        {[0, 1, 2, 3, 4].map((i) => (
          <div key={i} className="grid-line" style={{ bottom: 25 * i + '%' }}>
            <span>{fmt(i * step)}</span>
          </div>
        ))}
        {!samples.length && <p>等待实时采样</p>}
        <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-label="每秒识别记录和消息数量">
          {series.map(({ field, color }) => {
            const line = samples.map((p, i) => x(i) + ',' + y(p[field])).join(' ')
            return (
              <g key={field}>
                <defs>
                  <linearGradient id={field} x2="0" y2="1">
                    <stop stopColor={color} stopOpacity=".16" />
                    <stop offset="1" stopColor={color} stopOpacity=".01" />
                  </linearGradient>
                </defs>
                {samples.length > 1 && (
                  <polygon fill={'url(#' + field + ')'} points={'0,100 ' + line + ' 100,100'} />
                )}
                <polyline
                  points={line}
                  stroke={color}
                  fill="none"
                  vectorEffect="non-scaling-stroke"
                  strokeWidth="2"
                />
              </g>
            )
          })}
        </svg>
        {samples.map(
          (p, i) =>
            (i === 0 ||
              i === samples.length - 1 ||
              (samples.length > 8 && i === Math.round(samples.length / 2))) && (
              <small key={i} className="axis-time" style={{ left: x(i) + '%' }}>
                {time(new Date(p.t).toISOString(), 'HH:mm:ss')}
              </small>
            ),
        )}
        {point && hover !== undefined && (
          <div className="cursor" style={{ left: x(hover) + '%' }}>
            <div style={x(hover) > 55 ? { right: 8 } : { left: 8 }}>
              {time(new Date(point.t).toISOString(), 'HH:mm:ss')}
              {series.map((s) => (
                <div key={s.field}>
                  {s.label}　{fmt(point[s.field])}
                </div>
              ))}
            </div>
          </div>
        )}
      </div>
    </Panel>
  )
}

function Metric({
  title,
  value,
  extra,
  icon,
  color,
}: {
  title: ReactNode
  value: ReactNode
  extra: ReactNode
  icon: ReactNode
  color: string
}) {
  return (
    <div className={'metric ' + color}>
      <div className="spread">
        {title}
        <span className="metric-icon">{icon}</span>
      </div>
      <strong>{value}</strong>
      <small>{extra}</small>
    </div>
  )
}

export function Dashboard({
  stats: s,
  samples,
  messages,
}: {
  stats?: Stats
  samples: Sample[]
  messages: Packet[]
}) {
  const { devices } = useWorkspace()
  const failures = devices.filter((d) => d.error)
  const ring = s?.total ? (100 * s.online) / s.total : 0
  return (
    <>
      <Heading title="运行概览" description="查看终端在线情况、识别吞吐量与服务负载。">
        <Button href="#tasks" icon={<ListChecks size={16} />}>
          模拟任务
        </Button>
        <Button type="primary" href="#devices" icon={<Plus size={16} />}>
          管理设备
        </Button>
      </Heading>
      <div className="metrics">
        <Metric
          title="在线设备"
          color="teal"
          icon={<MonitorSmartphone />}
          value={
            <>
              {fmt(s?.online)}
              <em> / {fmt(s?.total)}</em>
            </>
          }
          extra={'MQTT 已连接　' + fmt(s?.connected)}
        />
        <Metric
          title="人员总数"
          color="blue"
          icon={<UsersRound />}
          value={fmt(s?.people)}
          extra={'运行任务　' + fmt(s?.running)}
        />
        <Metric
          title="识别记录"
          color="purple"
          icon={<ScanFace />}
          value={fmt(s?.records)}
          extra={'每秒新增　' + fmt(s?.rate)}
        />
        <Metric
          title={
            <Tooltip title="包括尚未发送、等待业务确认或等待重试的记录。">
              <span>待发送 / 待确认</span>
            </Tooltip>
          }
          color="orange"
          icon={<Clock3 />}
          value={fmt(s?.pending)}
          extra={'平均回执延迟　' + fmt(s?.latencyMs) + ' ms'}
        />
      </div>
      <div className="overview-grid">
        <Chart samples={samples} />
        <Panel
          title="设备在线率"
          extra={
            <a href="#devices">
              查看设备 <ArrowRight size={14} />
            </a>
          }
        >
          <div className="ring-wrap">
            <div className="ring" style={{ background: 'conic-gradient(#2572df ' + ring + '%, #eaf0f3 0)' }}>
              <div>
                <strong>{s?.total ? fmt(ring) + '%' : '—'}</strong>
                <small>在线率</small>
              </div>
            </div>
            <div className="summary">
              <div>
                <span>
                  <CheckCheck />
                  业务在线
                </span>
                <b>{fmt(s?.online)}</b>
              </div>
              <div>
                <span>
                  <Clock3 />
                  已连接待上线
                </span>
                <b>{s && fmt(Math.max(0, s.connected - s.online))}</b>
              </div>
              <div>
                <span>
                  <CircleAlert />
                  设备报错
                </span>
                <b>{failures.length}</b>
              </div>
            </div>
          </div>
        </Panel>
      </div>
      <Panel title="服务负载" className="resources">
        {[
          [<Cpu />, 'CPU', fmt(s?.cpu) + '%'],
          [<HardDrive />, '内存', bytes(s?.memory)],
          [<Database />, '数据库', bytes(s?.dbSize)],
          [<Layers />, '协程数', fmt(s?.goroutines)],
          [<Zap />, '网络流量', bytes(s?.bytes) + '/s'],
          [<Gauge />, '上报完成率', fmt(s?.success) + '%'],
        ].map(([icon, label, value]) => (
          <div key={String(label)}>
            <small>
              {icon}
              {label === '上报完成率' ? (
                <Tooltip title="最近 1000 条记录中，已发送或已确认的占比。仅本地记录不参与计算。">
                  <span>{label}</span>
                </Tooltip>
              ) : (
                label
              )}
            </small>
            <b>{value}</b>
          </div>
        ))}
      </Panel>
      {failures.length > 0 && (
        <Panel title={'设备异常 · ' + failures.length} extra={<a href="#devices">查看全部</a>}>
          {failures.slice(0, 3).map((d) => (
            <div className="failure" key={d.id}>
              <b>{d.id}</b>
              {d.error}
            </div>
          ))}
        </Panel>
      )}
      <Panel
        title="最近消息"
        extra={
          <a href="#messages">
            实时消息 <ArrowRight size={14} />
          </a>
        }
      >
        <PacketTable data={messages.slice(0, 5)} compact />
      </Panel>
    </>
  )
}

const flow = { in: '下行', out: '上行', event: '事件' }
function PacketTable({ data, compact }: { data: Packet[]; compact?: boolean }) {
  const [packet, setPacket] = useState<Packet>()
  let payload = packet?.payload || ''
  try {
    payload = JSON.stringify(JSON.parse(payload), null, 2)
  } catch {
    /* non-JSON event */
  }
  return (
    <>
      <Table
        size="middle"
        dataSource={data.map((p, i) => ({ ...p, key: i }))}
        scroll={{ x: 800 }}
        locale={{
          emptyText: (
            <NoData title="暂无匹配消息">{compact && <Button href="#devices">前往设备管理</Button>}</NoData>
          ),
        }}
        pagination={compact ? false : { defaultPageSize: 20, showTotal: (total) => '共 ' + total + ' 条' }}
        columns={[
          {
            title: '时间',
            width: 125,
            render: (_, p) => <Tooltip title={time(p.time)}>{time(p.time, 'HH:mm:ss.SSS')}</Tooltip>,
          },
          { title: '设备 ID', dataIndex: 'deviceId', width: 130, ellipsis: true },
          {
            title: '方向',
            width: 88,
            render: (_, p) => (
              <span className={'flow ' + p.direction}>
                {p.direction === 'in' && <ArrowDownLeft size={14} />}
                {p.direction === 'out' && <ArrowUpRight size={14} />}
                {flow[p.direction]}
              </span>
            ),
          },
          { title: '操作', dataIndex: 'operator', width: 165, ellipsis: true },
          { title: '主题', dataIndex: 'topic', ellipsis: true },
          { title: '消息内容', dataIndex: 'payload', ellipsis: true },
          {
            title: '',
            width: 68,
            render: (_, p) => (
              <Button size="small" type="link" onClick={() => setPacket(p)}>
                详情
              </Button>
            ),
          },
        ]}
      />
      <Drawer title="消息详情" size={560} open={!!packet} onClose={() => setPacket(undefined)}>
        {packet && (
          <>
            <h2>{packet.operator}</h2>
            <p>
              {time(packet.time)} · {packet.deviceId} · {flow[packet.direction]}
            </p>
            <code>{packet.topic}</code>
            <pre>{payload}</pre>
          </>
        )}
      </Drawer>
    </>
  )
}
export function Messages({
  messages,
  filter,
  setFilter,
}: {
  messages: Packet[]
  filter?: string
  setFilter: (value?: string) => void
}) {
  const [frozen, freeze] = useState<Packet[]>()
  const [search, setSearch] = useState('')
  const [direction, setDirection] = useState('全部')
  const data = (frozen || messages).filter(
    (p) =>
      (!filter || filter === p.deviceId) &&
      (direction === '全部' || flow[p.direction] === direction) &&
      [p.topic, p.operator, p.payload, p.deviceId].some((v) => v?.toLowerCase().includes(search.toLowerCase())),
  )
  return (
    <>
      <Heading title="实时消息" description="展示最近 300 条脱敏消息。暂停只影响当前页面的显示。">
        <Button
          icon={frozen ? <Play size={15} /> : <Pause size={15} />}
          onClick={() => freeze(frozen ? undefined : messages)}
        >
          {frozen ? '继续显示' : '暂停滚动'}
        </Button>
      </Heading>
      <Panel>
        <Space className="tools" wrap>
          <DeviceSelect
            placeholder="全部设备"
            value={filter}
            allowClear
            onChange={(v) => {
              freeze(undefined)
              setFilter(v as string)
            }}
          />
          <Segmented options={['全部', ...Object.values(flow)]} value={direction} onChange={setDirection} />
          <Input
            allowClear
            prefix={<Search size={15} />}
            placeholder="搜索主题、操作或内容"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </Space>
        <PacketTable data={data} />
      </Panel>
    </>
  )
}
