import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, renderHook, waitFor } from '@testing-library/react'
import { createElement, type ReactNode } from 'react'
import type { BarcodeIndexFile } from './barcode'
import type { Loadable } from './data'
import {
  GameSourceContext,
  IDS_PER_CALL,
  SEARCH_DEBOUNCE_MS,
  copyFacts,
  findBarcode,
  gamesByIds,
  loadKnownGames,
  nameHit,
  ownRegion,
  restGames,
  searchTerms,
  useGameSearch,
  useGamesMatching,
  useKnownGames,
  useLibraryGame,
  type CodeLookup,
  type GameSource,
  type KnownGame,
} from './library'
import { LookupRefused } from './shelf'
import { platformShort, type CatalogFile, type CatalogGame } from './types'
import { codeRow, fakeCode, fakeGames, libraryGame } from '../test/fake-library'

// Made-up games and codes: nothing here is a real box.
const quest = libraryGame('made-up-quest-ps2', 'Made-Up Quest', 'ps2', 'NTSC-U', 2004)
const robo = libraryGame('pretend-robo-gamecube', 'Pretend Robo', 'gamecube', 'NTSC-J', 2005)
const nowhere = libraryGame('nowhere-racer-ps2', 'Nowhere Racer', 'ps2', null)
const priced: CatalogGame = { id: 'priced-saga-ps2', title: 'Priced Saga', platform: 'ps2', region: 'NTSC-U', variant: 'none' }
const catalog: CatalogFile = { as_of: '2026-12-03', games: [priced] }
const ready: Loadable<CatalogFile> = { status: 'ready', data: catalog }

const QUEST_PAL = fakeCode('200000000001')
const PRICED = fakeCode('200000000002')
const PRICED_REPRINT = fakeCode('200000000003')
const NOBODY = fakeCode('200000000004')
const JAPANESE = fakeCode('490000000001')

const index: BarcodeIndexFile = { as_of: '2026-12-03', codes: { [PRICED]: { id: priced.id } } }
const rows = [
  codeRow(QUEST_PAL, quest, { region: 'PAL', serial: 'SLES-00001' }),
  codeRow(PRICED_REPRINT, libraryGame(priced.id, priced.title, 'ps2', 'NTSC-U', null, true), { variant: 'greatest-hits' }),
]

/** The database's lookup, answering from rows, or failing the way it was told to; counts what it was asked. */
function database(answer: 'rows' | 'limit' | 'absent' | 'signed-out' | 'fail' = 'rows') {
  const asked: string[] = []
  const lookup: CodeLookup = async (code) => {
    asked.push(code)
    if (answer === 'fail') throw new TypeError('Failed to fetch')
    if (answer !== 'rows') throw new LookupRefused(answer)
    return rows.find((r) => r.code === code) ?? null
  }
  return { lookup, asked }
}
const siteIndex = (idx: BarcodeIndexFile | null | 'fail' = index) => async () => {
  if (idx === 'fail') throw new TypeError('Failed to fetch')
  return idx
}

