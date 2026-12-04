import type { FxRate } from './currency'

export type Condition = 'loose' | 'cib' | 'new'

export const CONDITIONS: Condition[] = ['loose', 'cib', 'new']

/** Cents per condition, for files that carry one figure rather than a full Price. */
export type PriceMap = Partial<Record<Condition, number>>

export const PLATFORMS = ['ps2', 'ps3', 'gamecube', 'psp', 'vita', 'snes', 'n64', 'dreamcast', 'gb', 'gbc', 'gba'] as const
export type Platform = (typeof PLATFORMS)[number]

export const PLATFORM_LABELS: Record<Platform, string> = {
  ps2: 'PlayStation 2',
  ps3: 'PlayStation 3',
  gamecube: 'GameCube',
  psp: 'PSP',
  vita: 'PS Vita',
  snes: 'Super Nintendo',
  n64: 'Nintendo 64',
  dreamcast: 'Dreamcast',
  gb: 'Game Boy',
  gbc: 'Game Boy Color',
  gba: 'Game Boy Advance',
}

export const PLATFORM_SHORT: Record<Platform, string> = {
  ps2: 'PS2',
  ps3: 'PS3',
  gamecube: 'GCN',
  psp: 'PSP',
  vita: 'VITA',
  snes: 'SNES',
  n64: 'N64',
  dreamcast: 'DC',
  gb: 'GB',
  gbc: 'GBC',
  gba: 'GBA',
}

/** The short label of a platform id, or the id in capitals for a platform this build does not list yet. */
export function platformShort(platform: string): string {
  return (PLATFORM_SHORT as Record<string, string>)[platform] ?? platform.toUpperCase()
}

export const CONDITION_LABELS: Record<Condition, string> = {
  loose: 'Loose',
  cib: 'Complete',
  new: 'Sealed',
}

/**
 * Which printing of a release a copy is: the catalog's variants
 * (internal/catalog/catalog.go) without "none", which is null on a copy.
 * A Greatest Hits box and a black label share a game but not a barcode.
 */
export type Edition = 'black-label' | 'greatest-hits' | 'players-choice' | 'platinum'

export const EDITIONS: Edition[] = ['black-label', 'greatest-hits', 'players-choice', 'platinum']

export const EDITION_LABELS: Record<Edition, string> = {
  'black-label': 'Black Label',
  'greatest-hits': 'Greatest Hits',
  'players-choice': "Player's Choice",
  platinum: 'Platinum',
}

export interface Price {
  median_cents: number
  /** Most common whole-dollar price point. Absent when the provider supplies a single figure. */
  mode_cents?: number
  /** Bounds of the middle half of the asking prices. Absent when the provider supplies a single figure. */
  q1_cents?: number
  q3_cents?: number
  n: number
}

export interface Prices {
  loose?: Price
  cib?: Price
  new?: Price
}

/** One smoothed series per condition, so each price column charts its own. */
export interface Sparks {
  loose?: number[]
  cib?: number[]
  new?: number[]
}

export interface LatestGame {
  id: string
  title: string
  region: string
  variant: string
  prices: Prices
  pct_1d: number | null
  pct_7d: number | null
  pct_30d: number | null
  sparks: Sparks
  stale: boolean
  as_of: string
  /** Priced weekly for the shelves that hold it and kept off the trending boards; as_of is the day of that price. */
  shelf_only?: boolean
}

export interface LatestFile {
  platform: Platform
  as_of: string
  source: string
  price_kind: string
  games: LatestGame[]
}

export interface Annotation {
  date: string
  note: string
  source_url?: string
}

export interface TrendEntry {
  id: string
  title: string
  platform: Platform
  headline_condition: Condition
  price_cents: number
  /** Latest median per condition with enough listings behind it. Absent in files written before it was recorded. */
  prices?: PriceMap
  /** Raw change against the previous day's point; noisy by design. */
  pct_1d: number | null
  pct_7d: number | null
  pct_30d: number | null
  score: number
  spark: number[]
  annotation?: Annotation
}

export interface TrendingFile {
  board: string
  as_of: string
  entries: TrendEntry[]
}

export interface Meta {
  generated_at: string
  source: string
  price_kind: string
  counts: {
    tracked: number
    ok: number
    stale: number
    failed: number
    /** Shelf-only games carried on their weekly schedule: no call spent, not stale. */
    weekly?: number
    /** Games per board, so a page that only needs the number never downloads the board. */
    per_platform?: Partial<Record<Platform, number>>
  }
  api_calls_used: number
  platforms: Platform[]
  /** Classifier series version the run wrote; absent from runs before versioning. */
  series_version?: number
  /** One dollar in reais, for showing prices in reais; absent until a rate has been read. */
  fx?: FxRate
}

export interface HistoryPoint {
  d: string
  r: 'd' | 'w'
  loose: number | null
  cib: number | null
  new: number | null
  nl: number
  nc: number
  nn: number
  /**
   * Classifier series version that produced the point. Absent on points
   * written before versioning existed, which the site treats as version 0.
   * Points of different versions are different series: the chart draws the
   * older ones dashed and nothing is measured across the change.
   */
  v?: number
}

export interface HistoryFile {
  id: string
  points: HistoryPoint[]
}

/** The editorial facts a list or a search result shows. */
export interface CatalogInfo {
  developer?: string
  publisher?: string
  year?: number
  genre?: string
  cover_url?: string
}

/** Everything a contributor wrote about a release; the paragraphs live in games/<id>.json. */
export interface GameInfo extends CatalogInfo {
  /** Short factual description, normally the Wikipedia lead; about_url credits it. */
  about?: string
  about_url?: string
  trivia?: string
  why?: string
}

/**
 * One row of catalog.json. The file is fetched on every search and every
 * shelf, so it carries only what a list needs to name a game.
 */
export interface CatalogGame {
  id: string
  title: string
  platform: Platform
  region: string
  variant: string
  igdb_id?: number
  info?: CatalogInfo
  /** In the catalog so shelves can hold it: priced weekly, never on a trending board. */
  shelf_only?: boolean
}

export interface CatalogFile {
  as_of: string
  games: CatalogGame[]
}

/** games/<id>.json: what a game page shows beyond the prices. */
export interface GameDetail {
  id: string
  title: string
  platform: Platform
  region: string
  variant: string
  igdb_id?: number
  ebay_url?: string
  info?: GameInfo
  annotation?: Annotation
  /** How many people keep and want the game, from the accounts; each figure only from three people up, else absent. */
  shelf?: { owned?: number; saved?: number }
  /** Priced weekly for shelves, never ranked. */
  shelf_only?: boolean
}

/** One game in prices.json: latest medians, the week's move, staleness. */
export interface PriceEntry {
  prices: PriceMap
  pct_7d: number | null
  stale?: boolean
}

export interface PriceIndexFile {
  as_of: string
  games: Record<string, PriceEntry>
}
