import fs from 'node:fs'
import path from 'node:path'
import type { CatalogFile } from '../lib/types'

/** The repo's data/, as the collector writes it and the site serves it. */
export const dataDir = path.resolve(__dirname, '../../../data')

/**
 * The games the tests use as library games: released, named by the
 * database's library, and not priced by the catalog.
 */
export const LIBRARY_GAMES: readonly string[] = ['gregory-horror-show-ps2', 'doshin-the-giant-gamecube']

const isLibraryGameFile = (rel: string) => LIBRARY_GAMES.some((id) => rel === `games/${id}.json` || rel === `history/${id}.json`)

const missing = () => new Response('{}', { status: 404 })

/**
 * A file of the repo's data as the tests serve it, a 404 when it is not
 * there. The library games above are held back, out of catalog.json and
 * with their game and history files, so they stay games the catalog does
 * not price even once it comes to price one of them.
 */
export function repoData(rel: string): Response {
  if (isLibraryGameFile(rel)) return missing()
  const file = path.join(dataDir, rel)
  if (!fs.existsSync(file)) return missing()
  const body = fs.readFileSync(file, 'utf8')
  if (rel !== 'catalog.json') return new Response(body, { status: 200 })
  const catalog = JSON.parse(body) as CatalogFile
  const games = catalog.games.filter((g) => !LIBRARY_GAMES.includes(g.id))
  return new Response(JSON.stringify({ ...catalog, games }), { status: 200 })
}
