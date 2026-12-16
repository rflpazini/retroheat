import { beforeEach, describe, expect, it } from 'vitest'
import {
  DEFAULT_FILTERS,
  HUNT_LIMIT,
  ageLabel,
  loadFilters,
  matches,
  mergeListings,
  parseReais,
  reais,
  reasonText,
  saveFilters,
  visibleListings,
  type HuntFilters,
  type ShelfView,
} from './hunt'
import { listing } from '../test/hunt'

const nothing: ShelfView = { owns: () => false, saved: () => false }
const all = (f: Partial<HuntFilters>): HuntFilters => ({ ...DEFAULT_FILTERS, authenticity: 'all', ...f })

describe('matches', () => {
  it('hides copies by default and keeps the unknown ones', () => {
    expect(matches(listing({ id: 'olx:1', authenticity: 'copy' }), DEFAULT_FILTERS, nothing)).toBe(false)
    expect(matches(listing({ id: 'olx:2', authenticity: 'unknown' }), DEFAULT_FILTERS, nothing)).toBe(true)
    expect(matches(listing({ id: 'olx:3', authenticity: 'original' }), DEFAULT_FILTERS, nothing)).toBe(true)
  })

  it('keeps only originals when asked', () => {
    const f = all({ authenticity: 'original' })
    expect(matches(listing({ id: 'olx:1', authenticity: 'unknown' }), f, nothing)).toBe(false)
    expect(matches(listing({ id: 'olx:2', authenticity: 'original' }), f, nothing)).toBe(true)
  })

  it('never shows an inactive listing', () => {
    expect(matches(listing({ id: 'olx:1', active: false }), all({}), nothing)).toBe(false)
  })

  it('filters by platform and state', () => {
    const l = listing({ id: 'olx:1', platform: 'ps2', state: 'RJ' })
    expect(matches(l, all({ platform: 'n64' }), nothing)).toBe(false)
    expect(matches(l, all({ platform: 'ps2', state: 'RJ' }), nothing)).toBe(true)
    expect(matches(l, all({ state: 'SP' }), nothing)).toBe(false)
  })

  it('holds the price limit, and a listing with no price never passes one', () => {
    const f = all({ max_cents: 15000 })
    expect(matches(listing({ id: 'olx:1', price_cents: 15000 }), f, nothing)).toBe(true)
    expect(matches(listing({ id: 'olx:2', price_cents: 15001 }), f, nothing)).toBe(false)
    expect(matches(listing({ id: 'olx:3', price_cents: null }), f, nothing)).toBe(false)
    expect(matches(listing({ id: 'olx:4', price_cents: null }), all({}), nothing)).toBe(true)
  })

  it('holds the discount floor, and a listing without a yardstick never passes one', () => {
    const f = all({ min_discount: 30 })
    expect(matches(listing({ id: 'olx:1', discount_pct: 30 }), f, nothing)).toBe(true)
    expect(matches(listing({ id: 'olx:2', discount_pct: 29 }), f, nothing)).toBe(false)
    expect(matches(listing({ id: 'olx:3', discount_pct: null }), f, nothing)).toBe(false)
  })

  it('hides a listing only when every game in it is already on the shelf', () => {
    const shelf: ShelfView = { owns: (id) => id === 'a', saved: () => false }
    const f = all({ hide_owned: true })
    expect(matches(listing({ id: 'olx:1', game_ids: ['a'] }), f, shelf)).toBe(false)
    expect(matches(listing({ id: 'olx:2', game_ids: ['a', 'b'] }), f, shelf)).toBe(true)
    expect(matches(listing({ id: 'olx:3', game_ids: [] }), f, shelf)).toBe(true)
  })

  it('keeps only listings naming a saved game when asked', () => {
    const shelf: ShelfView = { owns: () => false, saved: (id) => id === 'b' }
    const f = all({ saved_only: true })
    expect(matches(listing({ id: 'olx:1', game_ids: ['a', 'b'] }), f, shelf)).toBe(true)
    expect(matches(listing({ id: 'olx:2', game_ids: ['a'] }), f, shelf)).toBe(false)
    expect(matches(listing({ id: 'olx:3', game_ids: [] }), f, shelf)).toBe(false)
  })

  it('finds every word of the search in the title, ignoring accents and case', () => {
    const l = listing({ id: 'olx:1', title: 'Cartucho ORIGINAL Zélda 64 Playtronic' })
    expect(matches(l, all({ text: 'zelda original' }), nothing)).toBe(true)
    expect(matches(l, all({ text: '  zelda   ' }), nothing)).toBe(true)
    expect(matches(l, all({ text: 'zelda mario' }), nothing)).toBe(false)
  })
})

