import Papa from 'papaparse'
import type { Config, Device } from './api'

const validID = /^[a-zA-Z0-9_-]{1,64}$/
type DeviceDraft = Pick<Device, 'id' | 'name' | 'groupId' | 'templateId'> & { config: Partial<Config> }

export function generateIDs(first: string, count: number) {
  const numeric = first.match(/\d+$/)?.[0]
  if (!numeric && count > 1) throw new Error('批量创建设备时，起始 ID 必须以数字结尾')
  return Array.from({ length: count }, (_, i) => {
    const id =
      !i || !numeric
        ? first
        : first.slice(0, -numeric.length) + String(BigInt(numeric) + BigInt(i)).padStart(numeric.length, '0')
    if (!validID.test(id)) throw new Error('设备 ID 仅支持 1 至 64 位字母、数字、短横线和下划线')
    return id
  })
}

export function exportCSV(devices: Device[]) {
  return Papa.unparse(
    devices.map((d) => ({
      id: d.id,
      name: d.name,
      groupId: d.groupId,
      templateId: d.templateId,
      broker: d.config.broker,
      ip: d.config.ip,
      model: d.config.model,
      version: d.config.version,
      topic: d.config.topic,
    })),
    { escapeFormulae: true },
  )
}

function parse(csv: string, required: string[]) {
  const result = Papa.parse<Record<string, string>>(csv.replace(/\r\n?/g, '\n'), {
    header: true,
    delimiter: ',',
    skipEmptyLines: 'greedy',
    transformHeader: (h) => h.trim(),
  })
  if (result.errors.length) throw new Error('CSV 格式错误，请检查列数与引号')
  if (!required.every((k) => result.meta.fields?.includes(k)) || !result.data.length) {
    throw new Error('CSV 必须包含 ' + required.join('、') + ' 列和至少一行数据')
  }
  return result.data
}

export function importCSV(csv: string): DeviceDraft[] {
  const seen = new Set<string>()
  return parse(csv, ['id']).map((row, index) => {
    const id = row.id?.trim().replace(/^'(?=-)/, '')
    if (!validID.test(id) || seen.has(id)) throw new Error('CSV 第 ' + (index + 2) + ' 行设备 ID 无效或重复')
    seen.add(id)
    const name = row.name || ''
    const groupId = row.groupId?.trim() || ''
    const templateId = row.templateId?.trim() || ''
    const config: Partial<Config> = {}
    for (const key of ['broker', 'ip', 'model', 'version', 'topic'] as const) {
      if (row[key]?.trim()) config[key] = row[key].trim()
    }
    return { id, name, groupId, templateId, config }
  })
}

export function importPeople(csv: string) {
  const seen = new Set<string>()
  return parse(csv, ['customId', 'name']).map((row, index) => {
    const prefix = 'CSV 第 ' + (index + 2) + ' 行'
    const customId = row.customId.trim()
    const name = row.name.trim()
    if (!customId || seen.has(customId) || !name) throw new Error(prefix + '缺少编号、编号重复或姓名为空')
    seen.add(customId)
    const type = Number(row.type || '0')
    if (![0, 1].includes(type)) throw new Error(prefix + '人员类型必须为 0 或 1')
    const start = row.start?.trim() || ''
    const end = row.end?.trim() || ''
    for (const t of [start, end]) {
      if (
        t &&
        (!/^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d$/.test(t) || !Number.isFinite(Date.parse(t.replace(' ', 'T'))))
      ) {
        throw new Error(prefix + '时间格式应为 YYYY-MM-DD HH:mm:ss')
      }
    }
    if (start && end && start > end) throw new Error(prefix + '结束时间早于开始时间')
    let info: Record<string, unknown>
    try {
      info = JSON.parse(row.info?.trim() || '{}')
    } catch {
      throw new Error(prefix + '扩展信息不是合法 JSON')
    }
    if (!info || Array.isArray(info) || typeof info !== 'object')
      throw new Error(prefix + '扩展信息必须是 JSON 对象')
    if ((start || end) && !info.tempCardType) info.tempCardType = 1
    return { customId, name, type, start, end, picURI: row.picURI?.trim() || '', info }
  })
}
