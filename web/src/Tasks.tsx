import { useState } from 'react'
import {
  Alert,
  Button,
  Checkbox,
  DatePicker,
  Form,
  Input,
  Progress,
  Radio,
  Select,
  Space,
  Table,
  TimePicker,
  Tooltip,
} from 'antd'
import { Copy, Pause, Pencil, Play, Plus, Square, Trash2 } from 'lucide-react'
import dayjs, { type Dayjs } from 'dayjs'
import { api, useData, type Task } from './api'
import {
  DeviceSelect,
  directions,
  fmt,
  Heading,
  LoadError,
  NoData,
  NumberField,
  options,
  Panel,
  Refresh,
  required,
  Sheet,
  State,
  Targets,
  taskStates,
  time,
  useAction,
  useWorkspace,
} from './ui'
import { PersonPicker } from './Records'

const modes = { sequence: '顺序循环', shuffle: '随机洗牌', random: '随机抽取' }
const presets = [
  { label: '普通门禁', minMs: 10000, maxMs: 60000 },
  { label: '闸机通行', minMs: 1000, maxMs: 3000 },
  { label: '高峰通道', minMs: 300, maxMs: 1000 },
]
type Draft = Partial<Task> & { ids: string[]; schedule?: [Dayjs, Dayjs]; daily?: [Dayjs, Dayjs] }
type Editor = { task?: Task; copy?: boolean }
function TaskEditor({
  close,
  done,
  deviceId,
  task,
  copy,
}: Editor & { close: () => void; done: () => void; deviceId?: string }) {
  const [form] = Form.useForm()
  const ids = Form.useWatch('ids', form)
  const edit = task && !copy
  const title = edit ? '编辑模拟任务' : copy ? '复制模拟任务' : '新建模拟任务'
  return (
    <Sheet<Draft>
      form={form}
      title={title}
      width={600}
      submit={edit ? '更新并重启' : '创建并启动'}
      close={close}
      initial={{
        ids: deviceId ? [deviceId] : [],
        mode: 'sequence',
        minMs: 1000,
        maxMs: 3000,
        staggerMs: 0,
        limit: 0,
        once: false,
        success: 100,
        picture: 100,
        offline: false,
        direction: '',
        ...task,
        name: copy ? task?.name + ' 副本' : task?.name,
        schedule:
          task?.start || task?.end
            ? [task.start ? dayjs(task.start) : null, task.end ? dayjs(task.end) : null]
            : undefined,
        daily:
          task?.dailyStart && task.dailyEnd
            ? [dayjs('2000-01-01 ' + task.dailyStart), dayjs('2000-01-01 ' + task.dailyEnd)]
            : undefined,
      }}
      save={async ({ ids, schedule, daily, ...draft }) => {
        if (draft.maxMs! < draft.minMs!) throw new Error('最长间隔不能小于最短间隔')
        await api('tasks', {
          ids: edit ? [task.deviceId] : ids,
          task: {
            ...draft,
            id: edit ? task.id : undefined,
            customIds: draft.customIds || [],
            start: schedule?.[0]?.toISOString(),
            end: schedule?.[1]?.toISOString(),
            dailyStart: daily?.[0]?.format('HH:mm'),
            dailyEnd: daily?.[1]?.format('HH:mm'),
          },
        })
        done()
      }}
    >
      <Form.Item name="name" label="任务名称" rules={required}>
        <Input placeholder="例如 南门早高峰" />
      </Form.Item>
      {edit ? (
        <Alert type="warning" showIcon title={'将重置设备 ' + task.deviceId + ' 的任务进度并重新启动。'} />
      ) : (
        <Targets />
      )}
      <Form.Item
        name="customIds"
        label="人员范围"
        tooltip="可搜索第一台设备上的人员，或粘贴逗号分隔的编号。各设备按同一批编号查找。"
      >
        <PersonPicker many deviceId={edit ? task.deviceId : ids?.[0]} />
      </Form.Item>
      <div className="pair">
        <Form.Item name="mode" label="选人方式">
          <Select options={options(modes)} />
        </Form.Item>
        <Form.Item name="direction" label="方向">
          <Select options={options({ '': '跟随设备', ...directions })} />
        </Form.Item>
      </div>
      <h3>通行场景</h3>
      <Space wrap className="presets">
        {presets.map(({ label, minMs, maxMs }) => (
          <Button key={label} onClick={() => form.setFieldsValue({ minMs, maxMs })}>
            {label} · {minMs / 1000}–{maxMs / 1000}s
          </Button>
        ))}
      </Space>
      <div className="pair">
        <NumberField name="minMs" label="最短间隔（毫秒）" min={1} max={86400000} />
        <NumberField name="maxMs" label="最长间隔（毫秒）" min={1} max={86400000} />
        <NumberField name="success" label="成功比例（%）" max={100} />
        <NumberField name="picture" label="带图比例（%）" max={100} />
        <NumberField name="staggerMs" label="随机错峰上限（毫秒）" max={86400000} />
        <NumberField name="limit" label="每台次数（0 为不限）" />
      </div>
      <Form.Item name="once" valuePropName="checked">
        <Checkbox>仅执行一轮</Checkbox>
      </Form.Item>
      <h3>运行计划</h3>
      <Form.Item name="schedule" label="起止时间（可选）">
        <DatePicker.RangePicker showTime allowEmpty={[true, true]} placeholder={['立即开始', '不限结束时间']} />
      </Form.Item>
      <Form.Item name="daily" label="每日时段（可选）">
        <TimePicker.RangePicker format="HH:mm" order={false} />
      </Form.Item>
      <Form.Item name="offline" label="设备离线时">
        <Radio.Group
          options={[
            { label: '暂停生成', value: false },
            { label: '生成待补报记录', value: true },
          ]}
        />
      </Form.Item>
    </Sheet>
  )
}

