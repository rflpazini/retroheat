/*
  The hunt panel (/caca): listings a private collector finds on Brazilian
  marketplaces, shown only to the people the owner lets in (migration 0010).
  Everything here is pure: the page passes the clock and the shelf in, so the
  rules can be tested without either.

  Prices on this page are what the listing asks, in centavos of a real. They
  never go through the boards' dollar formatters, which would convert them a
  second time.
*/

export const HUNT_SOURCES = ['olx', 'enjoei', 'mercadolivre', 'facebook'] as const
export type HuntSource = (typeof HUNT_SOURCES)[number]

export type HuntKind = 'game' | 'console' | 'accessory' | 'lot' | 'unknown'
export type HuntAuthenticity = 'original' | 'copy' | 'unknown'

/** A row of public.hunt_listings, as the API returns it. Keep in step with 0010. */
export interface HuntListing {
  id: string
  source: HuntSource
  url: string
  title: string
  price_cents: number | null
  state: string | null
  city: string | null
  posted_at: string | null
  first_seen_at: string
  last_seen_at: string
  platform: string | null
  kind: HuntKind
  authenticity: HuntAuthenticity
  game_ids: string[]
  ref_cents: number | null
  discount_pct: number | null
  reasons: string[]
  thumb_url: string | null
  active: boolean
}

/** The platforms the panel hunts, in the order the filter offers them. */
export const HUNT_PLATFORMS = ['n64', 'ps2', 'ps1'] as const

export const SOURCE_LABELS: Record<HuntSource, string> = {
  olx: 'OLX',
  enjoei: 'Enjoei',
  mercadolivre: 'Mercado Livre',
  facebook: 'Facebook',
}

export const HUNT_PLATFORM_LABELS: Record<string, string> = { n64: 'N64', ps2: 'PS2', ps1: 'PS1' }

export interface HuntFilters {
  /** A platform id, or '' for all of them. */
  platform: string
  /** 'original': only listings read as original; 'no-copy': hide the ones read as copies; 'all'. */
  authenticity: 'original' | 'no-copy' | 'all'
  /** The most the listing may ask, in centavos; null for no limit. */
  max_cents: number | null
  /** A state's two letters, or '' for all of Brazil. */
  state: string
  /** Only listings at least this far under the yardstick, in percent; null for any. */
  min_discount: number | null
  /** Hide listings whose every game is already on the shelf. */
  hide_owned: boolean
  /** Only listings naming a saved game. */
  saved_only: boolean
  /** Words the title must contain, accents and case ignored. */
  text: string
}

export const DEFAULT_FILTERS: HuntFilters = {
  platform: '',
  authenticity: 'no-copy',
  max_cents: null,
  state: '',
  min_discount: null,
  hide_owned: false,
  saved_only: false,
  text: '',
}

/** What the page knows about the person's shelf, handed in so the rules stay pure. */
export interface ShelfView {
  owns: (gameId: string) => boolean
  saved: (gameId: string) => boolean
}

const fold = (s: string) =>
  s
    .normalize('NFD')
    .replace(/\p{M}/gu, '')
    .toLowerCase()

export function matches(l: HuntListing, f: HuntFilters, shelf: ShelfView): boolean {
  if (!l.active) return false
  if (f.platform && l.platform !== f.platform) return false
  if (f.authenticity === 'original' && l.authenticity !== 'original') return false
  if (f.authenticity === 'no-copy' && l.authenticity === 'copy') return false
  // A listing with no price cannot be under a limit, nor under the yardstick.
  if (f.max_cents !== null && (l.price_cents === null || l.price_cents > f.max_cents)) return false
  if (f.state && l.state !== f.state) return false
  if (f.min_discount !== null && (l.discount_pct === null || l.discount_pct < f.min_discount)) return false
  if (f.hide_owned && l.game_ids.length > 0 && l.game_ids.every(shelf.owns)) return false
  if (f.saved_only && !l.game_ids.some(shelf.saved)) return false
  const words = fold(f.text).split(/\s+/).filter(Boolean)
  if (words.length > 0) {
    const title = fold(l.title)
    if (!words.every((w) => title.includes(w))) return false
  }
  return true
}

/** The most listings the page keeps in memory; the oldest go first. */
export const HUNT_LIMIT = 500

