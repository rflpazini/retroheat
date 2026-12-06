import type { BarcodeHit } from '@/lib/barcode'
import { toCSV } from '@/lib/csv'
import { LANDED_FACTOR, type Currency } from '@/lib/currency'
import { copyFacts, ownRegion, type KnownGame } from '@/lib/library'
import type { Region } from '@/lib/region'
import type { CatalogGame, Condition, Edition, PriceEntry } from '@/lib/types'

/*
  The counter: scan a box, read what it asks. It measures and nothing else:
  the asking median at the condition in hand, in dollars or reais, the
  landed estimate, and a file of the list for whatever the reader does next.
  What to pay and what to sell for is the reader's work, not the meter's:
  RetroHeat shows the market and stays neutral about anyone's margin.
  Nothing on this page is stored anywhere but the browser.
*/

const LOT_KEY = 'retroheat-check-lot'

/**
 * A box and the shelf: added as a new copy, given to the copy of it that had
 * no barcode, found there already, or left for the person to place.
 */
export type ShelfOutcome =
  | { status: 'added' | 'attached' | 'had'; copyId: string }
  | { status: 'check'; reason: 'several' | 'region'; count: number }
  | { status: 'failed' }

/** One box on the counter. */
export interface LotItem {
  key: string
  /** 13 digits, or null for a game picked by name. */
  code: string | null
  /** The game, or null while the code is unknown or still being looked up. */
  gameId: string | null
  edition: Edition | null
  /** The box's own region when it is another release than its game (a JAN is Japanese, the database says a box is PAL). */
  region: Region | null
  condition: Condition
  /** The serial the database gives for the box, when it gives one. */
  serial?: string | null
  /** What putting the box on the shelf did, once it was put there or looked for there. */
  shelf?: ShelfOutcome
  /** A library game's title, platform and own region, which catalog.json cannot give; null for a catalog game. */
  title?: string | null
  platform?: string | null
  gameRegion?: string | null
}

/** A box just scanned: on the counter at once, in the order it came, while its code is looked up. */
export function pendingLine(code: string, key: string): LotItem {
  // A box was scanned, so it is presumed complete until the person says otherwise.
  return { key, code, gameId: null, edition: null, region: null, condition: 'cib' }
}

/**
 * What a found code tells its line: the game and its printing, the box's
 * region (only when it is another release than the game) and serial, and
 * for a library game its name and own region.
 */
export function foundLine(code: string | null, hit: BarcodeHit, game: KnownGame): Partial<LotItem> {
  const { region, serial } = copyFacts(code, hit.box, ownRegion(game))
  return {
    gameId: game.id,
    edition: hit.variant,
    region,
    serial,
    title: game.library ? game.title : null,
    platform: game.library ? game.platform : null,
    gameRegion: game.library ? ownRegion(game) : null,
  }
}

/** What a counter line records on the shelf: the box it came from, as the line has it. */
export function shelfFacts(item: LotItem): { barcode: string | null; edition: Edition | null; region: Region | null; serial: string | null } {
  return { barcode: item.code, edition: item.edition, region: item.region, serial: item.serial ?? null }
}

/**
 * Today's asking median for a line, or null: unknown game, no price at that
 * condition, or a box of another release than its entry prices, whose price
 * would be another market's.
 */
export function askingFor(item: LotItem, index: Map<string, PriceEntry>): number | null {
  if (!item.gameId || item.region !== null) return null
  return index.get(item.gameId)?.prices[item.condition] ?? null
}

export interface LotTotals {
  /** Lines with a price today. */
  priced: number
  asking: number
}

export function totals(asking: (number | null)[]): LotTotals {
  const priced = asking.filter((a): a is number => a !== null)
  return { priced: priced.length, asking: priced.reduce((s, a) => s + a, 0) }
}

export const LOT_HEADER = [
  'barcode',
  'game_id',
  'title',
  'platform',
  'region',
  'edition',
  'condition',
  'asking_usd',
  'asking_brl',
  'landed_brl',
  'usd_brl',
  'rate_date',
]

const amount = (cents: number | null) => (cents === null ? '' : (cents / 100).toFixed(2))

/**
 * The counter as a file: one row per box, dollars always, reais when a rate
 * is published (at that rate, and the landed estimate), so a spreadsheet can
 * do the buying and selling arithmetic its owner wants.
 */
export function lotCSV(
  lot: LotItem[],
  byId: Map<string, CatalogGame>,
  index: Map<string, PriceEntry>,
  rate: { usd_brl: number; date: string } | null,
  landedFactor: number,
): string {
  const rows = lot.map((item) => {
    const game = item.gameId ? byId.get(item.gameId) : undefined
    const asking = askingFor(item, index)
    const brl = asking !== null && rate ? Math.round(asking * rate.usd_brl) : null
    return [
      item.code ?? '',
      item.gameId ?? '',
      game?.title ?? item.title ?? '',
      game?.platform ?? item.platform ?? '',
      item.region ?? game?.region ?? item.gameRegion ?? '',
      item.edition ?? '',
      item.condition,
      amount(asking),
      amount(brl),
      amount(brl === null ? null : Math.round(brl * landedFactor)),
      rate ? String(rate.usd_brl) : '',
      rate?.date ?? '',
    ]
  })
  return toCSV([LOT_HEADER, ...rows])
}

export function loadLot(): LotItem[] {
  try {
    const raw = JSON.parse(sessionStorage.getItem(LOT_KEY) ?? '[]') as unknown
    return Array.isArray(raw) ? (raw as LotItem[]).filter((i) => i && typeof i.key === 'string') : []
  } catch {
    return []
  }
}

export function saveLot(lot: LotItem[]): void {
  try {
    sessionStorage.setItem(LOT_KEY, JSON.stringify(lot))
  } catch {
    // The list still works; it just does not survive a reload.
  }
}

/** A counter line's price, read three ways: the figure that leads, the other currency, and what it lands at. */
export interface Figures {
  main: string
  sub: string | null
  landed: string | null
}

const usd = (cents: number) => `US$ ${(cents / 100).toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`
/** Whole reais: at a counter nobody haggles over centavos. */
const brl = (cents: number) => `R$ ${Math.round(cents / 100).toLocaleString('pt-BR')}`

/**
 * An asking price as the counter shows it. The dollar figure is what eBay US
 * asks and never leaves the line; reais, at the day's PTAX, lead when the
 * page is in reais and follow when it is in dollars; landed is that in
 * Brazil. Without a published rate there are no reais to show.
 */
export function counterFigures(cents: number, rate: number | null, shown: Currency, landedFactor = LANDED_FACTOR): Figures {
  if (rate === null) return { main: usd(cents), sub: null, landed: null }
  const reais = cents * rate
  const landed = `landed ≈ ${brl(reais * landedFactor)}`
  if (shown === 'BRL') return { main: brl(reais), sub: `${usd(cents)} on eBay US`, landed }
  return { main: usd(cents), sub: `${brl(reais)} today`, landed }
}
