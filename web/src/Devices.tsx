import { useState } from 'react'
import {
  Alert,
  Button,
  Checkbox,
  Descriptions,
  Drawer,
  Dropdown,
  Form,
  Input,
  Select,
  Space,
  Switch,
  Table,
  Tooltip,
} from 'antd'
import { ChevronDown, Download, Play, Plus, Search, Square, Upload } from 'lucide-react'
import { api, type Config, type Device } from './api'
import {
  CSVInput,
  deviceStates,
  directions,
  fmt,
  Heading,
  NoData,
  NumberField,
  numberOptions,
  options,
  Panel,
  Refresh,
  required,
  Sheet,
  State,
  useAction,
  useWorkspace,
} from './ui'
import { ConfigForm } from './Library'
import { exportCSV, generateIDs, importCSV } from './csv'

function DeviceEditor({
  device,
  copy,
  done,
  close,
}: {
  device?: Device
  copy?: boolean
  done: () => void
  close: () => void
}) {
  const { templates, defaults, groups } = useWorkspace()
  const [form] = Form.useForm()
  const edit = !!device && !copy
  return (
    <Sheet<Device & { count: number }>
      title={device ? (copy ? '复制设备 · ' : '编辑设备 · ') + device.id : '创建设备'}
      form={form}
      initial={
        copy ? { ...device, id: '', name: '', count: 1 } : device || { config: defaults, count: 1, groupId: '' }
      }
      width={620}
      close={close}
      save={async (values) => {
        const { count, ...draft } = values
        const devices = generateIDs(draft.id.trim(), edit ? 1 : count).map((id) => ({
          ...draft,
          id,
          copyFrom: copy ? device?.id : undefined,
          name: count > 1 && draft.name ? draft.name + '-' + id : draft.name,
          templateId: device?.templateId || draft.templateId || '',
          config: { ...device?.config, ...draft.config },
        }))
        await api('devices', { devices, update: edit })
        done()
      }}
    >
      {copy && (
        <Alert
          type="info"
          showIcon
          title="复制分组和设备配置，不复制人员、记录或任务。更换 Broker 时请重新填写密码。"
        />
      )}
      <div className="pair">
        <Form.Item name="id" label={edit ? '设备 ID' : '起始设备 ID'} rules={required}>
          <Input disabled={edit} placeholder="例如 FRT-0001" maxLength={64} />
        </Form.Item>
        {!edit && <NumberField name="count" min={1} label="创建数量" note="批量创建时 ID 末尾数字依次递增" />}
        <Form.Item name="name" label="设备名称">
          <Input placeholder="留空使用设备 ID" />
        </Form.Item>
        <Form.Item name="groupId" label="设备分组">
          <Select
            options={[{ value: '', label: '未分组' }, ...groups.map((g) => ({ value: g.id, label: g.name }))]}
          />
        </Form.Item>
      </div>
      {!device && (
        <Form.Item name="templateId" label="套用模板">
          <Select
            allowClear
            placeholder="使用默认配置"
            options={templates.map((t) => ({ value: t.id, label: t.name }))}
            onChange={(value) =>
              form.setFieldValue('config', {
                ...defaults,
                ...templates.find((t) => t.id === value)?.config,
                password: '',
              })
            }
          />
        </Form.Item>
      )}
      <ConfigForm />
    </Sheet>
  )
}

function CSVEditor({ done, close }: { done: () => void; close: () => void }) {
  return (
    <Sheet<{ csv: string }>
      title="从 CSV 导入设备"
      submit="导入"
      close={close}
      save={async ({ csv }) => {
        await api('devices', { devices: importCSV(csv) })
        done()
      }}
    >
      <p>只创建新设备。必填列为 id，未指定的连接参数采用模板或默认值。</p>
      <p>可选列为 name、groupId、templateId、broker、ip、model、version、topic。</p>
      <CSVInput example={'id,name,broker\nFRT-001,测试终端,tcp://127.0.0.1:1883'} />
    </Sheet>
  )
}

