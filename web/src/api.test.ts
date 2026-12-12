import { describe, expect, it } from 'vitest'
import { appendMessages, mergeDevices, query, type Device, type DeviceUpdate, type Packet } from './api'
import { exportCSV, generateIDs, importCSV, importPeople } from './csv'

describe('device inventory', () => {
  it('increments numeric suffixes without dropping leading zeros or rounding large IDs', () => {
    expect(generateIDs('A0098', 3)).toEqual(['A0098', 'A0099', 'A0100'])
    expect(generateIDs('9007199254740993', 2)[1]).toBe('9007199254740994')
    expect(generateIDs('gate', 1)).toEqual(['gate'])
    expect(() => generateIDs('gate', 2)).toThrow(/数字/)
    expect(() => generateIDs('A#1', 1)).toThrow()
    expect(() => generateIDs('9'.repeat(64), 2)).toThrow()
  })
  it('imports quoted fields, leaves unspecified template settings intact and rejects ambiguous IDs', () => {
    const rows = importCSV('id,name,templateId\r\n001,"车间,入口",t01\n')
    expect(rows).toEqual([{ id: '001', name: '车间,入口', groupId: '', templateId: 't01', config: {} }])
    expect(() => importCSV('id,name\n001,a\n001,b')).toThrow(/重复/)
    expect(() => importCSV('name\ntest')).toThrow(/id/)
  })
  it('does not export credentials or executable spreadsheet formulas', () => {
    const csv = exportCSV([
      { id: 'A', name: '=danger()', config: { password: 'secret', username: 'private' } } as Device,
    ])
    expect(csv).not.toMatch(/secret|private|password|username/)
    expect(csv).toContain("'=danger()")
  })
  it('validates people and preserves their custom IDs and access periods', () => {
    const people = importPeople('customId,name,start,type\n0001,王,2026-03-01 07:00:00,1')
    expect(people[0]).toMatchObject({ customId: '0001', type: 1, info: { tempCardType: 1 } })
    expect(() => importPeople('customId,name\nA,a\nA,b')).toThrow(/重复/)
    expect(() => importPeople('customId,name,info\nA,a,[]')).toThrow(/对象/)
    expect(() => importPeople('customId,name,start\nA,a,tomorrow')).toThrow(/时间/)
  })
})
describe('live updates', () => {
  it('merges partial updates into the matching terminal, preserving configuration', () => {
    const devices = [{ id: 'one', state: 'stopped', config: { model: 'frt' } }, { id: 'two' }] as Device[]
    const merged = mergeDevices(devices, [{ id: 'one', state: 'online' } as DeviceUpdate])
    expect(merged[0]).toMatchObject({ id: 'one', state: 'online', config: { model: 'frt' } })
    expect(merged[1]).toBe(devices[1])
    expect(devices[0].state).toBe('stopped')
  })
  it('keeps a bounded newest-first message window', () => {
    const incoming = Array.from({ length: 350 }, (_, i) => ({ payload: String(i) }) as Packet)
    const packets = appendMessages([], incoming)
    expect(packets.length).toBe(300)
    expect(packets[0].payload).toBe('349')
    expect(packets.at(-1)?.payload).toBe('50')
    expect(incoming[0].payload).toBe('0')
  })
  it('escapes search terms', () => {
    expect(query({ q: 'a&b+1', page: 2 })).toBe('?q=a%26b%2B1&page=2')
  })
})
