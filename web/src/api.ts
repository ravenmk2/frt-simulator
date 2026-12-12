import { useCallback, useEffect, useState } from 'react'

export type User = { id: number; username: string; role: 'admin' | 'operator'; disabled: boolean }
export type Session = { setup: boolean; user?: User }
export type Page<T> = { items: T[]; total: number }
export type Group = { id: string; name: string }
export type Direction = 'entr' | 'exit' | 'unknow'
export type Config = {
  broker: string
  username: string
  password?: string
  ip: string
  model: string
  version: string
  topic: string
  onlineTopic: string
  heartbeatTopic: string
  keepAlive: number
  heartbeat: number
  qos: number
  clean: boolean
  reconnect: number
  onlineRetry: number
  upload: number
  beginTime: string
  stranger: boolean
  direction: Direction
  resume: boolean
  ackTimeout: number
  threshold: number
  reset: number
  snapReset: number
  doorMode: number
  offset: number
  delayMs: number
  rebootMs: number
  similarityMin: number
  similarityMax: number
}
export type Template = Group & { config: Config }
export type DeviceUpdate = {
  id: string
  enabled: boolean
  state: 'stopped' | 'connecting' | 'waiting' | 'online' | 'retrying'
  error: string
  persons: number
}
export type Device = DeviceUpdate & { name: string; groupId: string; templateId: string; config: Config }
export type Person = {
  customId: string
  name: string
  personId: number
  type: number
  start: string
  end: string
  blob: string
  source: string
  updatedAt: string
  info?: Record<string, unknown>
}
export type Recognition = {
  id: number
  kind: string
  deviceId: string
  customId: string
  name: string
  personId: number
  type: number
  status: number
  similarity: number
  direction: Direction
  time: string
  blob: string
  state: string
  attempts: number
  latencyMs: number
}
export type Task = {
  id: number
  name: string
  deviceId: string
  mode: 'sequence' | 'shuffle' | 'random'
  customIds: string[]
  start?: string
  end?: string
  dailyStart?: string
  dailyEnd?: string
  minMs: number
  maxMs: number
  limit: number
  once: boolean
  success: number
  picture: number
  offline: boolean
  staggerMs: number
  direction: string
  state: 'running' | 'paused' | 'stopped' | 'done'
  count: number
  failed: number
  error: string
}
export type Stats = {
  total: number
  online: number
  connected: number
  running: number
  people: number
  records: number
  pending: number
  rate: number
  messages: number
  bytes: number
  latencyMs: number
  success: number
  memory: number
  cpu: number
  dbSize: number
  goroutines: number
}
export type Packet = {
  time: string
  deviceId: string
  topic: string
  direction: 'in' | 'out' | 'event'
  payload: string
  operator: string
}
export type Frame = { stats: Stats; messages: Packet[]; devices: DeviceUpdate[] }
export type Storage = { blobs: number; bytes: number; unused: number }
export type Audit = { time: string; username: string; action: string; target: string; result: string }

export const errorText = (e: unknown) => (e instanceof Error ? e.message : String(e))
export const query = (args: Record<string, string | number>) =>
  '?' + new URLSearchParams(Object.entries(args).map(([k, v]) => [k, String(v)])).toString()

export async function api<T>(path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const response = await fetch('/api/' + path, {
    signal,
    ...(body === undefined
      ? {}
      : {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(body),
        }),
  })
  if (!response.ok) {
    if (response.status === 401 && path !== 'login') window.dispatchEvent(new Event('sessionExpired'))
    const { error } = await response.json().catch(() => ({}))
    throw new Error(error || '请求失败（' + response.status + '）')
  }
  return response.status === 204 ? ({} as T) : response.json()
}

// Never apply results from an older filter, page, or session.
export function useData<T>(path: string | undefined, interval = 0) {
  const [data, set] = useState<{ path: string; value: T }>()
  const [error, fail] = useState('')
  const [loading, busy] = useState(false)
  const [revision, bump] = useState(0)
  const reload = useCallback(() => bump((n) => n + 1), [])
  useEffect(() => {
    if (!path) return
    const controller = new AbortController()
    const { signal } = controller
    let timer: number
    async function request() {
      try {
        const value = await api<T>(path!, undefined, signal)
        if (!signal.aborted) {
          set({ path: path!, value })
          fail('')
        }
      } catch (e) {
        if (!signal.aborted) fail(errorText(e))
      } finally {
        if (!signal.aborted) {
          busy(false)
          if (interval) timer = window.setTimeout(request, interval)
        }
      }
    }
    busy(true)
    void request()
    return () => {
      controller.abort()
      clearTimeout(timer)
    }
  }, [path, interval, revision])
  return { data: data?.path === path ? data?.value : undefined, loading, error, reload }
}

export function mergeDevices(devices: Device[], updates: DeviceUpdate[]) {
  if (!updates?.length) return devices
  const changes = new Map(updates.map((d) => [d.id, d]))
  return devices.map((d) => (changes.has(d.id) ? { ...d, ...changes.get(d.id) } : d))
}
export function appendMessages(current: Packet[], incoming: Packet[]) {
  if (!incoming?.length) return current
  return [...incoming].reverse().concat(current).slice(0, 300)
}
