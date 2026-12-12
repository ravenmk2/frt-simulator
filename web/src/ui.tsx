import { createContext, useContext, useMemo, useState, type ReactNode } from 'react'
import {
  Alert,
  App,
  Button,
  Drawer,
  Empty,
  Form,
  Image,
  Input,
  InputNumber,
  Select,
  Space,
  Tooltip,
  type FormInstance,
  type SelectProps,
} from 'antd'
import { RefreshCw, ScanFace, Upload, X } from 'lucide-react'
import dayjs from 'dayjs'
import { api, errorText, type Config, type Device, type Group, type Template, type User } from './api'

export const Workspace = createContext<{
  user: User
  devices: Device[]
  groups: Group[]
  templates: Template[]
  defaults?: Config
  refresh: () => void
  active?: string
  select: (id?: string) => void
}>(null!)
export const useWorkspace = () => useContext(Workspace)
export const required = [{ required: true, message: '此项必填' }]
export const time = (value?: string, format = 'YYYY-MM-DD HH:mm:ss') =>
  !value || value.startsWith('0001-') ? '—' : dayjs(value).format(format)
export const fmt = (n?: number, digits = 1) =>
  n == null ? '—' : n.toLocaleString('zh-CN', { maximumFractionDigits: digits })
export function bytes(n?: number) {
  if (n == null) return '—'
  const unit = Math.max(0, Math.min(4, Math.floor(Math.log(n || 1) / Math.log(1024))))
  return fmt(n / 1024 ** unit) + ' ' + ['B', 'KiB', 'MiB', 'GiB', 'TiB'][unit]
}
export const options = (items: Record<string, string>) =>
  Object.entries(items).map(([value, label]) => ({ value, label }))
export const numberOptions = (items: Record<string, string>) =>
  options(items).map((item) => ({ ...item, value: Number(item.value) }))
