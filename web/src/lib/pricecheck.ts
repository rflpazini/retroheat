import type { BarcodeHit } from '@/lib/barcode'
import { DEFAULT_REGION, isRegion, regionFromBarcode, type Region } from '@/lib/region'
import type { Condition, Edition } from '@/lib/types'

/*
  The counter: scan a box, read what it asks, decide what to pay. Every
  figure here is in cents of a dollar, like the rest of the site, and the
  page converts for display; what a person types in reais is turned into
  dollars on the way in. Nothing on this page is stored anywhere but the
  browser: it is a calculator with a barcode reader in front of it.

  The margin is on cost, the way a buyer thinks ("I want 30% over what I
  paid"): the most to pay is what the sale leaves after fees and costs,
  divided by one plus the margin wanted.
*/

export interface CheckSettings {
  /** Marketplace commission and payment fee together, as a percentage of the sale. */
  feePct: number
  /** Shipping the seller pays, packaging and the like, per item, in cents of a dollar. */
  fixedCents: number
  /** The margin wanted over the purchase price, as a percentage. */
  marginPct: number
}

export const DEFAULT_SETTINGS: CheckSettings = { feePct: 0, fixedCents: 0, marginPct: 30 }

const SETTINGS_KEY = 'retroheat-check-settings'
const LOT_KEY = 'retroheat-check-lot'

function finite(n: unknown, fallback: number, min = 0, max = 1_000_000_000): number {
  return typeof n === 'number' && Number.isFinite(n) && n >= min && n <= max ? n : fallback
}

export function loadSettings(): CheckSettings {
  try {
    const raw = JSON.parse(localStorage.getItem(SETTINGS_KEY) ?? 'null') as Partial<CheckSettings> | null
    if (!raw) return DEFAULT_SETTINGS
    return {
      feePct: finite(raw.feePct, DEFAULT_SETTINGS.feePct, 0, 100),
      fixedCents: Math.round(finite(raw.fixedCents, DEFAULT_SETTINGS.fixedCents)),
      marginPct: finite(raw.marginPct, DEFAULT_SETTINGS.marginPct, 0, 1000),
    }
  } catch {
    return DEFAULT_SETTINGS
  }
}

export function saveSettings(s: CheckSettings): void {
  try {
    localStorage.setItem(SETTINGS_KEY, JSON.stringify(s))
  } catch {
    // Private browsing: the settings last until the tab closes.
  }
}

export interface Margin {
  /** What the copy should sell for: today's asking median at its condition. */
  sale: number | null
  /** The sale less fees and per-item costs. */
  net: number | null
  /** The most to pay and still make the margin wanted; never below zero. */
  maxBuy: number | null
  /** Net less the purchase price, when one was typed. */
  profit: number | null
  /** Profit over the purchase price, as a percentage. */
  marginPct: number | null
}

export function margin(sale: number | null, s: CheckSettings, buy: number | null): Margin {
  if (sale === null) return { sale, net: null, maxBuy: null, profit: null, marginPct: null }
  const net = Math.round(sale * (1 - s.feePct / 100)) - s.fixedCents
  const maxBuy = net > 0 ? Math.floor(net / (1 + s.marginPct / 100)) : 0
  const profit = buy === null ? null : net - buy
  const marginPct = profit === null || buy === null || buy <= 0 ? null : (profit / buy) * 100
  return { sale, net, maxBuy, profit, marginPct }
}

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
  /** What the seller asks, or what was paid, in cents of a dollar. */
  buy: number | null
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
    buy: null,
  }
}

export interface LotTotals {
  /** Lines with a price today. */
  priced: number
  sale: number
  maxBuy: number
  /** Lines with both a price and a purchase price; buy and profit cover only those. */
  compared: number
  buy: number
  profit: number
}

export function totals(lines: { margin: Margin; buy: number | null }[]): LotTotals {
  const t: LotTotals = { priced: 0, sale: 0, maxBuy: 0, compared: 0, buy: 0, profit: 0 }
  for (const { margin: m, buy } of lines) {
    if (m.sale === null) continue
    t.priced++
    t.sale += m.sale
    t.maxBuy += m.maxBuy ?? 0
    if (buy !== null && m.profit !== null) {
      t.compared++
      t.buy += buy
      t.profit += m.profit
    }
  }
  return t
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