const newestFirst = (a: HuntListing, b: HuntListing) =>
  b.first_seen_at.localeCompare(a.first_seen_at) || a.id.localeCompare(b.id)

const seenAt = (l: HuntListing) => Date.parse(l.last_seen_at)

/**
 * Folds incoming rows into the held ones, newest first. A row replaces the
 * one held for the same listing unless the held one was seen later; on a
 * tie the incoming row wins, because retiring a listing changes nothing but
 * `active`. Retired rows stay in the list, so a read taken before they were
 * retired cannot bring them back: the page shows visibleListings.
 *
 * Reads go in as `held` and what arrived live as `incoming`, so live wins
 * every tie and loses only to a read that saw the listing later.
 */
export function mergeListings(held: HuntListing[], incoming: HuntListing[]): HuntListing[] {
  const byId = new Map(held.map((l) => [l.id, l]))
  for (const l of incoming) {
    const cur = byId.get(l.id)
    if (cur && seenAt(cur) > seenAt(l)) continue
    byId.set(l.id, l)
  }
  return [...byId.values()].sort(newestFirst)
}

/** The listings the page shows: the active ones, newest first, at most HUNT_LIMIT. */
export function visibleListings(list: HuntListing[]): HuntListing[] {
  return list.filter((l) => l.active).slice(0, HUNT_LIMIT)
}

/** How long ago a listing was first seen, short and in Portuguese. */
export function ageLabel(iso: string, now: number): string {
  const then = Date.parse(iso)
  if (!Number.isFinite(then)) return ''
  const min = Math.floor((now - then) / 60_000)
  if (min < 1) return 'agora'
  if (min < 60) return `há ${min} min`
  const h = Math.floor(min / 60)
  if (h < 24) return `há ${h} h`
  return `há ${Math.floor(h / 24)} d`
}

/** A listing's price in reais: whole reais from R$ 100 up, centavos below. */
export function reais(cents: number | null): string {
  if (cents === null) return 'sem preço'
  const r = cents / 100
  if (r >= 100) return `R$ ${Math.round(r).toLocaleString('pt-BR')}`
  return `R$ ${r.toLocaleString('pt-BR', { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`
}

/**
 * Reads a reais amount typed in a filter ("150", "1.200", "89,90") as
 * centavos; null when the field is empty or is not a number.
 */
export function parseReais(input: string): number | null {
  const s = input.trim().replace(/^r\$\s*/i, '')
  if (!s) return null
  if (!/^\d{1,3}(\.\d{3})*(,\d{1,2})?$|^\d+(,\d{1,2})?$/.test(s)) return null
  const [whole, frac = ''] = s.replace(/\./g, '').split(',')
  return Number(whole) * 100 + Number(frac.padEnd(2, '0'))
}

/**
 * The collector writes reasons as 'kind:word' ('copy:paralela',
 * 'original:playtronic'); the panel says them in a line. Anything else is
 * printed as written.
 */
export function reasonText(reason: string): string {
  const i = reason.indexOf(':')
  if (i < 0) return reason
  const kind = reason.slice(0, i)
  const word = reason.slice(i + 1)
  switch (kind) {
    case 'copy':
      return `cópia? “${word}”`
    case 'original':
      return `original: “${word}”`
    case 'lot':
      return `lote: ${word}`
    // Not the game itself, or not working: the collector gives these no
    // reference and never rings for them.
    case 'part':
      return `peça: ${word}`
    case 'merch':
      return `produto: ${word}`
    case 'broken':
      return word === 'defeito' ? 'com defeito' : `defeito: “${word}”`
    default:
      return reason
  }
}

const KEY = 'retroheat-hunt-filters'

/** The filters last used on this device, or the defaults. */
export function loadFilters(): HuntFilters {
  try {
    const raw = localStorage.getItem(KEY)
    if (!raw) return DEFAULT_FILTERS
    const parsed = JSON.parse(raw) as Partial<HuntFilters>
    return { ...DEFAULT_FILTERS, ...parsed }
  } catch {
    return DEFAULT_FILTERS
  }
}

export function saveFilters(f: HuntFilters): void {
  try {
    localStorage.setItem(KEY, JSON.stringify(f))
  } catch {
    // A private window without storage starts from the defaults next time.
  }
}
