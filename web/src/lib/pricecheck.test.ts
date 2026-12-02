import { afterEach, describe, expect, it, vi } from 'vitest'
import { parseCSV } from './csv'
import { LOT_HEADER, askingFor, lineFor, lotCSV, readerSeen, rememberReader, totals } from './pricecheck'
import type { CatalogGame, PriceEntry } from './types'

const index = new Map<string, PriceEntry>([
  ['silent-hill-2-ps2', { prices: { loose: 2500, cib: 6500 }, pct_7d: null }],
  ['f-zero-gx-gamecube', { prices: { cib: 9000 }, pct_7d: null }],
])
const byId = new Map<string, CatalogGame>([
  ['silent-hill-2-ps2', { id: 'silent-hill-2-ps2', title: 'Silent Hill 2', platform: 'ps2', region: 'NTSC-U', variant: 'none' }],
  ['f-zero-gx-gamecube', { id: 'f-zero-gx-gamecube', title: 'F-Zero GX', platform: 'gamecube', region: 'NTSC-U', variant: 'none' }],
])

describe('lineFor', () => {
  it('opens a known box as complete, with its printing', () => {
    const line = lineFor('0083717200505', { id: 'silent-hill-2-ps2', variant: 'greatest-hits' }, 'NTSC-U', 'k1')
    expect(line).toMatchObject({ gameId: 'silent-hill-2-ps2', edition: 'greatest-hits', condition: 'cib', region: null })
  })

  it('marks a Japanese box of an entry that prices another release', () => {
    expect(lineFor('4902370504729', { id: 'f-zero-gx-gamecube', variant: null }, undefined, 'k2').region).toBe('NTSC-J')
    expect(lineFor('4902370504729', null, 'NTSC-J', 'k3').region).toBeNull()
  })

  it('keeps an unknown code with no game', () => {
    expect(lineFor('0012345678905', null, undefined, 'k4').gameId).toBeNull()
  })
})

describe('askingFor', () => {
  it('reads the price at the condition in hand, and none for another release', () => {
    const us = lineFor('0083717200253', { id: 'silent-hill-2-ps2', variant: null }, 'NTSC-U', 'a')
    expect(askingFor(us, index)).toBe(6500)
    expect(askingFor({ ...us, condition: 'loose' }, index)).toBe(2500)
    expect(askingFor({ ...us, condition: 'new' }, index)).toBeNull()
    const jp = lineFor('4902370504729', { id: 'f-zero-gx-gamecube', variant: null }, 'NTSC-U', 'b')
    expect(askingFor(jp, index)).toBeNull()
  })
})

describe('totals', () => {
  it('adds what is priced', () => {
    expect(totals([6500, null, 2500])).toEqual({ priced: 2, asking: 9000 })
  })
})

describe('lotCSV', () => {
  it('writes dollars always, and reais and the landed estimate when a rate is published', () => {
    const lot = [
      lineFor('0083717200253', { id: 'silent-hill-2-ps2', variant: null }, 'NTSC-U', 'a'),
      lineFor('4902370504729', { id: 'f-zero-gx-gamecube', variant: null }, 'NTSC-U', 'b'),
      lineFor('0012345678905', null, undefined, 'c'),
    ]
    const rows = parseCSV(lotCSV(lot, byId, index, { usd_brl: 5.3417, date: '2026-11-30' }, 1.95))
    expect(rows[0]).toEqual(LOT_HEADER)
    expect(rows[1]).toEqual(['0083717200253', 'silent-hill-2-ps2', 'Silent Hill 2', 'ps2', 'NTSC-U', '', 'cib', '65.00', '347.21', '677.06', '5.3417', '2026-11-30'])
    // A Japanese box of a US entry has no price of its own.
    expect(rows[2].slice(4, 8)).toEqual(['NTSC-J', '', 'cib', ''])
    expect(rows[3].slice(0, 3)).toEqual(['0012345678905', '', ''])

    const usd = parseCSV(lotCSV(lot.slice(0, 1), byId, index, null, 1.95))
    expect(usd[1].slice(7)).toEqual(['65.00', '', '', '', ''])
  })
})

describe('a barcode reader seen in this browser', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('is unknown until one scans, and known after', () => {
    localStorage.clear()
    expect(readerSeen()).toBe(false)
    rememberReader()
    expect(readerSeen()).toBe(true)
  })

  it('reads as unknown, and does not throw, where storage is refused', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError')
    })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('denied', 'QuotaExceededError')
    })
    expect(() => rememberReader()).not.toThrow()
    expect(readerSeen()).toBe(false)
  })
})
