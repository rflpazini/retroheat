import type { BarcodeHit } from '@/lib/barcode'
import { toCSV } from '@/lib/csv'
import { DEFAULT_REGION, isRegion, regionFromBarcode, type Region } from '@/lib/region'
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

/** One box on the counter. */
export interface LotItem {
  key: string
  /** 13 digits, or null for a game picked by name. */
  code: string | null
  /** The catalog game, or null while the code is unknown. */
  gameId: string | null
  edition: Edition | null
  /** The box's own region when the code settles one (a JAN is Japanese). */
  region: Region | null
  condition: Condition
}

/** A scanned code as a counter line: the game when the code is known, and the region a JAN settles. */
export function lineFor(code: string, hit: BarcodeHit | null, entryRegion: string | undefined, key: string): LotItem {
  const jan = regionFromBarcode(code)
  const entry = isRegion(entryRegion) ? entryRegion : DEFAULT_REGION
  return {
    key,
    code,
    gameId: hit?.id ?? null,
    edition: hit?.variant ?? null,
    region: jan && jan !== entry ? jan : null,
    // A box was scanned, so it is presumed complete until the person says otherwise.
    condition: 'cib',
  }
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
      game?.title ?? '',
      game?.platform ?? '',
      item.region ?? game?.region ?? '',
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

const READER_KEY = 'retroheat-reader-seen'

/**
 * Whether a barcode reader has scanned in this browser. A reader in keyboard
 * mode is a keyboard, so the page cannot see one plugged in or paired; it
 * only knows one is there once a scan arrives faster than a hand types.
 */
export function readerSeen(): boolean {
  try {
    return localStorage.getItem(READER_KEY) !== null
  } catch {
    return false
  }
}

export function rememberReader(): void {
  try {
    localStorage.setItem(READER_KEY, new Date().toISOString())
  } catch {
    // The page still knows for this visit.
  }
}