describe('finding the game a barcode belongs to', () => {
  it("answers from the reader's own pairing first, asking nobody", async () => {
    const db = database()
    const found = await findBarcode(NOBODY, new Map([[NOBODY, quest.id]]), db.lookup, siteIndex('fail'))
    expect(found).toEqual({ kind: 'hit', hit: { id: quest.id, variant: null } })
    expect(db.asked).toEqual([])
  })

  it("names a game the catalog does not price from the database's row: the game, its own region, and the box's", async () => {
    const found = await findBarcode(QUEST_PAL, new Map(), database().lookup, siteIndex())
    expect(found).toEqual({
      kind: 'hit',
      hit: { id: quest.id, variant: null, box: { title: 'Made-Up Quest', platform: 'ps2', region: 'PAL', serial: 'SLES-00001', gameRegion: 'NTSC-U' } },
    })
  })

  it('keeps the printing of a catalog reprint code', async () => {
    const found = await findBarcode(PRICED_REPRINT, new Map(), database().lookup, siteIndex())
    expect(found.kind === 'hit' && found.hit.variant).toBe('greatest-hits')
  })

  it('takes the catalog barcodes when the database does not know a code, and calls it unknown when neither does', async () => {
    expect(await findBarcode(PRICED, new Map(), database().lookup, siteIndex())).toEqual({ kind: 'hit', hit: { id: priced.id, variant: null } })
    expect(await findBarcode(NOBODY, new Map(), database().lookup, siteIndex())).toEqual({ kind: 'unknown' })
    // The database's answer stands even when the catalog list would not load.
    expect(await findBarcode(NOBODY, new Map(), database().lookup, siteIndex('fail'))).toEqual({ kind: 'unknown' })
  })

  it('signed out, finds what the catalog barcodes have and asks for a sign-in for the rest', async () => {
    expect(await findBarcode(PRICED, new Map(), null, siteIndex())).toEqual({ kind: 'hit', hit: { id: priced.id, variant: null } })
    expect(await findBarcode(QUEST_PAL, new Map(), null, siteIndex())).toEqual({ kind: 'signed-out' })
    expect(await findBarcode(QUEST_PAL, new Map(), database('signed-out').lookup, siteIndex())).toEqual({ kind: 'signed-out' })
  })

  it("says the day's lookups are used up, once the catalog barcodes do not have the code either", async () => {
    expect(await findBarcode(PRICED, new Map(), database('limit').lookup, siteIndex())).toEqual({ kind: 'hit', hit: { id: priced.id, variant: null } })
    expect(await findBarcode(QUEST_PAL, new Map(), database('limit').lookup, siteIndex())).toEqual({ kind: 'limit' })
  })

  it('treats a store without the lookup like one that does not know the code, so pairing by hand still works', async () => {
    expect(await findBarcode(QUEST_PAL, new Map(), database('absent').lookup, siteIndex())).toEqual({ kind: 'unknown' })
  })

  it('fails, rather than call a box unknown, when neither the database nor the catalog list could be asked', async () => {
    expect(await findBarcode(QUEST_PAL, new Map(), database('fail').lookup, siteIndex())).toEqual({ kind: 'failed' })
    expect(await findBarcode(PRICED, new Map(), database('fail').lookup, siteIndex())).toEqual({ kind: 'hit', hit: { id: priced.id, variant: null } })
    expect(await findBarcode(QUEST_PAL, new Map(), null, siteIndex('fail'))).toEqual({ kind: 'failed' })
    expect(await findBarcode(QUEST_PAL, new Map(), database('absent').lookup, siteIndex('fail'))).toEqual({ kind: 'failed' })
  })

  it('reads data/barcodes.json by default, and takes a site without one as having no codes', async () => {
    vi.stubGlobal('fetch', async () => new Response('{}', { status: 404 }))
    try {
      const { resetCache } = await import('./data')
      resetCache()
      expect(await findBarcode(NOBODY, new Map(), null)).toEqual({ kind: 'signed-out' })
    } finally {
      vi.unstubAllGlobals()
    }
  })
})

describe('naming the game a code found', () => {
  const byId = new Map([[priced.id, priced]])

  it('uses the catalog entry when the catalog lists the game', async () => {
    const { source, calls } = fakeGames([])
    expect(await nameHit({ id: priced.id, variant: null }, byId, source)).toBe(priced)
    expect(calls.byIds).toEqual([])
  })

  it("uses the database's row for a game the catalog does not price, marked as one, asking nothing more", async () => {
    const { source, calls } = fakeGames([])
    const found = await findBarcode(QUEST_PAL, new Map(), database().lookup, siteIndex())
    const game = found.kind === 'hit' ? await nameHit(found.hit, byId, source) : null
    expect(game).toEqual({ id: quest.id, title: 'Made-Up Quest', platform: 'ps2', region: 'NTSC-U', variant: 'none', library: true })
    expect(calls.byIds).toEqual([])
  })

  it('asks for the game by id when only a pairing names it, and names nothing it does not have', async () => {
    const { source } = fakeGames([quest])
    expect(await nameHit({ id: quest.id, variant: null }, byId, source)).toMatchObject({ title: 'Made-Up Quest', library: true, info: { year: 2004 } })
    expect(await nameHit({ id: 'gone-ps2', variant: null }, byId, source)).toBeNull()
  })

  it("knows a game's own region from its catalog entry or its row, and none for a game released elsewhere", () => {
    expect(ownRegion(priced)).toBe('NTSC-U')
    expect(ownRegion({ ...quest, region: 'NTSC-J', variant: 'none', library: true } as KnownGame)).toBe('NTSC-J')
    expect(ownRegion({ id: nowhere.id, title: nowhere.title, platform: 'ps2', region: '', variant: 'none', library: true })).toBeNull()
  })
})

