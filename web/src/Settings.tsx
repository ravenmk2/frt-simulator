import { useState } from 'react'
import { Alert, App, Button, Form, Input, Select, Space, Statistic, Switch, Table } from 'antd'
import { Plus, ShieldCheck, Trash2 } from 'lucide-react'
import { api, errorText, query, useData, type Audit, type Page, type Storage, type User } from './api'
import {
  bytes,
  Heading,
  LoadError,
  options,
  Panel,
  Refresh,
  required,
  Sheet,
  State,
  time,
  useWorkspace,
} from './ui'
import { Password } from './auth'

const roles = { admin: '管理员', operator: '操作员' }
function Users() {
  const { user } = useWorkspace()
  const source = useData<User[]>('users')
  const [edit, set] = useState<Partial<User>>()
  return (
    <>
      <Heading title="账号管理" description="操作员共享设备和模拟资源。管理员还可管理账号、审计操作和维护存储。">
        <Refresh {...source} />
        <Button type="primary" icon={<Plus size={16} />} onClick={() => set({ role: 'operator' })}>
          新建账号
        </Button>
      </Heading>
      <Panel>
        <LoadError error={source.error} retry={source.reload} />
        <Table<User>
          size="middle"
          rowKey="id"
          dataSource={source.data}
          loading={source.loading}
          scroll={{ x: 520 }}
          columns={[
            { title: 'ID', dataIndex: 'id', width: 90 },
            { title: '用户名', render: (_, u) => u.username + (u.id === user.id ? '（当前账号）' : '') },
            { title: '角色', render: (_, u) => roles[u.role] },
            {
              title: '状态',
              render: (_, u) => (
                <State value={u.disabled ? 'stopped' : 'online'} labels={{ stopped: '禁用', online: '启用' }} />
              ),
            },
            {
              title: '操作',
              render: (_, u) => (
                <Button type="link" size="small" onClick={() => set(u)}>
                  编辑
                </Button>
              ),
            },
          ]}
        />
      </Panel>
      {edit && (
        <Sheet<User>
          title={edit.id ? '编辑账号' : '新建账号'}
          close={() => set(undefined)}
          initial={edit}
          save={async (v) => {
            await api('users', { ...v, id: edit.id })
            source.reload()
          }}
        >
          <Form.Item name="username" label="用户名" rules={required}>
            <Input autoComplete="off" />
          </Form.Item>
          <Password optional={!!edit.id} />
          <Form.Item name="role" label="角色" rules={required}>
            <Select options={options(roles)} disabled={edit.id === user.id} />
          </Form.Item>
          <Form.Item name="disabled" label="禁用账号" valuePropName="checked">
            <Switch disabled={edit.id === user.id} />
          </Form.Item>
          {edit.id && <p>修改密码或禁用账号后，该账号的登录会话将失效。</p>}
        </Sheet>
      )}
    </>
  )
}

function Audits() {
  const [page, setPage] = useState(1)
  const [size, setSize] = useState(20)
  const source = useData<Page<Audit>>('audit' + query({ page, size }))
  return (
    <>
      <Heading title="操作审计" description="按时间倒序查看账号操作与执行结果。">
        <Refresh {...source} />
      </Heading>
      <Panel>
        <LoadError error={source.error} retry={source.reload} />
        <Table
          size="middle"
          dataSource={source.data?.items?.map((r, key) => ({ ...r, key }))}
          loading={source.loading}
          scroll={{ x: 780 }}
          pagination={{
            current: page,
            pageSize: size,
            total: source.data?.total,
            showSizeChanger: true,
            showTotal: (n) => '共 ' + n + ' 条',
            onChange: (p, s) => {
              setPage(p)
              setSize(s)
            },
          }}
          columns={[
            { title: '时间', width: 200, render: (_, a) => time(a.time) },
            { title: '账号', dataIndex: 'username', ellipsis: true },
            { title: '操作', dataIndex: 'action' },
            { title: '对象', dataIndex: 'target', ellipsis: true },
            {
              title: '结果',
              width: 112,
              render: (_, a) => <State value={a.result} labels={{ ok: '成功', failed: '失败' }} />,
            },
          ]}
        />
      </Panel>
    </>
  )
}
function Files() {
  const { user } = useWorkspace()
  const { message, modal } = App.useApp()
  const [report, set] = useState<{ removed?: number; corrupt?: string[] }>()
  const [busy, loading] = useState(false)
  const source = useData<Storage>('storage')
  async function execute(action: string) {
    loading(true)
    set(undefined)
    try {
      const response = await api<{ removed?: number; corrupt?: string[] }>('storage/' + action, {})
      set(action === 'check' ? { corrupt: response.corrupt || [] } : response)
      source.reload()
    } catch (e) {
      void message.error(errorText(e))
    } finally {
      loading(false)
    }
  }
  return (
    <>
      <Heading title="文件存储" description="相同图片按 SHA-256 去重。人员资料和历史记录可分别引用同一个文件。">
        <Refresh {...source} />
      </Heading>
      <LoadError error={source.error} retry={source.reload} />
      <Panel title="共享文件概况">
        <div className="storage-stats">
          <Statistic title="文件总数" value={source.data?.blobs ?? '—'} />
          <Statistic title="空间占用" value={bytes(source.data?.bytes)} formatter={(v) => v} />
          <Statistic title="未引用文件" value={source.data?.unused ?? '—'} />
        </div>
      </Panel>
      {user.role === 'admin' && (
        <Panel title="存储维护">
          <div className="maintenance">
            <p>仅清理未被引用且距上次修改已满 1 小时的文件。人员资料和历史记录仍在使用的图片会保留。</p>
            <Space wrap>
              <Button loading={busy} icon={<ShieldCheck size={16} />} onClick={() => execute('check')}>
                检查文件完整性
              </Button>
              <Button
                disabled={busy}
                danger
                icon={<Trash2 size={16} />}
                onClick={() =>
                  modal.confirm({
                    title: '确认清理未引用文件？',
                    content: '仅删除距上次修改已满 1 小时的未引用文件。清理后无法恢复。',
                    okText: '确认清理',
                    okButtonProps: { danger: true },
                    onOk: () => execute('gc'),
                  })
                }
              >
                清理未引用文件
              </Button>
            </Space>
            {report && (
              <Alert
                showIcon
                type={report.corrupt?.length ? 'warning' : 'success'}
                title={
                  report.corrupt
                    ? '发现异常文件 ' + report.corrupt.length + ' 个'
                    : '已清理 ' + report.removed + ' 个文件'
                }
                description={report.corrupt?.length ? <pre>{report.corrupt.join('\n')}</pre> : undefined}
              />
            )}
          </div>
        </Panel>
      )}
    </>
  )
}
export default function Settings({ page }: { page: string }) {
  return page === 'users' ? <Users /> : page === 'audit' ? <Audits /> : <Files />
}
