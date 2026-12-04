import type { GameSource, LibraryGame } from '../lib/library'
import type { CodeRow } from '../lib/shelf'

/*
  The game library as tests see it: made-up games, and made-up barcodes
  that pass the check digit and belong to no real box. The repository holds
  no real code; the database is the only place those live.
*/

/** A made-up 13-digit code: the given 12 digits and the check digit that makes them valid. */
export function fakeCode(twelve: string): string {
  if (!/^[0-9]{12}$/.test(twelve)) throw new Error(`fakeCode wants 12 digits, got ${twelve}`)
  const sum = [...twelve].reduce((s, d, i) => s + Number(d) * (i % 2 ? 3 : 1), 0)
  return twelve + ((10 - (sum % 10)) % 10)
}

export function libraryGame(id: string, title: string, platform: string, region: string | null = 'NTSC-U', year: number | null = null, in_catalog = false): LibraryGame {
  return { id, title, platform, region, year, in_catalog }
}

/** What lookup_barcode answers for a code: the game, and what is printed on that box. */
export function codeRow(code: string, game: LibraryGame, box: { region?: string | null; serial?: string | null; variant?: string | null } = {}): CodeRow {
  return {
    code,
    game_id: game.id,
    title: game.title,
    platform: game.platform,
    game_region: game.region,
    region: box.region === undefined ? game.region : box.region,
    serial: box.serial ?? null,
    variant: box.variant ?? null,
  }
}

/**
 * A games source answering from a list the way search_games and
 * games_by_ids do (every word in the title, catalog games first), and
 * counting what it was asked. It can fail, or hold its answers back.
 */
export function fakeGames(games: LibraryGame[], opts: { fail?: boolean; hold?: Promise<void> } = {}) {
  const calls = { search: [] as string[], byIds: [] as string[][] }
  const source: GameSource = {
    async search(query, platform = null) {
      calls.search.push(query)
      if (opts.hold) await opts.hold
      if (opts.fail) throw new TypeError('Failed to fetch')
      const words = query.toLowerCase().split(/\s+/).filter(Boolean)
      return games
        .filter((g) => words.every((w) => g.title.toLowerCase().includes(w)) && (!platform || g.platform === platform))
        .sort((a, b) => Number(b.in_catalog) - Number(a.in_catalog))
    },
    async byIds(ids) {
      calls.byIds.push([...ids])
      if (opts.hold) await opts.hold
      if (opts.fail) throw new TypeError('Failed to fetch')
      return games.filter((g) => ids.includes(g.id))
    },
  }
  return { source, calls }
}