describe('what a scanned copy records about its box', () => {
  it('records the region printed on the box only when it is not the game’s own', () => {
    expect(copyFacts(QUEST_PAL, { region: 'PAL' }, 'NTSC-U').region).toBe('PAL')
    expect(copyFacts(QUEST_PAL, { region: 'NTSC-U' }, 'NTSC-U').region).toBeNull()
  })

  it("keeps the box's region when the game's own is not known, which says the same in more words", () => {
    expect(copyFacts(QUEST_PAL, { region: 'NTSC-U' }, null).region).toBe('NTSC-U')
  })

  it('falls back on what a Japanese barcode settles by itself', () => {
    expect(copyFacts(JAPANESE, undefined, 'NTSC-U').region).toBe('NTSC-J')
    expect(copyFacts(JAPANESE, { region: '' }, 'NTSC-J').region).toBeNull()
    expect(copyFacts(PRICED, undefined, 'NTSC-U').region).toBeNull()
    expect(copyFacts(null, undefined, 'NTSC-U')).toEqual({ region: null, serial: null })
  })

  it('records the serial printed on the box in the form the shelf stores, and none it cannot read', () => {
    expect(copyFacts(QUEST_PAL, { region: 'NTSC-U', serial: 'slus 00001' }, 'NTSC-U').serial).toBe('SLUS-00001')
    expect(copyFacts(QUEST_PAL, { region: 'NTSC-U', serial: '??' }, 'NTSC-U').serial).toBeNull()
  })
})

describe('games by id', () => {
  it('asks once per id, joining a call in flight, and remembers both what it found and what it did not', async () => {
    const { source, calls } = fakeGames([quest, robo])
    const [a, b] = await Promise.all([gamesByIds(source, [quest.id, 'gone-ps2']), gamesByIds(source, [quest.id, robo.id])])
    expect(a.get(quest.id)).toMatchObject({ title: 'Made-Up Quest', library: true })
    expect(b.get(robo.id)).toMatchObject({ platform: 'gamecube', region: 'NTSC-J' })
    await gamesByIds(source, [quest.id, robo.id, 'gone-ps2'])
    expect(calls.byIds).toEqual([[quest.id, 'gone-ps2'], [robo.id]])
  })

  it(`asks for at most ${IDS_PER_CALL} ids a call`, async () => {
    const { source, calls } = fakeGames([])
    await gamesByIds(source, Array.from({ length: IDS_PER_CALL + 1 }, (_, i) => `game-${i}-ps2`))
    expect(calls.byIds.map((c) => c.length)).toEqual([IDS_PER_CALL, 1])
  })

  it('names nothing when the call fails, and asks again next time', async () => {
    const failing = fakeGames([quest], { fail: true })
    expect((await gamesByIds(failing.source, [quest.id])).size).toBe(0)
    await gamesByIds(failing.source, [quest.id])
    expect(failing.calls.byIds).toHaveLength(2)
  })

  it('knows a game a search already brought, without asking for it', async () => {
    const { source, calls } = fakeGames([quest])
    await source.search('made-up')
    const { result } = renderHook(() => useGameSearch('made-up'), { wrapper: withSource(source) })
    await waitFor(() => expect(result.current.games).toHaveLength(1))
    expect((await gamesByIds(source, [quest.id])).get(quest.id)?.title).toBe('Made-Up Quest')
    expect(calls.byIds).toEqual([])
  })
})

function withSource(source: GameSource) {
  return ({ children }: { children: ReactNode }) => createElement(GameSourceContext.Provider, { value: source }, children)
}