export const directions = { entr: '入口', exit: '出口', unknow: '未知' }
export const statuses: Record<string, string> = { 1: '允许', 2: '拒绝', 22: '待核验', 24: '无权限' }
export const deviceStates = {
  online: '在线',
  waiting: '等待上线回执',
  connecting: '连接中',
  retrying: '重连中',
  stopped: '离线',
}
export const taskStates = { running: '运行中', paused: '已暂停', done: '已完成', stopped: '已停止' }
const recordStates = { pending: '待上报', sent: '待回执', acked: '已确认', local: '仅本地' }
export function State({
  value,
  labels = { ...deviceStates, ...recordStates },
}: {
  value: string
  labels?: Record<string, string>
}) {
  return <span className={'state s-' + value}>{labels[value] ?? value}</span>
}
export function Heading({
  title,
  description,
  children,
}: {
  title: string
  description?: string
  children?: ReactNode
}) {
  return (
    <div className="heading">
      <div>
        <h1>{title}</h1>
        {description && <p>{description}</p>}
      </div>
      <Space wrap>{children}</Space>
    </div>
  )
}
export function Panel({
  title,
  children,
  extra,
  className = '',
}: {
  title?: ReactNode
  children: ReactNode
  extra?: ReactNode
  className?: string
}) {
  return (
    <section className={'panel ' + className}>
      {title && (
        <div className="panel-head">
          <h2>{title}</h2>
          {extra}
        </div>
      )}
      {children}
    </section>
  )
}
export function NoData({ children, title }: { children?: ReactNode; title: string }) {
  return (
    <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={title}>
      {children}
    </Empty>
  )
}
export function LoadError({ error, retry }: { error?: string; retry?: () => void }) {
  return error ? (
    <Alert
      type="error"
      showIcon
      title={error}
      action={
        retry && (
          <Button size="small" onClick={retry}>
            重试
          </Button>
        )
      }
    />
  ) : null
}
export function Refresh({ reload, loading }: { reload: () => void; loading?: boolean }) {
  return (
    <Tooltip title="刷新">
      <Button aria-label="刷新" icon={<RefreshCw size={15} />} onClick={reload} loading={loading} />
    </Tooltip>
  )
}
export function DeviceSelect(props: SelectProps<string | string[]>) {
  const { devices } = useWorkspace()
  const entries = useMemo(
    () =>
      devices.map((d) => ({
        value: d.id,
        label: d.name && d.name !== d.id ? d.name + ' · ' + d.id : d.id,
      })),
    [devices],
  )
  return (
    <Select
      className="device-select"
      placeholder="选择设备"
      showSearch={{ optionFilterProp: 'label' }}
      maxTagCount={2}
      options={entries}
      {...props}
    />
  )
}
export function Targets({ exclude }: { exclude?: string }) {
  const { devices, groups } = useWorkspace()
  const form = Form.useFormInstance()
  const ids: string[] = Form.useWatch('ids', form) || []
  const available = devices.filter((d) => d.id !== exclude)
  const select = (groupId?: string) =>
    form.setFieldValue(
      'ids',
      available.filter((d) => groupId === undefined || d.groupId === groupId).map((d) => d.id),
    )
  return (
    <>
      <div className="spread">
        <span>目标设备 · 已选 {ids.length} 台</span>
        <Space>
          {groups.length > 0 && (
            <Select
              size="small"
              variant="borderless"
              placeholder="按组选择"
              value={null}
              onChange={select}
              options={groups.map((g) => ({ value: g.id, label: g.name }))}
            />
          )}
          <Button type="link" size="small" onClick={() => select()}>
            全选
          </Button>
        </Space>
      </div>
      <Form.Item name="ids" rules={required}>
        <DeviceSelect
          mode="multiple"
          allowClear
          options={available.map((d) => ({ value: d.id, label: d.name + ' · ' + d.id }))}
        />
      </Form.Item>
    </>
  )
}
export function NumberField({
  name,
  label,
  min = 0,
  max,
  decimal,
  optional,
  note,
}: {
  name: string | string[]
  label: string
  min?: number
  max?: number
  decimal?: boolean
  optional?: boolean
  note?: string
}) {
  return (
    <Form.Item name={name} label={label} rules={optional ? undefined : required} tooltip={note}>
      <InputNumber min={min} max={max} precision={decimal ? undefined : 0} />
    </Form.Item>
  )
}
export function Sheet<T>({
  title,
  children,
  close,
  save,
  initial,
  width = 560,
  submit = '保存',
  form,
}: {
  title: string
  children: ReactNode
  close: () => void
  save: (values: T) => Promise<unknown>
  initial?: object
  width?: number
  submit?: string
  form?: FormInstance
}) {
  const [internal] = Form.useForm()
  const current = form ?? internal
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const { message } = App.useApp()
  async function finish(values: T) {
    setSaving(true)
    setError('')
    try {
      await save(values)
      close()
      void message.success('操作成功')
    } catch (e) {
      setError(errorText(e))
    } finally {
      setSaving(false)
    }
  }
  return (
    <Drawer
      open
      title={title}
      size={width}
      onClose={saving ? undefined : close}
      mask={{ closable: !saving }}
      footer={
        <div>
          {error && <LoadError error={error} />}
          <div className="form-footer">
            <Button disabled={saving} onClick={close}>
              取消
            </Button>
            <Button type="primary" loading={saving} onClick={() => current.submit()}>
              {submit}
            </Button>
          </div>
        </div>
      }
    >
      <Form
        layout="vertical"
        requiredMark={false}
        form={current}
        initialValues={initial}
        onFinish={finish}
        scrollToFirstError={{ focus: true }}
        disabled={saving}
      >
        {children}
      </Form>
    </Drawer>
  )
}
export function useAction(reload: () => void) {
  const { message, modal } = App.useApp()
  const [busy, setBusy] = useState(false)
  function run(path: string, data: unknown, confirmation?: string, dangerous = false) {
    async function submit() {
      setBusy(true)
      try {
        await api(path, data)
        void message.success('操作成功')
        reload()
      } catch (e) {
        void message.error(errorText(e))
      } finally {
        setBusy(false)
      }
    }
    if (!confirmation) void submit()
    else modal.confirm({ title: confirmation, okText: '确定', okButtonProps: { danger: dangerous }, onOk: submit })
  }
  return { run, busy }
}
export function Photo({ hash }: { hash?: string }) {
  return hash ? (
    <Image
      src={'/api/blobs/' + encodeURIComponent(hash)}
      alt="人员照片"
      width={36}
      height={40}
      className="portrait"
    />
  ) : (
    <span className="portrait blank">
      <ScanFace size={19} />
    </span>
  )
}
export function CSVInput({ example }: { example: string }) {
  const { message } = App.useApp()
  const form = Form.useFormInstance()
  return (
    <>
      <input
        aria-label="选择 CSV 文件"
        type="file"
        accept=".csv,text/csv"
        onChange={async (e) => {
          const file = e.target.files?.[0]
          if (!file) return
          try {
            form.setFieldValue('csv', await file.text())
          } catch (e) {
            void message.error(errorText(e))
          }
        }}
      />
      <Form.Item name="csv" label="文件内容（UTF-8）" rules={required}>
        <Input.TextArea rows={12} placeholder={example} />
      </Form.Item>
    </>
  )
}
export function PhotoInput({ value, onChange }: { value?: string; onChange?: (value?: string) => void }) {
  const { message } = App.useApp()
  return (
    <div className="photo-input">
      {value ? (
        <Space>
          <Image src={value} width={60} height={68} className="portrait" alt="预览" />
          <Button aria-label="移除图片" icon={<X size={15} />} onClick={() => onChange?.()} />
        </Space>
      ) : (
        <label>
          <Upload size={16} /> 选择本地图片（JPEG / PNG，最多 1 MiB）
          <input
            type="file"
            hidden
            accept="image/jpeg,image/png"
            onChange={(e) => {
              const file = e.target.files?.[0]
              if (!file) return
              e.target.value = ''
              if (file.size > 1024 * 1024) {
                void message.error('图片不能超过 1 MiB')
                return
              }
              const reader = new FileReader()
              reader.onload = () => onChange?.(String(reader.result))
              reader.onerror = () => {
                void message.error('读取文件失败')
              }
              reader.readAsDataURL(file)
            }}
          />
        </label>
      )}
    </div>
  )
}
