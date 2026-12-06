import { describe, expect, it } from 'vitest'
import type { BarcodeHit } from './barcode'
import { parseCSV } from './csv'
import type { KnownGame } from './library'
import { LOT_HEADER, askingFor, counterFigures, foundLine, lotCSV, pendingLine, shelfFacts, totals, type LotItem } from './pricecheck'
import type { CatalogGame, PriceEntry } from './types'
import { fakeCode } from '../test/fake-library'

const index = new Map<string, PriceEntry>([
  ['silent-hill-2-ps2', { prices: { loose: 2500, cib: 6500 }, pct_7d: null }],
  ['f-zero-gx-gamecube', { prices: { cib: 9000 }, pct_7d: null }],
])
const byId = new Map<string, CatalogGame>([
  ['silent-hill-2-ps2', { id: 'silent-hill-2-ps2', title: 'Silent Hill 2', platform: 'ps2', region: 'NTSC-U', variant: 'none' }],
  ['f-zero-gx-gamecube', { id: 'f-zero-gx-gamecube', title: 'F-Zero GX', platform: 'gamecube', region: 'NTSC-U', variant: 'none' }],
])

const sh2 = byId.get('silent-hill-2-ps2')!
const fzero = byId.get('f-zero-gx-gamecube')!
// A made-up US PS2 game the catalog does not price, and a made-up code for its box.
const QUEST = fakeCode('200000000001')
// A made-up code with a Japanese prefix.
const JAPANESE = fakeCode('490000000001')
const questBox = { title: 'Made-Up Quest', platform: 'ps2', region: 'NTSC-U', serial: 'SLUS-00001', gameRegion: 'NTSC-U' }
const quest: KnownGame = { id: 'made-up-quest-ps2', title: 'Made-Up Quest', platform: 'ps2', region: 'NTSC-U', variant: 'none', library: true }

/** A line as the counter has it once its code was looked up. */
const lineFor = (code: string, hit: BarcodeHit | null, game: KnownGame | undefined, key: string): LotItem => ({
  ...pendingLine(code, key),
  ...(hit && game ? foundLine(code, hit, game) : {}),
})

describe('a box on the counter', () => {
  it('goes on as complete the moment it is scanned, before its code is looked up', () => {
    expect(pendingLine(QUEST, 'k0')).toEqual({ key: 'k0', code: QUEST, gameId: null, edition: null, region: null, condition: 'cib' })
  })

  it('takes its game and printing once found', () => {
    const line = lineFor('0000001000023', { id: 'silent-hill-2-ps2', variant: 'greatest-hits' }, sh2, 'k1')
    expect(line).toMatchObject({ gameId: 'silent-hill-2-ps2', edition: 'greatest-hits', condition: 'cib', region: null, title: null })
  })

  it('marks a Japanese box of an entry that prices another release', () => {
    expect(lineFor('4900000000207', { id: 'f-zero-gx-gamecube', variant: null }, fzero, 'k2').region).toBe('NTSC-J')
    expect(lineFor('4900000000207', { id: 'f-zero-gx-gamecube', variant: null }, { ...fzero, region: 'NTSC-J' }, 'k3').region).toBeNull()
  })

  it('marks a box the database says is another release, and keeps its serial', () => {
    const pal = lineFor(QUEST, { id: 'silent-hill-2-ps2', variant: null, box: { ...questBox, region: 'PAL', serial: 'SLES-00002' } }, sh2, 'k5')
    expect(pal).toMatchObject({ region: 'PAL', serial: 'SLES-00002' })
  })

  it('names a library game on the line itself, with its own region, and marks only a box of another release', () => {
    expect(lineFor(QUEST, { id: quest.id, variant: null, box: questBox }, quest, 'k6')).toMatchObject({
      gameId: 'made-up-quest-ps2',
      title: 'Made-Up Quest',
      platform: 'ps2',
      gameRegion: 'NTSC-U',
      region: null,
      serial: 'SLUS-00001',
    })
    expect(lineFor(QUEST, { id: quest.id, variant: null, box: { ...questBox, region: 'PAL' } }, quest, 'k7').region).toBe('PAL')
    // A game released in none of the three regions keeps its box's region as printed.
    const elsewhere = { ...quest, region: '' }
    expect(lineFor(QUEST, { id: quest.id, variant: null, box: { ...questBox, gameRegion: null } }, elsewhere, 'k8')).toMatchObject({ region: 'NTSC-U', gameRegion: null })
  })

  it('keeps an unknown code with no game', () => {
    expect(lineFor('0000009000018', null, undefined, 'k4').gameId).toBeNull()
  })
})

