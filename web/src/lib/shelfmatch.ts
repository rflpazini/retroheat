import { onShelf, type CollectionItem } from '@/lib/shelf'
import { CONDITION_LABELS, type Condition } from '@/lib/types'

/*
  Shelf mode on the counter: a scanned box goes onto the shelf by itself, and
  most of a shelf was entered by name, without barcodes. So a box first looks
  for the copy it already is. Only a sure match is written; anything a person
  would have to think about is left to the person.
*/

export type ShelfMatch =
  /** The code is on a copy already: nothing to write. */
  | { kind: 'has-box'; copyId: string }
  /** One copy of the game has no code yet, of the box's region: the box is that copy. */
  | { kind: 'attach'; copyId: string }
  /** No copy of the game is waiting for a code: the box is a new copy. */
  | { kind: 'add' }
  /** Several copies could be this box, or the only candidates are of another region. */
  | { kind: 'check'; reason: 'several' | 'region' }

/**
 * Which copy a scanned box is. `region` is the box's region when it is not
 * the game's own (null otherwise), the way a copy records it. Sold copies,
 * and copies a store from before migration 0004 left without an id, are not
 * candidates.
 */
export function matchBox(code: string, gameId: string, region: string | null, shelf: CollectionItem[]): ShelfMatch {
  const live = shelf.filter((c) => onShelf(c) && c.id)
  const had = live.find((c) => c.barcode === code)
  if (had) return { kind: 'has-box', copyId: had.id! }
  const waiting = live.filter((c) => c.game_id === gameId && !c.barcode)
  if (waiting.length === 0) return { kind: 'add' }
  const same = waiting.filter((c) => (c.region ?? null) === region)
  if (same.length === 1) return { kind: 'attach', copyId: same[0].id! }
  return { kind: 'check', reason: same.length > 1 ? 'several' : 'region' }
}

/** The copies of a game on the shelf, by condition in the order they came: "Complete ×1, Loose ×1". */
export function shelfSummary(copies: CollectionItem[]): string {
  const counts = new Map<Condition, number>()
  for (const c of copies) counts.set(c.condition, (counts.get(c.condition) ?? 0) + 1)
  return [...counts].map(([c, n]) => `${CONDITION_LABELS[c]} ×${n}`).join(', ')
}
