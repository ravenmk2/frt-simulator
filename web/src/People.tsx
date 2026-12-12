import { useState } from 'react'
import { Button, DatePicker, Form, Input, Select, Space, Table } from 'antd'
import { Copy, Plus, ScanFace, Trash2, Upload, UsersRound } from 'lucide-react'
import dayjs, { type Dayjs } from 'dayjs'
import { api, query, useData, type Page, type Person } from './api'
import {
  CSVInput,
  DeviceSelect,
  Heading,
  LoadError,
  NoData,
  NumberField,
  numberOptions,
  Panel,
  Photo,
  PhotoInput,
  Refresh,
  required,
  Sheet,
  Targets,
  time,
  useAction,
  useWorkspace,
} from './ui'
import { importPeople } from './csv'
import { RecognitionForm } from './Records'

const kinds: Record<number, string> = { 0: '白名单', 1: '黑名单' }
type PersonDraft = Omit<Person, 'start' | 'end'> & {
  ids?: string[]
  validity?: [Dayjs, Dayjs]
  pic?: string
  picURI?: string
  metadata?: string
}
function PersonForm({
  deviceId,
  person,
  done,
  close,
}: {
  deviceId: string
  person?: Person
  done: () => void
  close: () => void
}) {
  return (
    <Sheet<PersonDraft>
      title={person ? '编辑人员' : '添加人员'}
      close={close}
      initial={{
        ids: [deviceId],
        type: 0,
        ...person,
        metadata: person?.info ? JSON.stringify(person.info, null, 2) : '',
        validity:
          person?.start || person?.end
            ? [person.start ? dayjs(person.start) : null, person.end ? dayjs(person.end) : null]
            : undefined,
      }}
      save={async ({ ids, metadata, validity, ...values }) => {
        if (values.picURI && values.pic) throw new Error('请选择本地图片或填写图片地址，两者只能选一项')
        let info: Record<string, unknown>
        try {
          info = JSON.parse(metadata?.trim() || '{}')
        } catch {
          throw new Error('扩展信息必须是有效的 JSON 对象')
        }
        if (!info || Array.isArray(info) || typeof info !== 'object') throw new Error('扩展信息必须是 JSON 对象')
        if (validity && !info.tempCardType) info.tempCardType = 1
        const start = validity?.[0]?.format('YYYY-MM-DD HH:mm:ss') || ''
        const end = validity?.[1]?.format('YYYY-MM-DD HH:mm:ss') || ''
        await api('people', { ids: ids || [deviceId], people: [{ ...values, info, start, end }] })
        done()
      }}
    >
      {!person && <Targets />}
      <div className="pair">
        <Form.Item name="customId" label="人员编号 · customId" rules={required}>
          <Input disabled={!!person} />
        </Form.Item>
        <Form.Item name="name" label="姓名" rules={required}>
          <Input />
        </Form.Item>
      </div>
      <Form.Item name="type" label="人员类型">
        <Select options={numberOptions(kinds)} />
      </Form.Item>
      <Form.Item name="validity" label="有效时间（可选）">
        <DatePicker.RangePicker allowEmpty={[true, true]} showTime />
      </Form.Item>
      {person?.blob && (
        <Space>
          <Photo hash={person.blob} />
          <small>不上传新图将保留原照片</small>
        </Space>
      )}
      <Form.Item name="pic" label="本地照片">
        <PhotoInput />
      </Form.Item>
      <Form.Item name="picURI" label="远程照片地址 · picURI">
        <Input placeholder="https://…" />
      </Form.Item>
      <Form.Item name="metadata" label="扩展信息 · JSON">
        <Input.TextArea rows={5} placeholder="{}" />
      </Form.Item>
    </Sheet>
  )
}