describe('mergeListings', () => {
  it('puts a new listing first and replaces one seen again', () => {
    const old = listing({ id: 'olx:1', first_seen_at: '2026-12-16T10:00:00Z', price_cents: 20000 })
    const repriced = { ...old, price_cents: 15000, last_seen_at: '2026-12-16T12:30:00Z' }
    const fresh = listing({ id: 'olx:2', first_seen_at: '2026-12-16T11:00:00Z' })
    const merged = mergeListings([old], [repriced, fresh])
    expect(merged.map((l) => l.id)).toEqual(['olx:2', 'olx:1'])
    expect(merged[1]!.price_cents).toBe(15000)
  })

  it('never lets an older copy replace a newer one, whichever arrives last', () => {
    // A read that left before an update and lands after it.
    const newer = listing({ id: 'olx:1', price_cents: 15000, last_seen_at: '2026-12-16T12:30:00Z' })
    const older = { ...newer, price_cents: 20000, last_seen_at: '2026-12-16T12:00:00Z' }
    expect(mergeListings([newer], [older])[0]!.price_cents).toBe(15000)
    expect(mergeListings([older], [newer])[0]!.price_cents).toBe(15000)
  })

  it('takes the incoming copy when both were seen at the same moment', () => {
    // The collector retires a listing without touching last_seen_at, so the
    // retirement and the copy it retires tie: the live one is incoming.
    const l = listing({ id: 'olx:1' })
    const retired = { ...l, active: false }
    expect(mergeListings([l], [retired])[0]!.active).toBe(false)
    expect(mergeListings([retired], [l])[0]!.active).toBe(true)
  })

  it('keeps a retired listing, so a late copy of it cannot bring it back', () => {
    const l = listing({ id: 'olx:1' })
    const held = mergeListings([], [{ ...l, active: false }])
    expect(held).toHaveLength(1)
    // The read that started before the retirement lands now: it is held, the
    // retirement is what is on screen.
    expect(visibleListings(mergeListings([l], held))).toEqual([])
  })
})

describe('visibleListings', () => {
  it('leaves out retired listings', () => {
    const l = listing({ id: 'olx:1' })
    expect(visibleListings([l, { ...l, id: 'olx:2', active: false }]).map((x) => x.id)).toEqual(['olx:1'])
  })

  it('keeps at most HUNT_LIMIT, newest first', () => {
    const many = Array.from({ length: HUNT_LIMIT + 5 }, (_, i) =>
      listing({ id: `olx:${i}`, first_seen_at: new Date(Date.UTC(2026, 11, 1) + i * 60_000).toISOString() }),
    )
    const shown = visibleListings(mergeListings([], many))
    expect(shown).toHaveLength(HUNT_LIMIT)
    expect(shown[0]!.id).toBe(`olx:${HUNT_LIMIT + 4}`)
  })
})

describe('the words on a row', () => {
  const now = Date.parse('2026-12-16T12:00:00Z')

  it('says how long ago, in Portuguese', () => {
    expect(ageLabel('2026-12-16T11:59:30Z', now)).toBe('agora')
    expect(ageLabel('2026-12-16T11:55:00Z', now)).toBe('há 5 min')
    expect(ageLabel('2026-12-16T09:00:00Z', now)).toBe('há 3 h')
    expect(ageLabel('2026-12-13T12:00:00Z', now)).toBe('há 3 d')
    expect(ageLabel('not a date', now)).toBe('')
  })

  it('writes reais as a Brazilian reads them', () => {
    expect(reais(8990)).toBe('R$ 89,90')
    expect(reais(15000)).toBe('R$ 150')
    expect(reais(123456)).toBe('R$ 1.235')
    expect(reais(null)).toBe('sem preço')
  })

  it('reads the amounts typed in the filter', () => {
    expect(parseReais('150')).toBe(15000)
    expect(parseReais('R$ 89,90')).toBe(8990)
    expect(parseReais('1.200')).toBe(120000)
    expect(parseReais('89,9')).toBe(8990)
    expect(parseReais('')).toBeNull()
    expect(parseReais('abc')).toBeNull()
    expect(parseReais('1,2,3')).toBeNull()
  })

  it('says the collector’s reasons in a line', () => {
    expect(reasonText('copy:paralela')).toBe('cópia? “paralela”')
    expect(reasonText('original:playtronic')).toBe('original: “playtronic”')
    expect(reasonText('lot:3 jogos')).toBe('lote: 3 jogos')
    // A piece, merchandise or a broken item: the collector gives these no
    // reference and never rings for them, and the row says why.
    expect(reasonText('part:manual')).toBe('peça: manual')
    expect(reasonText('part:sem o jogo')).toBe('peça: sem o jogo')
    expect(reasonText('merch:camiseta')).toBe('produto: camiseta')
    expect(reasonText('broken:não liga')).toBe('defeito: “não liga”')
    expect(reasonText('broken:defeito')).toBe('com defeito')
    expect(reasonText('free text')).toBe('free text')
    expect(reasonText('other:thing')).toBe('other:thing')
  })
})

describe('the filters remembered on this device', () => {
  beforeEach(() => localStorage.clear())

  it('start from the defaults and come back as saved', () => {
    expect(loadFilters()).toEqual(DEFAULT_FILTERS)
    const f = { ...DEFAULT_FILTERS, platform: 'n64', max_cents: 20000 }
    saveFilters(f)
    expect(loadFilters()).toEqual(f)
  })

  it('fall back to the defaults when what is stored is not readable', () => {
    localStorage.setItem('retroheat-hunt-filters', '{not json')
    expect(loadFilters()).toEqual(DEFAULT_FILTERS)
  })
})