const actions = [
  { key: 'start', label: '启动 / 恢复', icon: Play },
  { key: 'pause', label: '暂停', icon: Pause },
  { key: 'stop', label: '停止', icon: Square },
  { key: 'delete', label: '删除', icon: Trash2 },
]
export default function Tasks({ initialDevice }: { initialDevice?: string }) {
  const { devices, active } = useWorkspace()
  const [editor, show] = useState<Editor>()
  const [device, setDevice] = useState(initialDevice)
  const [state, setState] = useState<string>()
  const [ids, choose] = useState<number[]>([])
  const [query, search] = useState('')
  const source = useData<Task[]>('tasks', 3000)
  const { run, busy } = useAction(() => {
    choose([])
    source.reload()
  })
  const rows = (source.data || []).filter(
    (t) =>
      (!state || t.state === state) &&
      (!device || t.deviceId === device) &&
      t.name.toLowerCase().includes(query.toLowerCase()),
  )
  function buttons(task?: Task) {
    const selected = task ? [task.id] : ids
    return actions.map((a) => {
      const danger = a.key === 'delete'
      const hide =
        task &&
        (task.state === 'running'
          ? a.key === 'start'
          : a.key === 'pause' || (a.key === 'stop' && task.state !== 'paused'))
      if (hide) return null
      const title = danger || a.key === 'stop' ? '确认' + a.label + ' ' + selected.length + ' 个任务？' : undefined
      return (
        <Tooltip title={a.label} key={a.key}>
          <Button
            aria-label={a.label}
            size="small"
            type={task ? 'text' : 'default'}
            icon={<a.icon size={14} />}
            disabled={!selected.length || busy}
            danger={danger}
            onClick={() => run('tasks/action', { action: a.key, ids: selected }, title, danger)}
          >
            {!task && a.label}
          </Button>
        </Tooltip>
      )
    })
  }
  return (
    <>
      <Heading title="模拟任务" description="每台目标设备独立运行，同一设备可同时执行多个任务。">
        <Button type="primary" icon={<Plus size={16} />} disabled={!devices.length} onClick={() => show({})}>
          新建任务
        </Button>
      </Heading>
      <Panel>
        <Space className="tools" wrap>
          <Input placeholder="搜索任务名称" allowClear onChange={(e) => search(e.target.value)} />
          <DeviceSelect
            placeholder="全部设备"
            value={device}
            allowClear
            onChange={(id) => setDevice(id as string)}
          />
          <Select
            className="filter"
            placeholder="全部状态"
            allowClear
            onChange={setState}
            options={options(taskStates)}
          />
          <Refresh {...source} />
        </Space>
        <Space className="selection" wrap>
          已选 {ids.length} 项
          <Button type="link" size="small" onClick={() => choose(rows.map((t) => t.id))}>
            全选筛选结果（{rows.length}）
          </Button>
          {ids.length > 0 && (
            <Button type="link" size="small" onClick={() => choose([])}>
              清空
            </Button>
          )}
          {buttons()}
        </Space>
        <LoadError error={source.error} retry={source.reload} />
        <Table<Task>
          size="middle"
          dataSource={rows}
          rowKey="id"
          scroll={{ x: 1050 }}
          loading={source.loading}
          rowSelection={{ selectedRowKeys: ids, onChange: (keys) => choose(keys as number[]) }}
          pagination={{ defaultPageSize: 20, showSizeChanger: true, showTotal: (n) => '共 ' + n + ' 项' }}
          locale={{ emptyText: <NoData title={devices.length ? '暂无符合条件的任务' : '请先创建设备'} /> }}
          expandable={{
            expandedRowRender: (t) => (
              <div className="details">
                <span>人员范围　{t.customIds?.length ? t.customIds.join('、') : '全部人员'}</span>
                <span>通行方向　{directions[t.direction as keyof typeof directions] || '跟随设备'}</span>
                <span>成功比例　{t.success}%</span>
                <span>带图比例　{t.picture}%</span>
                <span>
                  起止时间　{time(t.start)} 至 {time(t.end)}
                </span>
                <span>每日时段　{t.dailyStart ? t.dailyStart + ' 至 ' + t.dailyEnd : '全天'}</span>
                <span>离线策略　{t.offline ? '生成待补报记录' : '暂停生成'}</span>
                <span>错峰间隔　{t.staggerMs} ms</span>
                {t.error && <span className="error">{t.error}</span>}
              </div>
            ),
          }}
          columns={[
            {
              title: '任务名称 / 编号',
              ellipsis: true,
              render: (_, t) => (
                <>
                  <b>{t.name}</b>
                  <small className="sub">#{t.id}</small>
                </>
              ),
            },
            { title: '设备 ID', dataIndex: 'deviceId', ellipsis: true },
            { title: '状态', width: 109, render: (_, t) => <State value={t.state} labels={taskStates} /> },
            {
              title: '选人 / 间隔',
              width: 156,
              render: (_, t) => (
                <>
                  {modes[t.mode]}
                  <small className="sub">
                    {t.minMs}–{t.maxMs} ms
                  </small>
                </>
              ),
            },
            {
              title: '执行进度',
              width: 154,
              render: (_, t) => (
                <>
                  {fmt(t.count)} / {t.limit || (t.once ? '一轮' : '不限')}
                  {t.limit > 0 && (
                    <Progress percent={Math.min(100, (100 * t.count) / t.limit)} size="small" showInfo={false} />
                  )}
                </>
              ),
            },
            {
              title: '失败 / 最近错误',
              ellipsis: true,
              render: (_, t) => (
                <>
                  {t.failed}
                  {t.error && (
                    <Tooltip title={t.error}>
                      <small className="error sub">{t.error}</small>
                    </Tooltip>
                  )}
                </>
              ),
            },
            {
              title: '操作',
              width: 178,
              fixed: 'end',
              render: (_, t) => (
                <Space size={3}>
                  <Tooltip title="编辑任务">
                    <Button
                      size="small"
                      type="text"
                      aria-label="编辑任务"
                      icon={<Pencil size={14} />}
                      onClick={() => show({ task: t })}
                    />
                  </Tooltip>
                  <Tooltip title="复制任务">
                    <Button
                      size="small"
                      type="text"
                      aria-label="复制任务"
                      icon={<Copy size={14} />}
                      onClick={() => show({ task: t, copy: true })}
                    />
                  </Tooltip>
                  {buttons(t)}
                </Space>
              ),
            },
          ]}
        />
      </Panel>
      {editor && (
        <TaskEditor
          {...editor}
          deviceId={editor.task?.deviceId || device || active}
          close={() => show(undefined)}
          done={source.reload}
        />
      )}
    </>
  )
}
