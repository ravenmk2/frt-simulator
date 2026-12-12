import { useState } from 'react'
import {
  Alert,
  App,
  Button,
  DatePicker,
  Form,
  Input,
  Modal,
  Radio,
  Select,
  Space,
  Switch,
  Table,
  Tooltip,
  Typography,
} from 'antd'
import { FileJson, ScanFace } from 'lucide-react'
import type { Dayjs } from 'dayjs'
import { api, errorText, query, useData, type Page, type Person, type Recognition } from './api'
import {
  DeviceSelect,
  directions,
  fmt,
  Heading,
  LoadError,
  NoData,
  NumberField,
  numberOptions,
  options,
  Panel,
  Photo,
  PhotoInput,
  Refresh,
  required,
  Sheet,
  State,
  statuses,
  time,
  useAction,
  useWorkspace,
} from './ui'

export function PersonPicker({
  deviceId,
  many,
  value,
  onChange,
  selected,
}: {
  deviceId?: string
  many?: boolean
  value?: string | string[]
  onChange?: (id: string | string[]) => void
  selected?: Person
}) {
  const [q, set] = useState('')
  const { data, loading, error } = useData<Page<Person>>(
    deviceId ? 'people' + query({ deviceId, q, page: 1, size: 100 }) : undefined,
  )
  const people = data?.items || []
  const list = selected && !people.some((p) => p.customId === selected.customId) ? [selected, ...people] : people
  return (
    <Select
      showSearch={{ filterOption: false, onSearch: set }}
      mode={many ? 'tags' : undefined}
      loading={loading}
      allowClear
      placeholder={many ? '留空选择全部，或输入人员编号' : '搜索人员编号或姓名'}
      maxTagCount={5}
      value={value}
      onChange={onChange}
      tokenSeparators={many ? [',', '，', '\n'] : undefined}
      options={list.map((p) => ({ value: p.customId, label: p.name + ' · ' + p.customId }))}
      notFoundContent={error || '暂无人员'}
    />
  )
}

type Draft = {
  deviceId: string
  stranger: boolean
  customId?: string
  time?: Dayjs
  pictureMode: string
  pic?: string
  status: number
}
export function recognitionBody({ stranger, pictureMode, customId, time, pic, ...draft }: Draft) {
  return {
    ...draft,
    customId: stranger ? '' : customId,
    time: time?.toISOString(),
    picture: pictureMode === 'auto' ? undefined : pictureMode !== 'none',
    pic: pictureMode === 'custom' ? pic : undefined,
  }
}
export function RecognitionForm({
  deviceId,
  person,
  done,
  close,
}: {
  deviceId?: string
  person?: Person
  done: (record: Recognition) => void
  close: () => void
}) {
  const { devices } = useWorkspace()
  const [form] = Form.useForm()
  const { message } = App.useApp()
  const [preview, setPreview] = useState('')
  const [loading, setLoading] = useState(false)
  async function inspect() {
    const values = await form.validateFields().catch(() => undefined)
    if (!values) return
    setLoading(true)
    try {
      const payload = await api('recognize/preview', recognitionBody(values))
      setPreview(JSON.stringify(payload, null, 2))
    } catch (e) {
      void message.error(errorText(e))
    } finally {
      setLoading(false)
    }
  }
  const current = Form.useWatch('deviceId', form)
  const stranger = Form.useWatch('stranger', form)
  const picture = Form.useWatch('pictureMode', form)
  const device = devices.find((d) => d.id === current)
  return (
    <Sheet<Draft>
      title="模拟单次识别"
      submit="生成识别记录"
      close={close}
      form={form}
      initial={{
        deviceId,
        customId: person?.customId,
        stranger: false,
        status: 0,
        direction: '',
        similarity: 0,
        pictureMode: 'auto',
      }}
      save={async (draft) => {
        const record = await api<Recognition>('recognize', recognitionBody(draft))
        done(record)
      }}
    >
      <Form.Item name="deviceId" label="模拟设备" rules={required}>
        <DeviceSelect onChange={() => form.resetFields(['customId'])} disabled={!!person} />
      </Form.Item>
      {device && device.state !== 'online' && (
        <>
          <Alert type="warning" showIcon title="当前设备未上线，可选择离线生成。" />
          <Form.Item name="offline" label="离线生成待补报记录" valuePropName="checked">
            <Switch />
          </Form.Item>
        </>
      )}
      <Form.Item name="stranger" label="识别对象">
        <Radio.Group
          disabled={!!person}
          onChange={() => {
            if (picture === 'person') form.setFieldValue('pictureMode', 'auto')
          }}
          options={[
            { label: '库内人员', value: false },
            { label: '陌生人抓拍', value: true },
          ]}
        />
      </Form.Item>
      {!stranger && (
        <>
          <Form.Item name="customId" label="人员" rules={required}>
            <PersonPicker deviceId={current} selected={person} />
          </Form.Item>
          <div className="pair">
            <Form.Item name="status" label="识别结果">
              <Select options={numberOptions({ 0: '自动判断', ...statuses })} />
            </Form.Item>
            <NumberField name="similarity" label="相似度（0 表示随机）" max={100} decimal />
          </div>
        </>
      )}
      <div className="pair">
        <Form.Item name="direction" label="通行方向">
          <Select options={options({ '': '跟随设备', ...directions })} />
        </Form.Item>
        <Form.Item name="time" label="识别时间">
          <DatePicker showTime placeholder="设备当前时间" />
        </Form.Item>
      </div>
      <Form.Item name="pictureMode" label="记录图片">
        <Radio.Group
          options={options({
            auto: '跟随设备',
            none: '不带图',
            ...(!stranger ? { person: '人员照片' } : {}),
            custom: '指定图片',
          })}
        />
      </Form.Item>
      {picture === 'custom' && (
        <Form.Item name="pic" preserve={false} rules={required}>
          <PhotoInput />
        </Form.Item>
      )}
      <Button icon={<FileJson size={16} />} onClick={inspect} loading={loading}>
        预览上报报文
      </Button>
      <Modal
        title="上报报文预览"
        open={!!preview}
        onCancel={() => setPreview('')}
        width={660}
        footer={<Typography.Text copyable={{ text: preview }}>复制报文</Typography.Text>}
      >
        <p>记录 ID 与图片使用占位符。随机相似度与时间以实际发送为准。</p>
        <pre>{preview}</pre>
      </Modal>
    </Sheet>
  )
}

