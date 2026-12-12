// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { createRef } from 'react'
import { App as AntApp, ConfigProvider, Form, type FormInstance } from 'antd'
import { Login } from './auth'
import { ConfigForm } from './Library'
import { DeliveryState, RecognitionForm, recognitionBody } from './Records'
import { Workspace } from './ui'
import Tasks from './Tasks'
import type { Device, Person, Task, User } from './api'

const user: User = { id: 1, username: 'test', role: 'operator', disabled: false }
const person = { customId: 'Alice-1', name: 'Alice' } as Person
const device = { id: 'gate', name: 'gate', state: 'online' } as Device
const task: Task = {
  id: 42,
  deviceId: device.id,
  name: 'morning',
  mode: 'sequence',
  customIds: [person.customId],
  minMs: 1234,
  maxMs: 3456,
  once: true,
  limit: 0,
  picture: 0,
  success: 99,
  direction: 'entr',
  staggerMs: 10,
  offline: false,
  state: 'done',
  dailyStart: '08:30',
  dailyEnd: '09:00',
  count: 1,
  failed: 0,
  error: '',
}
const fetchMock = vi.fn(async (url: string, init: RequestInit) => {
  if (init.method === 'POST') {
    if (url === '/api/setup') return Response.json(user)
    if (url === '/api/recognize/preview') return Response.json({ operator: 'RecPush' })
    if (url === '/api/recognize') return Response.json({ id: 1 })
    if (url === '/api/tasks') return Response.json({})
  }
  if (url === '/api/tasks') return Response.json([task])
  if (url.startsWith('/api/people?')) return Response.json({ total: 1, items: [person] })
  throw new Error('unexpected request ' + url)
})
beforeEach(() => {
  vi.stubGlobal('fetch', fetchMock)
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  )
  const computed = window.getComputedStyle
  vi.stubGlobal('getComputedStyle', (el: Element) => computed(el))
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  vi.clearAllMocks()
})

it.each([
  ['pending', 0, '待发送'],
  ['pending', 2, '待确认'],
  ['sent', 1, '已发送'],
  ['acked', 1, '已确认'],
  ['local', 0, '仅本地'],
] as const)('displays %s after %i publish attempts', (state, attempts, label) => {
  render(<DeliveryState state={state} attempts={attempts} />)
  expect(screen.getByText(label)).toBeTruthy()
})

it('requires upload and business acknowledgements for platform verification', async () => {
  const form = createRef<FormInstance>()
  render(
    <Form ref={form} initialValues={{ config: { doorMode: 3, upload: 1, resume: false } }}>
      <ConfigForm />
    </Form>,
  )
  expect(await screen.findByText(/平台核验需要开启断点续传/)).toBeTruthy()
  const validate = () => form.current!.validateFields([['config', 'doorMode']])
  await act(async () => {
    await expect(validate()).rejects.toBeTruthy()
    form.current!.setFieldsValue({ config: { resume: true, upload: 0 } })
    await expect(validate()).rejects.toBeTruthy()
    form.current!.setFieldValue(['config', 'upload'], 2)
    await expect(validate()).resolves.toMatchObject({ config: { doorMode: 3 } })
  })
})

it('creates the first administrator with JSON credentials and handles the session response', async () => {
  const login = vi.fn()
  render(<Login setup login={login} />)
  fireEvent.change(screen.getByLabelText('用户名'), { target: { value: 'test' } })
  fireEvent.change(screen.getByLabelText('密码'), { target: { value: 'test-pass' } })
  fireEvent.click(screen.getByText('创建并登录'))
  await waitFor(() => expect(login).toHaveBeenCalledWith(user))
  expect(fetchMock).toHaveBeenCalledWith(
    '/api/setup',
    expect.objectContaining({
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: 'test', password: 'test-pass' }),
    }),
  )
})

it('suppresses stale photos and identifiers when switching to a stranger without pictures', () => {
  const draft = {
    deviceId: device.id,
    stranger: true,
    customId: person.customId,
    status: 1,
    pictureMode: 'none',
    pic: 'old',
  }
  expect(JSON.parse(JSON.stringify(recognitionBody(draft)))).toEqual({
    deviceId: 'gate',
    customId: '',
    status: 1,
    picture: false,
  })
  expect(recognitionBody({ ...draft, pictureMode: 'custom' }).pic).toBe('old')
})

it('previews without creating a record, then sends the same request when submitted', async () => {
  const done = vi.fn()
  render(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <AntApp>
        <Workspace.Provider
          value={{ user, devices: [device], groups: [], templates: [], refresh: vi.fn(), select: vi.fn() }}
        >
          <RecognitionForm deviceId={device.id} person={person} close={vi.fn()} done={done} />
        </Workspace.Provider>
      </AntApp>
    </ConfigProvider>,
  )
  fireEvent.click(await screen.findByText('预览上报报文'))
  expect(await screen.findByText(/RecPush/)).toBeTruthy()
  expect(done).not.toHaveBeenCalled()
  fireEvent.click(document.querySelector('.ant-modal-close')!)
  fireEvent.click(screen.getByText('生成识别记录'))
  await waitFor(() => expect(done).toHaveBeenCalledOnce())
  const requests = fetchMock.mock.calls.filter(([url]) => url.startsWith('/api/recognize'))
  expect(requests.map(([url]) => url)).toEqual(['/api/recognize/preview', '/api/recognize'])
  expect(requests[0][1].body).toBe(requests[1][1].body)
  expect(JSON.parse(String(requests[1][1].body))).toMatchObject({ deviceId: device.id, customId: person.customId })
}, 15000)

it.each([
  ['编辑任务', '更新并重启', 42],
  ['复制任务', '创建并启动', undefined],
] as const)(
  'keeps timing and targets when submitting %s',
  async (action, submit, id) => {
    render(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <AntApp>
          <Workspace.Provider
            value={{ user, devices: [device], groups: [], templates: [], refresh: vi.fn(), select: vi.fn() }}
          >
            <Tasks />
          </Workspace.Provider>
        </AntApp>
      </ConfigProvider>,
    )
    fireEvent.click(await screen.findByLabelText(action))
    fireEvent.click(await screen.findByText(submit))
    await waitFor(() =>
      expect(fetchMock.mock.calls.some(([url, init]) => url === '/api/tasks' && init.method === 'POST')).toBe(
        true,
      ),
    )
    const [, init] = fetchMock.mock.calls.find(([url, init]) => url === '/api/tasks' && init.method === 'POST')!
    const body = JSON.parse(String(init.body))
    expect(body.ids).toEqual(['gate'])
    expect(body.task.id).toBe(id)
    expect(body.task).toMatchObject({
      dailyStart: '08:30',
      dailyEnd: '09:00',
      minMs: 1234,
      maxMs: 3456,
      picture: 0,
      success: 99,
      customIds: [person.customId],
    })
    expect(body.task).not.toHaveProperty('count')
  },
  15000,
)