describe('the games a shelf names', () => {
  it('asks for nothing when the catalog covers the shelf', async () => {
    const { source, calls } = fakeGames([quest])
    const { result } = renderHook(() => useKnownGames([priced.id], ready), { wrapper: withSource(source) })
    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.byId.get(priced.id)).toBe(priced)
    expect(calls.byIds).toEqual([])
  })

  it('waits for the catalog, then asks once for the ids it does not list', async () => {
    const { source, calls } = fakeGames([quest, robo])
    let state: Loadable<CatalogFile> = { status: 'loading' }
    const ids = [priced.id, quest.id, robo.id, quest.id]
    const { result, rerender } = renderHook(() => useKnownGames(ids, state), { wrapper: withSource(source) })
    expect(result.current.loading).toBe(true)
    expect(calls.byIds).toEqual([])
    state = ready
    rerender()
    expect(result.current.loading).toBe(true)
    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.byId.get(quest.id)).toMatchObject({ title: 'Made-Up Quest', library: true })
    expect(result.current.byId.get(priced.id)).toBe(priced)
    rerender()
    expect(calls.byIds).toEqual([[quest.id, robo.id]])
  })

  it('shows the shelf without those names rather than an error when the call fails', async () => {
    const { source } = fakeGames([quest], { fail: true })
    const { result } = renderHook(() => useKnownGames([quest.id], ready), { wrapper: withSource(source) })
    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.byId.has(quest.id)).toBe(false)
  })

  it('names the same games outside a component, for an export', async () => {
    const { source } = fakeGames([quest])
    const byId = await loadKnownGames([priced.id, quest.id, 'gone-ps2'], catalog, source)
    expect(byId.get(priced.id)).toBe(priced)
    expect(byId.get(quest.id)?.title).toBe('Made-Up Quest')
    expect(byId.has('gone-ps2')).toBe(false)
  })
})

describe('one game the catalog does not price, for its page', () => {
  it('asks nothing until there is an id, then names the game', async () => {
    const { source, calls } = fakeGames([quest])
    let id: string | null = null
    const { result, rerender } = renderHook(() => useLibraryGame(id), { wrapper: withSource(source) })
    expect(result.current).toEqual({ game: null, loading: false })
    id = quest.id
    rerender()
    expect(result.current.loading).toBe(true)
    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.game).toMatchObject({ title: 'Made-Up Quest', region: 'NTSC-U', library: true })
    expect(calls.byIds).toEqual([[quest.id]])
  })

  it('names nothing for an id nobody has', async () => {
    const { source } = fakeGames([quest])
    const { result } = renderHook(() => useLibraryGame('gone-ps2'), { wrapper: withSource(source) })
    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.game).toBeNull()
  })
})

describe('searching every released game by title', () => {
  beforeEach(() => vi.useFakeTimers({ shouldAdvanceTime: true }))
  afterEach(() => vi.useRealTimers())

  it('asks once the typing stops, from two letters on, and only about the last thing typed', async () => {
    const { source, calls } = fakeGames([quest, robo, nowhere])
    let query = 'm'
    const { result, rerender } = renderHook(() => useGameSearch(query), { wrapper: withSource(source) })
    await act(() => vi.advanceTimersByTimeAsync(SEARCH_DEBOUNCE_MS * 2))
    expect(calls.search).toEqual([])
    expect(result.current).toEqual({ games: [], searching: false })
    for (const typed of ['ma', 'mad', 'made']) {
      query = typed
      rerender()
      await act(() => vi.advanceTimersByTimeAsync(SEARCH_DEBOUNCE_MS / 2))
    }
    expect(result.current.searching).toBe(true)
    await act(() => vi.advanceTimersByTimeAsync(SEARCH_DEBOUNCE_MS))
    await waitFor(() => expect(result.current.searching).toBe(false))
    expect(calls.search).toEqual(['made'])
    expect(result.current.games).toEqual([{ id: quest.id, title: 'Made-Up Quest', platform: 'ps2', region: 'NTSC-U', variant: 'none', library: true, info: { year: 2004 } }])
  })

  it('drops an answer to something no longer typed', async () => {
    let release = () => {}
    const slow = fakeGames([quest, robo], { hold: new Promise<void>((r) => (release = r)) })
    let query = 'made'
    const { result, rerender } = renderHook(() => useGameSearch(query), { wrapper: withSource(slow.source) })
    await act(() => vi.advanceTimersByTimeAsync(SEARCH_DEBOUNCE_MS))
    query = 'robo'
    rerender()
    await act(async () => release())
    expect(result.current.games).toEqual([])
    await act(() => vi.advanceTimersByTimeAsync(SEARCH_DEBOUNCE_MS))
    await waitFor(() => expect(result.current.games.map((g) => g.id)).toEqual([robo.id]))
  })

  it('finds nothing, quietly, when the search fails', async () => {
    const { source } = fakeGames([quest], { fail: true })
    const { result } = renderHook(() => useGameSearch('made'), { wrapper: withSource(source) })
    await act(() => vi.advanceTimersByTimeAsync(SEARCH_DEBOUNCE_MS))
    await waitFor(() => expect(result.current.searching).toBe(false))
    expect(result.current.games).toEqual([])
  })
})

