import { createContext, useContext, useEffect, useMemo, useState } from 'react'
import { lookupBarcode, type BarcodeHit, type BarcodeIndexFile, type BoxFacts } from '@/lib/barcode'
import { loadOptional, type Loadable } from '@/lib/data'
import { DEFAULT_REGION, isRegion, normalizeSerial, regionFromBarcode, type Region } from '@/lib/region'
import { parse, rank } from '@/lib/search'
import { LookupRefused, type CodeRow } from '@/lib/shelf'
import { supabaseEnv } from '@/lib/supabase'
import type { CatalogFile, CatalogGame, Edition, Platform } from '@/lib/types'

/*
  The game library: every retail game of a platform, named, in every
  region, without a price. The catalog prices a few hundred games per
  platform; the library names the rest, so a box nobody priced still scans
  as the game it is and can sit on a shelf. Pricing starts once a library
  game is on someone's shelf, with the next weekly check.

  It lives in the database (migration 0009), and the site holds none of it:
  - a scanned code is asked of lookup_barcode, one at a time, by a signed-in
    person (the account does that, since it holds the session);
  - games, which are public facts, are asked of search_games (by title, for
    picking a game by hand) and games_by_ids (for a shelf or a page holding a
    game catalog.json does not list), with the anonymous key, so a visitor
    reading a public shelf never loads the Supabase SDK.
  Barcodes never reach the site's files or this module's answers: a code
  appears only because the person in front of the screen scanned it.
*/

/** A game as search_games and games_by_ids answer: never a code. */
export interface LibraryGame {
  id: string
  title: string
  platform: string
  /** The first region it was released in among the three the site knows; null for none of them. */
  region: string | null
  year: number | null
  in_catalog: boolean
}

/** Where games are asked for: the database by default, a fake in tests. */
export interface GameSource {
  /** Games whose title has every word of the query (2 characters at least), the catalog's first. */
  search(query: string, platform?: string | null): Promise<LibraryGame[]>
  /** The games among these ids the database knows. */
  byIds(ids: string[]): Promise<LibraryGame[]>
}

/** How many games a search brings back. */
export const SEARCH_LIMIT = 20
/** The most ids games_by_ids takes in one call (0009). */
export const IDS_PER_CALL = 500
/** The shortest query search_games answers. */
export const MIN_QUERY = 2
/** How long typing has to pause before a search goes out. */
export const SEARCH_DEBOUNCE_MS = 250