describe('a counter line going on the shelf', () => {
  it('records the box as the line has it', () => {
    const line = lineFor(QUEST, { id: quest.id, variant: null, box: { ...questBox, region: 'PAL' } }, quest, 'a')
    expect(shelfFacts(line)).toEqual({ barcode: QUEST, edition: null, region: 'PAL', serial: 'SLUS-00001' })
    const jp = lineFor(JAPANESE, { id: 'f-zero-gx-gamecube', variant: null }, fzero, 'b')
    expect(shelfFacts(jp)).toEqual({ barcode: JAPANESE, edition: null, region: 'NTSC-J', serial: null })
  })
})

describe('askingFor', () => {
  it('reads the price at the condition in hand, and none for another release', () => {
    const us = lineFor('0000001000016', { id: 'silent-hill-2-ps2', variant: null }, sh2, 'a')
    expect(askingFor(us, index)).toBe(6500)
    expect(askingFor({ ...us, condition: 'loose' }, index)).toBe(2500)
    expect(askingFor({ ...us, condition: 'new' }, index)).toBeNull()
    const jp = lineFor('4900000000207', { id: 'f-zero-gx-gamecube', variant: null }, fzero, 'b')
    expect(askingFor(jp, index)).toBeNull()
  })

  it('has no price for a library game, which the catalog does not price yet', () => {
    expect(askingFor(lineFor(QUEST, { id: quest.id, variant: null, box: questBox }, quest, 'c'), index)).toBeNull()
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
      lineFor('0000001000016', { id: 'silent-hill-2-ps2', variant: null }, sh2, 'a'),
      lineFor('4900000000207', { id: 'f-zero-gx-gamecube', variant: null }, fzero, 'b'),
      lineFor('0000009000018', null, undefined, 'c'),
      lineFor(QUEST, { id: quest.id, variant: null, box: questBox }, quest, 'd'),
    ]
    const rows = parseCSV(lotCSV(lot, byId, index, { usd_brl: 5.3417, date: '2026-11-30' }, 1.95))
    expect(rows[0]).toEqual(LOT_HEADER)
    expect(rows[1]).toEqual(['0000001000016', 'silent-hill-2-ps2', 'Silent Hill 2', 'ps2', 'NTSC-U', '', 'cib', '65.00', '347.21', '677.06', '5.3417', '2026-11-30'])
    // A Japanese box of a US entry has no price of its own.
    expect(rows[2].slice(4, 8)).toEqual(['NTSC-J', '', 'cib', ''])
    expect(rows[3].slice(0, 3)).toEqual(['0000009000018', '', ''])
    // A library game is named from its line, with no price.
    expect(rows[4].slice(0, 8)).toEqual([QUEST, 'made-up-quest-ps2', 'Made-Up Quest', 'ps2', 'NTSC-U', '', 'cib', ''])

    const usd = parseCSV(lotCSV(lot.slice(0, 1), byId, index, null, 1.95))
    expect(usd[1].slice(7)).toEqual(['65.00', '', '', '', ''])
  })
})

describe('counterFigures', () => {
  // $49.99 at R$ 5.37 is R$ 268.45; landed at 1.95 is R$ 523.48.
  it('reads in reais first when the page shows reais, with the dollar figure always under it', () => {
    expect(counterFigures(4999, 5.37, 'BRL')).toEqual({ main: 'R$ 268', sub: 'US$ 49.99 on eBay US', landed: 'landed ≈ R$ 523' })
  })

  it('keeps the dollar first when the page shows dollars, and still says what it is in reais today', () => {
    expect(counterFigures(4999, 5.37, 'USD')).toEqual({ main: 'US$ 49.99', sub: 'R$ 268 today', landed: 'landed ≈ R$ 523' })
  })

  it('groups thousands the Brazilian way', () => {
    expect(counterFigures(130000, 5.37, 'BRL')).toEqual({ main: 'R$ 6.981', sub: 'US$ 1,300.00 on eBay US', landed: 'landed ≈ R$ 13.613' })
  })

  it('invents no reais without a published rate', () => {
    expect(counterFigures(4999, null, 'BRL')).toEqual({ main: 'US$ 49.99', sub: null, landed: null })
  })
})