function download(devices: Device[]) {
  const a = document.createElement('a')
  const url = URL.createObjectURL(new Blob(['\uFEFF', exportCSV(devices)], { type: 'text/csv;charset=utf-8' }))
  a.href = url
  a.download = 'frt-devices.csv'
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

function DeviceDetail({
  device: d,
  close,
  change,
}: {
  device: Device
  close: () => void
  change: (dialog: Dialog) => void
}) {
  const { groups, templates, select } = useWorkspace()
  const c = d.config
  return (
    <Drawer
      open
      title={'设备详情 · ' + d.id}
      size={560}
      onClose={close}
      extra={
        <Button type="primary" onClick={() => change({ mode: 'edit', device: d })}>
          编辑配置
        </Button>
      }
    >
      <Space wrap className="detail-buttons">
        <Button href="#people" onClick={() => select(d.id)}>
          人员库
        </Button>
        <Button href={'#records?deviceId=' + d.id}>识别调试</Button>
        <Button href={'#tasks?deviceId=' + d.id}>模拟任务</Button>
        <Button href={'#messages?deviceId=' + d.id}>实时消息</Button>
        <Button onClick={() => change({ mode: 'copy', device: d })}>复制设备</Button>
      </Space>
      {d.error && <Alert showIcon type="error" title={d.error} />}
      <Descriptions
        column={1}
        size="small"
        bordered
        items={[
          { label: '名称', children: d.name },
          { label: '状态', children: <State value={d.state} /> },
          { label: '人员', children: fmt(d.persons) },
          { label: '分组', children: groups.find((g) => g.id === d.groupId)?.name || '未分组' },
          { label: '配置模板', children: templates.find((t) => t.id === d.templateId)?.name || '—' },
          { label: '型号 / 版本', children: c.model + ' / ' + c.version },
          { label: 'IP', children: c.ip },
          { label: 'Broker', children: c.broker },
          { label: '设备主题', children: c.topic.replaceAll('{ID}', d.id) },
          { label: '上线主题', children: c.onlineTopic },
          { label: '心跳主题', children: c.heartbeatTopic },
          { label: '心跳间隔', children: c.heartbeat + ' 秒' },
          { label: 'QoS', children: c.qos },
          { label: '通行方向', children: directions[c.direction] },
          { label: '记录上传', children: ['关闭', '带图', '不带图'][c.upload] },
          { label: '断点续传', children: c.resume ? '启用' : '关闭' },
        ]}
      />
    </Drawer>
  )
}

const fields = {
  broker: 'Broker 地址',
  heartbeat: '心跳间隔（秒）',
  qos: 'QoS',
  direction: '通行方向',
  upload: '记录上传',
  stranger: '陌生人抓拍',
  resume: '断点续传',
  threshold: '识别阈值',
  delayMs: '响应延迟（毫秒）',
  rebootMs: '重启耗时（毫秒）',
}
type Field = keyof typeof fields
function PartialEditor({ ids, done, close }: { ids: string[]; done: () => void; close: () => void }) {
  const { defaults } = useWorkspace()
  const [form] = Form.useForm()
  const keys: Field[] = Form.useWatch('keys', form) || []
  return (
    <Sheet<{ keys: Field[]; config: Config }>
      title={'修改部分配置 · ' + ids.length + ' 台'}
      form={form}
      initial={{ config: defaults }}
      submit="确认应用"
      close={close}
      save={async (values) => {
        const config = Object.fromEntries(values.keys.map((key) => [key, values.config[key]]))
        await api('devices/action', { ids, action: 'configure', config })
        done()
      }}
    >
      <Alert type="warning" showIcon title="仅覆盖选中项，可能触发设备重连。更换 Broker 后请核对登录信息。" />
      <Form.Item name="keys" label="选择配置项" rules={required}>
        <Select mode="multiple" options={options(fields)} />
      </Form.Item>
      {(keys.includes('resume') || keys.includes('upload')) && (
        <p>使用平台核验的设备必须同时启用断点续传和记录上传。</p>
      )}
      {keys.map((key) => {
        const props = { name: ['config', key], label: fields[key] }
        const choices: { value: string | number; label: string }[] | null =
          key === 'direction'
            ? options(directions)
            : key === 'upload'
              ? numberOptions({ 0: '关闭', 1: '带图', 2: '不带图' })
              : null
        if (choices)
          return (
            <Form.Item key={key} name={props.name} label={props.label} rules={required}>
              <Select options={choices} />
            </Form.Item>
          )
        if (key === 'broker')
          return (
            <Form.Item key={key} name={props.name} label={props.label} rules={required}>
              <Input />
            </Form.Item>
          )
        if (key === 'resume' || key === 'stranger')
          return (
            <Form.Item key={key} name={props.name} label={props.label} valuePropName="checked">
              <Switch />
            </Form.Item>
          )
        return (
          <NumberField
            key={key}
            name={props.name}
            label={props.label}
            min={key === 'heartbeat' ? 1 : 0}
            max={key === 'heartbeat' ? 65535 : key === 'qos' ? 2 : key === 'threshold' ? 100 : 600000}
          />
        )
      })}
    </Sheet>
  )
}

const bulkTitles = { start: '启动设备', move: '移动分组', configure: '应用配置模板' }
type Dialog =
  'new' | 'csv' | 'patch' | keyof typeof bulkTitles | { mode: 'detail' | 'edit' | 'copy'; device: Device }

export default function Devices() {
  const { devices, groups, templates, defaults, refresh, select } = useWorkspace()
  const [dialog, show] = useState<Dialog>()
  const [query, setQuery] = useState('')
  const [group, setGroup] = useState<string>()
  const [state, setState] = useState<string>()
  const [errors, setErrors] = useState(false)
  const [ids, setIds] = useState<string[]>([])
  const [single, setSingle] = useState<string>()
  const close = () => {
    show(undefined)
    setSingle(undefined)
  }
  const done = () => {
    refresh()
    setIds([])
  }
  const { run, busy } = useAction(done)
  const rows = devices.filter(
    (d) =>
      (!errors || d.error) &&
      (group === undefined || d.groupId === group) &&
      (!state || state === d.state) &&
      [d.name, d.id, d.config.broker].some((v) => v.toLowerCase().includes(query.toLowerCase())),
  )
  const selected = new Set(ids)
  const targets = single ? [single] : ids
  const menu = [
    { key: 'move', label: '移动分组' },
    { key: 'configure', label: '应用模板' },
    { key: 'patch', label: '修改部分配置' },
    { key: 'reboot', label: '重启设备' },
    { key: 'delete', label: '删除设备', danger: true },
  ]
  function action(key: string, id?: string) {
    if (key === 'copy') {
      const device = devices.find((d) => d.id === id)
      if (device) show({ mode: 'copy', device })
      return
    }
    if (key in bulkTitles || key === 'patch') {
      setSingle(id)
      show(key as keyof typeof bulkTitles)
      return
    }
    const batch = id ? [id] : ids
    const name = id || batch.length + ' 台设备'
    const title =
      key === 'delete'
        ? '删除 ' + name + ' 及关联数据？此操作无法撤销。'
        : (key === 'stop' ? '停止 ' : '重启 ') + name + '？'
    run('devices/action', { action: key, ids: batch }, title, key === 'delete')
  }
  return (
    <>
      <Heading
        title="设备管理"
        description={
          '共 ' +
          fmt(devices.length) +
          ' 台设备，' +
          fmt(devices.filter((d) => d.state === 'online').length) +
          ' 台在线'
        }
      >
        <Button icon={<Upload size={16} />} onClick={() => show('csv')}>
          导入 CSV
        </Button>
        <Button
          icon={<Download size={16} />}
          disabled={!ids.length && !rows.length}
          onClick={() => download(ids.length ? devices.filter((d) => selected.has(d.id)) : rows)}
        >
          {ids.length ? '导出所选' : '导出列表'}
        </Button>
        <Button type="primary" icon={<Plus size={16} />} disabled={!defaults} onClick={() => show('new')}>
          创建设备
        </Button>
      </Heading>
      <Panel>
        <Space className="tools" wrap>
          <Input
            allowClear
            prefix={<Search size={15} />}
            placeholder="设备 ID、名称或 Broker"
            onChange={(e) => setQuery(e.target.value)}
          />
          <Select
            placeholder="全部分组"
            allowClear
            className="filter"
            onChange={setGroup}
            options={[{ label: '未分组', value: '' }, ...groups.map((g) => ({ label: g.name, value: g.id }))]}
          />
          <Select
            placeholder="全部状态"
            className="filter"
            allowClear
            onChange={setState}
            options={options(deviceStates)}
          />
          <Checkbox checked={errors} onChange={(e) => setErrors(e.target.checked)}>
            仅异常
          </Checkbox>
          <Refresh reload={refresh} />
        </Space>
        <Space className="selection" wrap>
          已选 {ids.length} 台
          <Button size="small" type="link" onClick={() => setIds(rows.map((d) => d.id))}>
            全选筛选结果（{rows.length}）
          </Button>
          {ids.length > 0 && (
            <Button size="small" type="link" onClick={() => setIds([])}>
              清空
            </Button>
          )}
          <Button
            disabled={!ids.length || busy}
            size="small"
            icon={<Play size={13} />}
            onClick={() => action('start')}
          >
            启动
          </Button>
          <Button
            disabled={!ids.length || busy}
            size="small"
            icon={<Square size={13} />}
            onClick={() => action('stop')}
          >
            停止
          </Button>
          <Dropdown disabled={!ids.length || busy} menu={{ items: menu, onClick: ({ key }) => action(key) }}>
            <Button size="small">
              更多操作 <ChevronDown size={13} />
            </Button>
          </Dropdown>
        </Space>
        <Table<Device>
          size="middle"
          rowKey="id"
          dataSource={rows}
          scroll={{ x: 1080 }}
          rowSelection={{
            selectedRowKeys: ids,
            preserveSelectedRowKeys: true,
            onChange: (keys) => setIds(keys as string[]),
          }}
          pagination={{ defaultPageSize: 20, showSizeChanger: true, showTotal: (n) => '共 ' + n + ' 台' }}
          locale={{
            emptyText: (
              <NoData title={devices.length ? '没有匹配的设备' : '还没有设备，可以批量创建或从 CSV 导入'} />
            ),
          }}
          columns={[
            {
              title: '设备 / ID',
              width: 170,
              ellipsis: true,
              render: (_, d) => (
                <>
                  <button className="name-link" onClick={() => show({ mode: 'detail', device: d })}>
                    {d.name}
                  </button>
                  <small className="sub">{d.id}</small>
                </>
              ),
            },
            { title: '状态', width: 140, render: (_, d) => <State value={d.state} /> },
            {
              title: '分组',
              width: 110,
              ellipsis: true,
              render: (_, d) => groups.find((g) => g.id === d.groupId)?.name || '未分组',
            },
            { title: '人员', dataIndex: 'persons', width: 90, sorter: (a, b) => a.persons - b.persons },
            { title: 'Broker', dataIndex: ['config', 'broker'], ellipsis: true },
            {
              title: '最近错误',
              ellipsis: true,
              render: (_, d) =>
                d.error ? (
                  <Tooltip title={d.error}>
                    <span className="error">{d.error}</span>
                  </Tooltip>
                ) : (
                  '—'
                ),
            },
            {
              title: '操作',
              width: 229,
              fixed: 'end',
              render: (_, d) => (
                <Space size={2}>
                  <Button size="small" type="link" onClick={() => action(d.enabled ? 'stop' : 'start', d.id)}>
                    {d.enabled ? '停止' : '启动'}
                  </Button>
                  <Button size="small" type="link" onClick={() => show({ mode: 'edit', device: d })}>
                    编辑
                  </Button>
                  <Button size="small" type="link" href="#people" onClick={() => select(d.id)}>
                    人员
                  </Button>
                  <Dropdown
                    menu={{
                      items: [{ key: 'copy', label: '复制设备' }, ...menu],
                      onClick: ({ key }) => action(key, d.id),
                    }}
                  >
                    <Button size="small" type="link">
                      更多 <ChevronDown size={13} />
                    </Button>
                  </Dropdown>
                </Space>
              ),
            },
          ]}
        />
      </Panel>
      {typeof dialog === 'object' && dialog.mode === 'detail' && (
        <DeviceDetail
          device={devices.find((d) => d.id === dialog.device.id) || dialog.device}
          close={close}
          change={show}
        />
      )}
      {(dialog === 'new' || (typeof dialog === 'object' && dialog.mode !== 'detail')) && (
        <DeviceEditor
          device={dialog === 'new' ? undefined : dialog.device}
          copy={typeof dialog === 'object' && dialog.mode === 'copy'}
          close={close}
          done={done}
        />
      )}
      {dialog === 'patch' && <PartialEditor ids={targets} done={done} close={close} />}
      {dialog === 'csv' && <CSVEditor close={close} done={done} />}
      {typeof dialog === 'string' && dialog in bulkTitles && (
        <Sheet<object>
          close={close}
          title={bulkTitles[dialog as keyof typeof bulkTitles] + ' · ' + targets.length + ' 台'}
          initial={{ rate: 20, groupId: '' }}
          submit="确认"
          save={async (v) => {
            await api('devices/action', { ids: targets, action: dialog, ...v })
            done()
          }}
        >
          {dialog === 'start' && <NumberField name="rate" min={1} label="上线速率（台 / 秒）" />}
          {dialog === 'move' && (
            <Form.Item label="目标分组" name="groupId">
              <Select
                options={[{ value: '', label: '未分组' }, ...groups.map((g) => ({ value: g.id, label: g.name }))]}
              />
            </Form.Item>
          )}
          {dialog === 'configure' && (
            <>
              <Alert showIcon type="warning" title="应用模板将覆盖所选设备的现有配置。" />
              <Form.Item label="配置模板" name="templateId" rules={required}>
                <Select options={templates.map((t) => ({ label: t.name, value: t.id }))} />
              </Form.Item>
              {!templates.length && <a href="#library">前往创建模板</a>}
            </>
          )}
        </Sheet>
      )}
    </>
  )
}