const delivery = {
  queued: ['待发送', '记录尚未发送，将在设备上线且启用上传时发送。'],
  pending: ['待确认', '记录已尝试发送，正在等待业务确认或重新发送。'],
  sent: ['已发送', '发送时未启用断点续传，无需等待业务确认。'],
  acked: ['已确认', '平台已返回业务确认。'],
  local: ['仅本地', '生成记录时未启用该类型的上传。'],
}
export function DeliveryState({ state, attempts }: Pick<Recognition, 'state' | 'attempts'>) {
  const key = state === 'pending' && !attempts ? 'queued' : state
  const [label, hint] = delivery[key as keyof typeof delivery] ?? [state, '']
  return (
    <Tooltip title={hint}>
      <span>
        <State value={state} labels={{ [state]: label }} />
      </span>
    </Tooltip>
  )
}

export default function Records({ initialDevice }: { initialDevice?: string }) {
  const { devices, active } = useWorkspace()
  const [deviceId, set] = useState(initialDevice)
  const [text, setText] = useState('')
  const [q, search] = useState('')
  const [open, show] = useState(false)
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(20)
  const [live, watch] = useState(true)
  const source = useData<Page<Recognition>>(
    'records' + query({ deviceId: deviceId || '', page, size, q }),
    live && page === 1 ? 3000 : 0,
  )
  const { run, busy } = useAction(source.reload)
  const online = new Set(devices.filter((d) => d.state === 'online').map((d) => d.id))
  return (
    <>
      <Heading title="识别调试" description="模拟单次识别或陌生人抓拍，追踪上报和回执。">
        <Button type="primary" icon={<ScanFace size={16} />} disabled={!devices.length} onClick={() => show(true)}>
          模拟识别
        </Button>
      </Heading>
      <Panel>
        <Space className="tools" wrap>
          <DeviceSelect
            placeholder="全部设备"
            allowClear
            value={deviceId}
            onChange={(v) => {
              set(v as string)
              setPage(1)
            }}
          />
          <Input.Search
            allowClear
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder="姓名或人员编号"
            onSearch={(v) => {
              search(v)
              setPage(1)
            }}
          />
          <Switch checked={live} onChange={watch} size="small" aria-label="首页自动刷新" /> 首页自动刷新
          <Refresh {...source} />
        </Space>
        <LoadError error={source.error} retry={source.reload} />
        <Table<Recognition>
          rowKey="id"
          size="middle"
          dataSource={source.data?.items || []}
          scroll={{ x: 1270 }}
          loading={source.loading}
          locale={{ emptyText: <NoData title="暂无识别记录" /> }}
          pagination={{
            current: page,
            pageSize: size,
            total: source.data?.total,
            showTotal: (n) => '共 ' + n + ' 条',
            showSizeChanger: true,
            onChange: (p, s) => {
              setPage(p)
              setSize(s)
            },
          }}
          columns={[
            { title: '记录 ID', width: 93, dataIndex: 'id' },
            { title: '识别时间', width: 179, render: (_, r) => time(r.time) },
            { title: '设备 ID', width: 128, ellipsis: true, dataIndex: 'deviceId' },
            { title: '照片', width: 69, render: (_, r) => <Photo hash={r.blob} /> },
            {
              title: '人员 / 编号',
              ellipsis: true,
              render: (_, r) =>
                r.kind === 'snap' ? (
                  '陌生人'
                ) : (
                  <>
                    {r.name || '—'}
                    <small className="sub">{r.customId}</small>
                  </>
                ),
            },
            { title: '方向', width: 73, render: (_, r) => directions[r.direction] },
            {
              title: '结果',
              width: 99,
              render: (_, r) => <State value={String(r.status)} labels={{ ...statuses, 3: '抓拍' }} />,
            },
            { title: '相似度', width: 92, render: (_, r) => (r.kind === 'snap' ? '—' : fmt(r.similarity, 2)) },
            {
              title: '上报状态',
              width: 108,
              render: (_, r) => <DeliveryState state={r.state} attempts={r.attempts} />,
            },
            { title: '尝试次数', width: 93, dataIndex: 'attempts' },
            { title: '回执延迟', width: 101, render: (_, r) => (r.state === 'acked' ? r.latencyMs + ' ms' : '—') },
            {
              title: '操作',
              width: 80,
              fixed: 'end',
              render: (_, r) => (
                <Button
                  type="link"
                  size="small"
                  disabled={busy || !online.has(r.deviceId) || r.state === 'pending'}
                  onClick={() =>
                    run('records/replay', { deviceId: r.deviceId, id: r.id }, '重新上报记录 #' + r.id + '？')
                  }
                >
                  重推
                </Button>
              ),
            },
          ]}
        />
      </Panel>
      {open && (
        <RecognitionForm
          deviceId={deviceId || active}
          close={() => show(false)}
          done={(record) => {
            if (deviceId) set(record.deviceId)
            setText('')
            search('')
            setPage(1)
            source.reload()
          }}
        />
      )}
    </>
  )
}
