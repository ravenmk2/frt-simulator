import { Button, Form, Input, Select, Space, Switch, Table, Tabs } from 'antd'
import { Plus } from 'lucide-react'
import { useState } from 'react'
import { api, type Config, type Group, type Template } from './api'
import {
  directions,
  Heading,
  NoData,
  NumberField,
  numberOptions,
  options,
  Panel,
  required,
  Sheet,
  useAction,
  useWorkspace,
} from './ui'

export function ConfigForm() {
  const form = Form.useFormInstance()
  const verification = Form.useWatch(['config', 'doorMode'], form) === 3
  const needsVerification = '平台核验需要开启断点续传，并将记录上传设为带图或不带图。'
  const seconds = (field: keyof Config, label: string) => (
    <NumberField name={['config', field]} label={label + '（秒）'} min={1} max={65535} />
  )
  return (
    <>
      <h3>MQTT 连接</h3>
      <Form.Item name={['config', 'broker']} label="Broker 地址" rules={required}>
        <Input placeholder="tcp://127.0.0.1:1883 或 ssl://主机:端口" />
      </Form.Item>
      <div className="pair">
        <Form.Item name={['config', 'username']} label="用户名">
          <Input autoComplete="off" />
        </Form.Item>
        <Form.Item
          name={['config', 'password']}
          label="密码"
          tooltip="仅当 Broker 地址不变时，留空才会保留原密码。"
        >
          <Input.Password autoComplete="new-password" placeholder="更换 Broker 时请重新填写" />
        </Form.Item>
        <Form.Item
          name={['config', 'topic']}
          label="设备主题"
          tooltip="同一 Broker 的下行主题不能重复。批量创建时，使用 {ID} 自动替换设备编号。"
          rules={required}
        >
          <Input />
        </Form.Item>
        <Form.Item name={['config', 'onlineTopic']} label="上线主题" rules={required}>
          <Input />
        </Form.Item>
        <Form.Item name={['config', 'heartbeatTopic']} label="心跳主题" rules={required}>
          <Input />
        </Form.Item>
        <Form.Item name={['config', 'qos']} label="QoS">
          <Select options={[0, 1, 2].map((value) => ({ value, label: value }))} />
        </Form.Item>
        {seconds('keepAlive', '保活间隔')}
        {seconds('heartbeat', '心跳间隔')}
        {seconds('reconnect', '断线重连')}
        {seconds('onlineRetry', '上线重试')}
        {seconds('ackTimeout', '回执超时')}
        <Form.Item name={['config', 'clean']} label="清理会话" valuePropName="checked">
          <Switch />
        </Form.Item>
      </div>
      <h3>识别与通行</h3>
      <div className="pair">
        <Form.Item name={['config', 'upload']} label="记录上传">
          <Select options={numberOptions({ 0: '关闭', 1: '带图', 2: '不带图' })} />
        </Form.Item>
        <Form.Item name={['config', 'direction']} label="通行方向">
          <Select options={options(directions)} />
        </Form.Item>
        <Form.Item
          name={['config', 'doorMode']}
          label="开门模式（仅模拟）"
          extra={verification && needsVerification}
          dependencies={[
            ['config', 'resume'],
            ['config', 'upload'],
          ]}
          rules={[
            {
              validator: async (_, mode) => {
                if (
                  mode === 3 &&
                  (!form.getFieldValue(['config', 'resume']) || !form.getFieldValue(['config', 'upload']))
                ) {
                  throw new Error('请检查记录上传和断点续传设置')
                }
              },
            },
          ]}
        >
          <Select options={numberOptions({ 0: '本机', 1: '远程，仅抓拍', 2: '本机和远程', 3: '平台核验' })} />
        </Form.Item>
        <NumberField name={['config', 'threshold']} label="识别阈值" decimal max={100} />
        <NumberField name={['config', 'similarityMin']} label="最低相似度" decimal max={100} />
        <NumberField name={['config', 'similarityMax']} label="最高相似度" decimal max={100} />
        <NumberField name={['config', 'reset']} label="重复识别间隔（秒）" />
        <NumberField name={['config', 'snapReset']} label="重复抓拍间隔（秒）" />
        <Form.Item name={['config', 'stranger']} label="陌生人抓拍" valuePropName="checked">
          <Switch />
        </Form.Item>
        <Form.Item name={['config', 'resume']} label="断点续传" valuePropName="checked">
          <Switch />
        </Form.Item>
      </div>
      <Form.Item
        name={['config', 'beginTime']}
        label="补报起始时间"
        extra="开启断点续传后，修改此时间会将从该时刻起、已启用上传的历史记录重新加入发送队列。"
      >
        <Input placeholder="YYYY-MM-DD HH:mm:ss" />
      </Form.Item>
      <h3>终端参数</h3>
      <div className="pair">
        <Form.Item name={['config', 'model']} label="型号">
          <Input />
        </Form.Item>
        <Form.Item name={['config', 'version']} label="版本">
          <Input />
        </Form.Item>
        <Form.Item name={['config', 'ip']} label="设备 IP">
          <Input />
        </Form.Item>
        <NumberField name={['config', 'offset']} label="时钟偏移（秒）" min={-Number.MAX_SAFE_INTEGER} />
        <NumberField name={['config', 'delayMs']} label="响应延迟（毫秒）" max={600000} />
        <NumberField name={['config', 'rebootMs']} label="重启耗时（毫秒）" max={600000} />
      </div>
    </>
  )
}