function Roster({ deviceId }: { deviceId: string }) {
  const { devices, refresh, select } = useWorkspace()
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(20)
  const [q, search] = useState('')
  const [selected, choose] = useState<string[]>([])
  const [dialog, show] = useState<'new' | 'copy' | 'generate' | 'recognize' | 'csv' | Person>()
  const [person, identify] = useState<Person>()
  const source = useData<Page<Person>>(deviceId ? 'people' + query({ deviceId, page, size, q }) : undefined, 10000)
  const close = () => show(undefined)
  const done = () => {
    choose([])
    setPage(1)
    source.reload()
    refresh()
  }
  const { run } = useAction(done)
  const all = selected.length === 0
  const device = devices.find((d) => d.id === deviceId)
  const total = device?.persons ?? source.data?.total ?? 0
  const scope = all ? '全部 ' + total + ' 人' : '所选 ' + selected.length + ' 人'
  return (
    <>
      <Heading title="人员管理" description="按设备管理独立人员库。相同人员编号再次写入时会更新原资料。">
        <Button icon={<Upload size={16} />} disabled={!deviceId} onClick={() => show('csv')}>
          导入 CSV
        </Button>
        <Button icon={<UsersRound size={16} />} disabled={!deviceId} onClick={() => show('generate')}>
          批量生成
        </Button>
        <Button type="primary" icon={<Plus size={16} />} disabled={!deviceId} onClick={() => show('new')}>
          添加人员
        </Button>
      </Heading>
      <Panel>
        <Space className="tools" wrap>
          <DeviceSelect value={deviceId || undefined} onChange={(id) => select(id as string)} />
          <Input.Search
            allowClear
            placeholder="按姓名或人员编号搜索"
            onSearch={(v) => {
              search(v)
              setPage(1)
              choose([])
            }}
          />
          <Refresh {...source} />
        </Space>
        <Space className="selection" wrap>
          已选 {selected.length} 人
          <Button
            size="small"
            icon={<Copy size={14} />}
            disabled={devices.length < 2 || !total}
            onClick={() => show('copy')}
          >
            {all ? '复制整个设备人员库' : '复制所选'}
          </Button>
          <Button
            size="small"
            danger
            icon={<Trash2 size={14} />}
            disabled={!total || (all && !!q)}
            onClick={() =>
              run(
                'people/delete',
                { deviceId, customIds: selected, all },
                '确认删除设备 ' + deviceId + ' 的' + scope + '？此操作无法撤销。',
                true,
              )
            }
          >
            {all ? '清空人员库' : '删除所选'}
          </Button>
        </Space>
        <LoadError error={source.error} retry={source.reload} />
        <Table<Person>
          dataSource={source.data?.items || []}
          rowKey="customId"
          loading={source.loading}
          size="middle"
          scroll={{ x: 1080 }}
          locale={{
            emptyText: <NoData title={!deviceId ? '请先创建设备' : q ? '没有匹配的人员' : '当前设备暂无人员'} />,
          }}
          rowSelection={{
            selectedRowKeys: selected,
            preserveSelectedRowKeys: true,
            onChange: (keys) => choose(keys as string[]),
          }}
          pagination={{
            current: page,
            pageSize: size,
            total: source.data?.total,
            showSizeChanger: true,
            showTotal: (n) => '共 ' + n + ' 人',
            onChange: (p, s) => {
              setPage(p)
              setSize(s)
            },
          }}
          columns={[
            { title: '照片', width: 72, render: (_, p) => <Photo hash={p.blob} /> },
            {
              title: '姓名 / 人员编号',
              ellipsis: true,
              render: (_, p) => (
                <>
                  <b>{p.name}</b>
                  <small className="sub">{p.customId}</small>
                </>
              ),
            },
            { title: '设备内 ID', dataIndex: 'personId', width: 100 },
            {
              title: '类型',
              width: 96,
              render: (_, p) => <span className={p.type === 1 ? 'error' : ''}>{kinds[p.type] ?? p.type}</span>,
            },
            {
              title: '有效时间',
              width: 184,
              render: (_, p) =>
                p.start || p.end ? (
                  <>
                    {p.start || '不限'}
                    <small className="sub">至 {p.end || '不限'}</small>
                  </>
                ) : (
                  '不限'
                ),
            },
            { title: '来源', width: 90, dataIndex: 'source' },
            { title: '更新时间', width: 173, render: (_, p) => time(p.updatedAt) },
            {
              title: '操作',
              width: 145,
              fixed: 'end',
              render: (_, p) => (
                <Space size={2}>
                  <Button size="small" type="link" onClick={() => show(p)}>
                    编辑
                  </Button>
                  <Button
                    size="small"
                    type="link"
                    icon={<ScanFace size={14} />}
                    onClick={() => {
                      identify(p)
                      show('recognize')
                    }}
                  >
                    识别
                  </Button>
                </Space>
              ),
            },
          ]}
        />
      </Panel>
      {(dialog === 'new' || typeof dialog === 'object') && (
        <PersonForm
          deviceId={deviceId}
          person={typeof dialog === 'object' ? dialog : undefined}
          done={done}
          close={close}
        />
      )}
      {dialog === 'generate' && (
        <Sheet<object>
          title="批量生成人员"
          initial={{ ids: [deviceId], count: 1000, prefix: 'P' }}
          submit="开始生成"
          close={close}
          save={async (values) => {
            await api('people/generate', values)
            done()
          }}
        >
          <Targets />
          <div className="pair">
            <Form.Item name="prefix" label="人员编号前缀" rules={required}>
              <Input />
            </Form.Item>
            <NumberField name="count" label="每台生成人数" min={1} max={100000} />
          </div>
          <Form.Item name="pic" label="共用照片（可选）">
            <PhotoInput />
          </Form.Item>
          <p>相同编号会覆盖原资料。请为不同批次设置不同前缀。</p>
        </Sheet>
      )}
      {dialog === 'csv' && (
        <Sheet<{ ids: string[]; csv: string }>
          title="批量导入人员"
          initial={{ ids: [deviceId] }}
          submit="导入"
          close={close}
          save={async ({ ids, csv }) => {
            await api('people', { ids, people: importPeople(csv) })
            done()
          }}
        >
          <Targets />
          <p>必填列为 customId、name。相同编号会更新原资料。</p>
          <p>
            可选列为 type（0 白名单，1 黑名单）、start、end、picURI、info（JSON 对象）。时间格式为 YYYY-MM-DD
            HH:mm:ss。
          </p>
          <CSVInput example={'customId,name,type\n001,测试人员,0'} />
        </Sheet>
      )}
      {dialog === 'copy' && (
        <Sheet<object>
          title={'复制' + scope}
          submit="确认复制"
          close={close}
          save={async (values) => {
            await api('people/copy', { deviceId, customIds: selected, all, ...values })
            done()
          }}
        >
          <p>
            从设备 {deviceId} 复制{scope}，目标设备同编号人员会更新。
          </p>
          <Targets exclude={deviceId} />
        </Sheet>
      )}
      {dialog === 'recognize' && (
        <RecognitionForm deviceId={deviceId} person={person} close={close} done={refresh} />
      )}
    </>
  )
}
export default function People() {
  const { active } = useWorkspace()
  return <Roster key={active} deviceId={active || ''} />
}