describe('what a search sends', () => {
  it('sends the words as typed, and a platform word as the platform', () => {
    expect(searchTerms('made-up quest')).toEqual({ text: 'made-up quest', platform: null })
    expect(searchTerms('  ratchet & clank  ps2 ')).toEqual({ text: 'ratchet & clank', platform: 'ps2' })
    expect(searchTerms('GameCube robo')).toEqual({ text: 'robo', platform: 'gamecube' })
  })
})

describe('games matching what was typed, for picking one by hand', () => {
  const both = libraryGame(priced.id, priced.title, 'ps2', 'NTSC-U', null, true)
  const stale = libraryGame('dropped-saga-ps2', 'Dropped Saga', 'ps2', 'PAL', null, true)

  it("lists the catalog's at once, then the games it does not price as the search brings them, once each", async () => {
    const { source, calls } = fakeGames([both, quest, stale, robo])
    let query = 'saga'
    const { result, rerender } = renderHook(() => useGamesMatching(query, catalog.games), { wrapper: withSource(source) })
    expect(result.current.hits.map((g) => g.id)).toEqual([priced.id])
    expect(result.current.searching).toBe(true)
    await waitFor(() => expect(result.current.searching).toBe(false))
    // The database's copy of a catalog game is not listed twice; one the catalog dropped is a library game here.
    expect(result.current.hits).toEqual([priced, expect.objectContaining({ id: 'dropped-saga-ps2', library: true })])
    query = 'robo gamecube'
    rerender()
    await waitFor(() => expect(result.current.hits.map((g) => g.id)).toEqual([robo.id]))
    expect(calls.search).toEqual(['saga', 'robo'])
  })

  it('asks nothing for an empty query', () => {
    const { source, calls } = fakeGames([quest])
    const { result } = renderHook(() => useGamesMatching('  ', catalog.games), { wrapper: withSource(source) })
    expect(result.current).toEqual({ hits: [], searching: false })
    expect(calls.search).toEqual([])
  })
})

describe("the site's games source", () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.unstubAllEnvs()
  })

  it('asks nobody when the site has no database', async () => {
    const fetch = vi.fn()
    vi.stubGlobal('fetch', fetch)
    vi.stubEnv('VITE_SUPABASE_URL', '')
    expect(await restGames.search('made')).toEqual([])
    expect(await restGames.byIds([quest.id])).toEqual([])
    expect(fetch).not.toHaveBeenCalled()
  })

  it('calls search_games and games_by_ids with the anonymous key and the arguments the functions name', async () => {
    vi.stubEnv('VITE_SUPABASE_URL', 'https://example.supabase.co')
    vi.stubEnv('VITE_SUPABASE_ANON_KEY', 'anon-key')
    const seen: { url: string; init: RequestInit }[] = []
    vi.stubGlobal('fetch', async (url: string, init: RequestInit) => {
      seen.push({ url, init })
      return new Response(JSON.stringify([quest]), { status: 200 })
    })
    expect(await restGames.search('made up', 'ps2')).toEqual([quest])
    expect(await restGames.byIds([quest.id])).toEqual([quest])
    expect(await restGames.byIds([])).toEqual([])
    expect(seen.map((s) => s.url)).toEqual(['https://example.supabase.co/rest/v1/rpc/search_games', 'https://example.supabase.co/rest/v1/rpc/games_by_ids'])
    expect(seen.map((s) => JSON.parse(String(s.init.body)))).toEqual([{ p_query: 'made up', p_platform: 'ps2', p_limit: 20 }, { p_ids: [quest.id] }])
    expect(seen[0].init).toMatchObject({ method: 'POST', headers: { apikey: 'anon-key', Authorization: 'Bearer anon-key', 'Content-Type': 'application/json' } })
  })

  it('fails loudly on a refused call, for the hooks to keep quiet about', async () => {
    vi.stubEnv('VITE_SUPABASE_URL', 'https://example.supabase.co')
    vi.stubEnv('VITE_SUPABASE_ANON_KEY', 'anon-key')
    vi.stubGlobal('fetch', async () => new Response('{"code":"PGRST202"}', { status: 404 }))
    await expect(restGames.search('made')).rejects.toThrow(/search_games.*404/)
  })
})

describe('a platform label', () => {
  it('is the short label of a listed platform, and the id in capitals for one this build does not list yet', () => {
    expect(platformShort('gamecube')).toBe('GCN')
    expect(platformShort('snes')).toBe('SNES')
  })
})