function Catalog({ kind }: { kind: 'groups' | 'templates' }) {
  const { devices, defaults, templates, groups, refresh } = useWorkspace()
  const [edit, setEdit] = useState<Partial<Template>>()
  const { run } = useAction(refresh)
  const template = kind === 'templates'
  const name = template ? '模板' : '分组'
  const rows = template ? templates : groups
  const count = (id: string) => devices.filter((d) => (template ? d.templateId : d.groupId) === id).length
  return (
    <>
      <div className="tools spread">
        <span className="muted">
          {template
            ? '模板在应用时复制到设备，后续修改不会自动同步。'
            : '按场地或测试场景组织设备，批量选择任务目标。'}
        </span>
        <Button
          type="primary"
          disabled={template && !defaults}
          icon={<Plus size={16} />}
          onClick={() => setEdit({})}
        >
          新建{name}
        </Button>
      </div>
      <Table<Group>
        dataSource={rows}
        rowKey="id"
        size="middle"
        scroll={{ x: 630 }}
        locale={{ emptyText: <NoData title={'尚未创建' + name} /> }}
        columns={[
          { title: name + '名称', dataIndex: 'name' },
          { title: 'ID', dataIndex: 'id', ellipsis: true },
          ...(template ? [{ title: 'Broker', dataIndex: ['config', 'broker'], ellipsis: true }] : []),
          { title: '关联设备', render: (_, r) => count(r.id), width: 106 },
          {
            title: '操作',
            width: 135,
            render: (_, r) => (
              <Space>
                <Button type="link" size="small" onClick={() => setEdit(r)}>
                  编辑
                </Button>
                <Button
                  type="link"
                  size="small"
                  danger
                  onClick={() =>
                    run(
                      kind + '/delete',
                      { id: r.id },
                      '删除' + name + '「' + r.name + '」？关联设备 ' + count(r.id) + ' 台。',
                      true,
                    )
                  }
                >
                  删除
                </Button>
              </Space>
            ),
          },
        ]}
      />
      {edit && (
        <Sheet<Template>
          title={(edit.id ? '编辑' : '新建') + name}
          close={() => setEdit(undefined)}
          initial={{ config: edit.config || defaults, name: edit.name }}
          save={async (v) => {
            await api(kind, { ...v, id: edit.id })
            refresh()
          }}
        >
          <Form.Item name="name" label={name + '名称'} rules={required}>
            <Input autoFocus />
          </Form.Item>
          {template && <ConfigForm />}
        </Sheet>
      )}
    </>
  )
}

export default function Library() {
  return (
    <>
      <Heading title="分组与模板" />
      <Panel>
        <Tabs
          className="catalog"
          items={[
            { key: 'groups', label: '设备分组', children: <Catalog kind="groups" /> },
            { key: 'templates', label: '配置模板', children: <Catalog kind="templates" /> },
          ]}
        />
      </Panel>
    </>
  )
}