/** Calls a function the anonymous key may call; null when the site has no database. */
async function call<T>(name: string, args: Record<string, unknown>): Promise<T | null> {
  const env = supabaseEnv()
  if (!env) return null
  const res = await fetch(`${env.url}/rest/v1/rpc/${name}`, {
    method: 'POST',
    headers: { apikey: env.anonKey, Authorization: `Bearer ${env.anonKey}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(args),
  })
  if (!res.ok) throw new Error(`${name} failed (${res.status})`)
  return (await res.json()) as T
}

/** The site's games, from the database's two public functions. */
export const restGames: GameSource = {
  search: async (query, platform = null) =>
    (await call<LibraryGame[]>('search_games', { p_query: query, p_platform: platform, p_limit: SEARCH_LIMIT })) ?? [],
  byIds: async (ids) => (ids.length ? ((await call<LibraryGame[]>('games_by_ids', { p_ids: ids })) ?? []) : []),
}

export const GameSourceContext = createContext<GameSource>(restGames)
export const useGameSource = (): GameSource => useContext(GameSourceContext)

/** A game the site can name: a catalog entry, or (library: true) one the catalog does not price yet. */
export type KnownGame = CatalogGame & { library?: true }

/** A library game in the shape the pages list games in; its region is "" when it is none of the three. */
function fromRow(row: LibraryGame): KnownGame {
  const game: KnownGame = { id: row.id, title: row.title, platform: row.platform as Platform, region: row.region ?? '', variant: 'none', library: true }
  if (row.year) game.info = { year: row.year }
  return game
}

/**
 * What a scan found: a game; a code nobody knows; or no answer, because the
 * person is signed out, has used up the day's lookups, or nothing could be
 * asked at all.
 */
export type Lookup = { kind: 'hit'; hit: BarcodeHit } | { kind: 'unknown' } | { kind: 'failed' } | { kind: 'signed-out' } | { kind: 'limit' }

/** The database's lookup of one code, as the account offers it to a signed-in person. */
export type CodeLookup = (code: string) => Promise<CodeRow | null>

/** data/barcodes.json, the catalog's own codes, until the collector stops publishing them. */
export const siteIndex = (): Promise<BarcodeIndexFile | null> => loadOptional<BarcodeIndexFile>('barcodes.json')

function hitOf(row: CodeRow): BarcodeHit {
  const box: BoxFacts = { title: row.title, platform: row.platform, region: row.region ?? '', gameRegion: row.game_region }
  if (row.serial) box.serial = row.serial
  return { id: row.game_id, variant: (row.variant as Edition | null) ?? null, box }
}

/**
 * The game a normalized code belongs to. The reader's own pairings come
 * first, then the database (signed in), then the catalog's own barcodes,
 * which keep catalog games scanning for someone signed out, or when the
 * database cannot be reached. The database not knowing a code settles it as
 * unknown. Otherwise a miss says why there is no answer: signed out, the
 * day's lookups used up, or nothing reachable ("failed", not "unknown": the
 * box may well be a game the database knows, and offering it for pairing by
 * hand would invite a wrong pairing). A store without the lookup (0009 not
 * applied) is taken as one that does not know the code, as before it.
 */
export async function findBarcode(
  code: string,
  pairs: Map<string, string>,
  lookup: CodeLookup | null,
  index: () => Promise<BarcodeIndexFile | null> = siteIndex,
): Promise<Lookup> {
  const yours = pairs.get(code)
  if (yours) return { kind: 'hit', hit: { id: yours, variant: null } }
  let answered = false
  let refused: 'signed-out' | 'limit' | null = lookup ? null : 'signed-out'
  let failed = false
  if (lookup) {
    try {
      const row = await lookup(code)
      if (row) return { kind: 'hit', hit: hitOf(row) }
      answered = true
    } catch (e) {
      if (!(e instanceof LookupRefused)) failed = true
      else if (e.reason === 'signed-out' || e.reason === 'limit') refused = e.reason
    }
  }
  try {
    const hit = lookupBarcode(code, await index(), new Map())
    if (hit) return { kind: 'hit', hit }
  } catch {
    failed = true
  }
  if (answered) return { kind: 'unknown' }
  if (refused === 'limit') return { kind: 'limit' }
  if (failed) return { kind: 'failed' }
  if (refused === 'signed-out') return { kind: 'signed-out' }
  return { kind: 'unknown' }
}

/*
  Games by id, asked once each per games source: what a call found and what
  it did not are both kept, a call in flight is joined, and games a search
  or a scan already brought are known without a call.
*/
interface Memory {
  games: Map<string, KnownGame | null>
  asking: Map<string, Promise<void>>
}
let memories = new WeakMap<GameSource, Memory>()

function memoryOf(source: GameSource): Memory {
  let m = memories.get(source)
  if (!m) {
    m = { games: new Map(), asking: new Map() }
    memories.set(source, m)
  }
  return m
}

/** Forgets every game asked for, as a fresh page load would. */
export function forgetGames(): void {
  memories = new WeakMap()
}

function remember(source: GameSource, rows: LibraryGame[]): KnownGame[] {
  const m = memoryOf(source)
  return rows.map((row) => {
    const game = fromRow(row)
    m.games.set(row.id, game)
    return game
  })
}

/** What is already known of some ids, and whether every one of them has an answer. */
function recalled(source: GameSource, ids: string[]): { games: Map<string, KnownGame>; complete: boolean } {
  const m = memoryOf(source)
  const games = new Map<string, KnownGame>()
  let complete = true
  for (const id of ids) {
    const game = m.games.get(id)
    if (game) games.set(id, game)
    else if (game === undefined) complete = false
  }
  return { games, complete }
}

/** The games among some ids the database knows; a failed call names none of its ids, and they are asked again next time. */
export async function gamesByIds(source: GameSource, ids: string[]): Promise<Map<string, KnownGame>> {
  const m = memoryOf(source)
  const wanted = [...new Set(ids)]
  const ask = wanted.filter((id) => !m.games.has(id) && !m.asking.has(id))
  for (let start = 0; start < ask.length; start += IDS_PER_CALL) {
    const chunk = ask.slice(start, start + IDS_PER_CALL)
    const asked = source
      .byIds(chunk)
      .then(
        (rows) => {
          remember(source, rows)
          for (const id of chunk) if (!m.games.has(id)) m.games.set(id, null)
        },
        () => {},
      )
      .finally(() => chunk.forEach((id) => m.asking.delete(id)))
    for (const id of chunk) m.asking.set(id, asked)
  }
  await Promise.all(wanted.map((id) => m.asking.get(id)))
  return recalled(source, wanted).games
}

/**
 * The game a hit names: the catalog's entry; else what the database said
 * about the box; else, for a pairing made by hand, which carries only the
 * id, the game by id. Null when nothing names it.
 */
export async function nameHit(hit: BarcodeHit, byId: Map<string, CatalogGame>, source: GameSource): Promise<KnownGame | null> {
  const listed = byId.get(hit.id)
  if (listed) return listed
  if (hit.box) {
    const { title, platform, gameRegion } = hit.box
    // The platform may be one this build does not list yet; the labels cope.
    return { id: hit.id, title, platform: platform as Platform, region: gameRegion ?? '', variant: 'none', library: true }
  }
  return (await gamesByIds(source, [hit.id])).get(hit.id) ?? null
}

/** The region a game itself is, to tell a box of another release by; null for a game released in none of the three. */
export function ownRegion(game: KnownGame): string | null {
  return game.region || null
}

/**
 * The region and serial a copy scanned from a box records. The region is
 * the one printed on the box (or, with nothing to say so, the one a Japanese
 * barcode settles), kept only when it is not the game's own; when the game's
 * own is unknown it is kept as it is, which says the same thing in more
 * words. The serial is the box's, in the form the shelf stores.
 */
export function copyFacts(
  code: string | null,
  box: Pick<BoxFacts, 'region' | 'serial'> | undefined,
  own: string | null,
): { region: Region | null; serial: string | null } {
  const printed = (box && isRegion(box.region) ? box.region : null) ?? (box?.region ? null : regionFromBarcode(code))
  const game = own === null ? null : isRegion(own) ? own : DEFAULT_REGION
  return {
    region: printed && printed !== game ? printed : null,
    serial: box?.serial ? normalizeSerial(box.serial) : null,
  }
}

const catalogIndex = new WeakMap<CatalogFile, Map<string, KnownGame>>()

function byIdOf(catalog: CatalogFile | null): Map<string, KnownGame> {
  if (!catalog) return new Map()
  let m = catalogIndex.get(catalog)
  if (!m) {
    m = new Map((catalog.games ?? []).map((g) => [g.id, g]))
    catalogIndex.set(catalog, m)
  }
  return m
}

/**
 * The games a shelf names, by id: the catalog's, and for ids it does not
 * list, the database's, asked for in one call once the catalog says which
 * they are, so a shelf of catalog games asks for nothing. A call that fails
 * leaves those games unnamed rather than failing the shelf.
 */
export function useKnownGames(ids: string[], catalog: Loadable<CatalogFile>): { byId: Map<string, KnownGame>; loading: boolean } {
  const source = useGameSource()
  const listed = byIdOf(catalog.status === 'ready' ? catalog.data : null)
  const missing = catalog.status === 'ready' ? [...new Set(ids.filter((id) => !listed.has(id)))].sort() : []
  const key = missing.join('\n')
  const [answered, setAnswered] = useState<string | null>(null)
  // Read again when the key changes or an answer arrives; a game a scan
  // brought meanwhile is then known without a call.
  const known = useMemo(() => recalled(source, key ? key.split('\n') : []), [source, key, answered])
  useEffect(() => {
    if (!key || known.complete) return
    let live = true
    void gamesByIds(source, key.split('\n')).then(() => {
      if (live) setAnswered(key)
    })
    return () => {
      live = false
    }
  }, [source, key, known.complete])
  const byId = useMemo(() => (known.games.size ? new Map([...known.games, ...listed]) : listed), [known, listed])
  return { byId, loading: catalog.status === 'loading' || (key !== '' && !known.complete && answered !== key) }
}

/** The same outside a component, for an export: the catalog's games and the database's for the ids it does not list. */
export async function loadKnownGames(ids: string[], catalog: CatalogFile, source: GameSource): Promise<Map<string, KnownGame>> {
  const listed = byIdOf(catalog)
  const games = await gamesByIds(
    source,
    ids.filter((id) => !listed.has(id)),
  )
  return new Map([...games, ...listed])
}

const NO_CATALOG: Loadable<CatalogFile> = { status: 'ready', data: { as_of: '', games: [] } }

/** One game by id, for a page that could not find it in the catalog; nothing is asked while id is null. */
export function useLibraryGame(id: string | null): { game: KnownGame | null; loading: boolean } {
  const ids = useMemo(() => (id ? [id] : []), [id])
  const { byId, loading } = useKnownGames(ids, NO_CATALOG)
  return { game: (id && byId.get(id)) || null, loading }
}

/**
 * What a typed query asks the database: its words as typed (the database
 * folds case, accents and punctuation itself) and a platform word, such as
 * "ps2" or "gamecube", as the platform instead of a word of the title.
 */
export function searchTerms(query: string): { text: string; platform: string | null } {
  const tokens = query.trim().split(/\s+/).filter(Boolean)
  const at = tokens.findIndex((t) => {
    const p = parse(t)
    return p.platform !== null && p.words.length === 0
  })
  if (at < 0) return { text: tokens.join(' '), platform: null }
  return { text: tokens.filter((_, i) => i !== at).join(' '), platform: parse(tokens[at]).platform }
}

/**
 * Every released game whose title has what was typed, for picking a game by
 * hand: asked once the typing pauses, from two letters on, and only the
 * answer to what is typed now is kept. A failed search finds nothing.
 */
export function useGameSearch(query: string, platform: string | null = null): { games: KnownGame[]; searching: boolean } {
  const source = useGameSource()
  const q = query.trim()
  const asked = q.length >= MIN_QUERY ? `${platform ?? ''}\n${q}` : ''
  const [answer, setAnswer] = useState<{ asked: string; games: KnownGame[] }>({ asked: '', games: [] })
  useEffect(() => {
    if (!asked) return
    let live = true
    const [p, text] = asked.split('\n')
    const timer = setTimeout(() => {
      source.search(text, p || null).then(
        (rows) => {
          const games = remember(source, rows)
          if (live) setAnswer({ asked, games })
        },
        () => {
          if (live) setAnswer({ asked, games: [] })
        },
      )
    }, SEARCH_DEBOUNCE_MS)
    return () => {
      live = false
      clearTimeout(timer)
    }
  }, [asked, source])
  return { games: answer.asked === asked && asked ? answer.games : [], searching: asked !== '' && answer.asked !== asked }
}

/**
 * The games matching what was typed, for picking one by hand: the catalog's
 * at once, ranked as the search palette ranks them, then the released games
 * the catalog does not price, as the database finds them. A game is listed
 * once, as the catalog's when this build's catalog has it.
 */
export function useGamesMatching(query: string, catalog: CatalogGame[], max = 6): { hits: KnownGame[]; searching: boolean } {
  const { text, platform } = searchTerms(query)
  const found = useGameSearch(text, platform)
  const hits = useMemo(() => {
    if (!query.trim()) return []
    const listed = rank(query, catalog, max).map((h) => h.item as KnownGame)
    const inCatalog = new Set(catalog.map((g) => g.id))
    const library = found.games.filter((g) => !inCatalog.has(g.id)).slice(0, max)
    return [...listed, ...library]
  }, [query, catalog, max, found.games])
  return { hits, searching: found.searching }
}
