import { describe, expect, it } from 'vitest'
import { matchBox, shelfSummary } from './shelfmatch'
import type { CollectionItem } from './shelf'

const copy = (id: string, game_id: string, extra: Partial<CollectionItem> = {}): CollectionItem => ({
  id,
  game_id,
  condition: 'cib',
  added_at: `2026-12-0${id.length}T00:00:00Z`,
  barcode: null,
  region: null,
  ...extra,
})

const BOX = '0000001000016'

describe('matchBox', () => {
  it('knows a box already on the shelf by its code, whatever game the copy is under', () => {
    const shelf = [copy('a', 'quest'), copy('b', 'other', { barcode: BOX })]
    expect(matchBox(BOX, 'quest', null, shelf)).toEqual({ kind: 'has-box', copyId: 'b' })
  })

  it('gives the box to the one copy of the game that has no code yet', () => {
    const shelf = [copy('a', 'quest', { barcode: '0000002000015' }), copy('b', 'quest'), copy('c', 'other')]
    expect(matchBox(BOX, 'quest', null, shelf)).toEqual({ kind: 'attach', copyId: 'b' })
  })

  it('adds a copy when the game is not on the shelf, or every copy of it is another box', () => {
    expect(matchBox(BOX, 'quest', null, [copy('c', 'other')])).toEqual({ kind: 'add' })
    expect(matchBox(BOX, 'quest', null, [copy('a', 'quest', { barcode: '0000002000015' })])).toEqual({ kind: 'add' })
  })

  it('leaves the choice to the person when two copies could be this box', () => {
    const shelf = [copy('a', 'quest'), copy('bb', 'quest')]
    expect(matchBox(BOX, 'quest', null, shelf)).toEqual({ kind: 'check', reason: 'several' })
  })

  it('matches a box of another region only to a copy recorded in that region', () => {
    const shelf = [copy('a', 'quest'), copy('bb', 'quest', { region: 'PAL' })]
    expect(matchBox(BOX, 'quest', 'PAL', shelf)).toEqual({ kind: 'attach', copyId: 'bb' })
    expect(matchBox(BOX, 'quest', null, shelf)).toEqual({ kind: 'attach', copyId: 'a' })
  })

  it('asks rather than guesses when the only copies without a code are of another region', () => {
    expect(matchBox(BOX, 'quest', 'PAL', [copy('a', 'quest')])).toEqual({ kind: 'check', reason: 'region' })
  })

  it('ignores copies that have been sold, and copies with no id to write to', () => {
    const shelf = [copy('a', 'quest', { sold_on: '2026-11-01' }), { ...copy('b', 'quest'), id: undefined }]
    expect(matchBox(BOX, 'quest', null, shelf)).toEqual({ kind: 'add' })
  })
})

describe('shelfSummary', () => {
  it('counts the copies by condition, in the order they came', () => {
    expect(shelfSummary([copy('a', 'q'), copy('b', 'q', { condition: 'loose' }), copy('c', 'q')])).toBe('Complete ×2, Loose ×1')
    expect(shelfSummary([])).toBe('')
  })
})
