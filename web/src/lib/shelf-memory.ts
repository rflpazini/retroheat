import type { AuthEvent, AuthUser, BarcodePair, CodeRow, CollectionItem, CopyPatch, LookupRefusal, NewCopy, Profile, SavedGame, ShelfBackend } from '@/lib/shelf'
import { LookupRefused, onShelf } from '@/lib/shelf'
import type { HuntListing } from '@/lib/hunt'

export interface MemoryState {
  user: AuthUser | null
  /** The sharing choices, null until made. */
  profile: Profile | null
  /** Saved games by game id. */
  saved: Map<string, SavedGame>
  /** Every copy, sold ones included, by its own id. */
  collection: Map<string, CollectionItem>
  /** Barcodes paired with games by hand: code to game id. */
  barcodePairs: Map<string, string>
  /** Unknown barcodes queued for a lookup. */
  requests: Set<string>
  /** Every code asked of the database, in order, repeats included. */
  lookups: string[]
  /** The copies of a game still on the shelf, in the order they were added. */
  copiesOf(gameId: string): CollectionItem[]
  /** The first such copy, for tests that speak of "the" copy of a game. */
  copyOf(gameId: string): CollectionItem | undefined
  /** The address the last magic link was requested for. */
  sentTo: string | null
  /** The redirect the last Google sign-in asked for. */
  googleRedirect: string | null
  deleted: boolean
  /** Simulates the browser coming back from the provider signed in. */
  completeSignIn(user: AuthUser): void
  /** The hunt listings in the store (migration 0010), by id. */
  hunt: Map<string, HuntListing>
  /** How many pages are listening for hunt listings right now, joined or not. */
  huntWatchers: number
  /** How many of them have joined, and so hear what is written. */
  huntLive: number
  /** Writes a listing the way the collector would; members listening hear it. */
  pushHunt(row: HuntListing): void
}

export const testUser: AuthUser = {
  id: 'user-1',
  email: 'collector@example.com',
  name: 'Collector',
  avatarUrl: null,
}

const SEED_DAY = '2026-09-07T00:00:00Z'

/**
 * An in-memory backend for tests and local demos. Every call resolves on the
 * next tick, which is enough to exercise loading states without a network.
 */
export function memoryBackend(
  seed: {
    user?: AuthUser | null
    /** Game ids, or full rows when a target matters. */
    saved?: (string | SavedGame)[]
    collection?: CollectionItem[]
    /** Answer like a store from before migration 0004: rows without an id. */
    legacy?: boolean
    profile?: Profile | null
    /** Shelf names other people already hold. */
    takenSlugs?: string[]
    barcodePairs?: BarcodePair[]
    /** The database's codes (migration 0009), which lookupBarcode answers from. */
    codes?: CodeRow[]
    /** Refuse every lookup for this reason, or ('fail') fail it like a dropped connection. */
    lookup?: LookupRefusal | 'fail'
    /** The user ids let into the hunt panel. */
    hunters?: string[]
    /** The hunt listings already in the store. */
    hunt?: HuntListing[]
    /** Answer like a store without migration 0010: there is no is_hunter, so nobody is a member. */
    noHunt?: boolean
    /** Fail this many is_hunter calls like a dropped connection before answering. */
    huntFlaky?: number
    /** Hold listHunt's answer, taken when asked, until this settles: a read still on the wire. */
    huntHold?: Promise<void>
    /** Fail every listHunt like a dropped connection, once any hold settles. */
    huntReadFail?: boolean
    /** Hold every watcher's join until this settles: writes before it are not heard. */
    huntJoin?: Promise<void>
  } = {},
): { backend: ShelfBackend; state: MemoryState } {
  const listeners = new Set<(user: AuthUser | null, event: AuthEvent) => void>()
  const emit = (event: AuthEvent) => {
    for (const cb of listeners) cb(state.user, event)
  }
  let copies = 0
  const nextId = () => `copy-${++copies}`
  const seeded = (seed.collection ?? []).map((c) => ({
    ...c,
    id: c.id ?? nextId(),
    paid_cents: c.paid_cents ?? null,
    edition: c.edition ?? null,
    barcode: c.barcode ?? null,
    region: c.region ?? null,
    serial: c.serial ?? null,
  }))
  const savedRows = (seed.saved ?? []).map((s): SavedGame =>
    typeof s === 'string' ? { game_id: s, created_at: SEED_DAY, target_cents: null } : { ...s, target_cents: s.target_cents ?? null },
  )
  const state: MemoryState = {
    user: seed.user ?? null,
    profile: seed.profile ?? null,
    saved: new Map(savedRows.map((s) => [s.game_id, s])),
    collection: new Map(seeded.map((c) => [c.id, c])),
    barcodePairs: new Map((seed.barcodePairs ?? []).map((p) => [p.code, p.game_id])),
    requests: new Set(),
    lookups: [],
    copiesOf(gameId) {
      return [...state.collection.values()].filter((c) => c.game_id === gameId && onShelf(c))
    },
    copyOf(gameId) {
      return state.copiesOf(gameId)[0]
    },
    sentTo: null,
    googleRedirect: null,
    deleted: false,
    completeSignIn(user) {
      state.user = user
      emit('signed-in')
    },
    hunt: new Map((seed.hunt ?? []).map((l) => [l.id, l])),
    huntWatchers: 0,
    huntLive: 0,
    pushHunt(row) {
      state.hunt.set(row.id, row)
      // The select policy: only a member hears it, and only once joined.
      if (isHunter()) for (const w of huntJoined) w(row)
    },
  }
  const requireUser = () => {
    if (!state.user) throw new Error('Sign in first')
  }
  const isHunter = () => state.user !== null && (seed.hunters ?? []).includes(state.user.id)
  const huntWatchers = new Set<(row: HuntListing) => void>()
  const huntJoined = new Set<(row: HuntListing) => void>()
  let huntFlaky = seed.huntFlaky ?? 0
  const countWatchers = () => {
    state.huntWatchers = huntWatchers.size
    state.huntLive = huntJoined.size
  }

  const backend: ShelfBackend = {
    getUser: async () => state.user,
    onAuthChange(cb) {
      listeners.add(cb)
      return () => listeners.delete(cb)
    },
    async signInWithGoogle(redirectTo) {
      state.googleRedirect = redirectTo
    },
    async signInWithEmail(email) {
      // A well-formed address the backend still refuses, so tests can see
      // how a server-side failure is shown.
      if (email.endsWith('@example.invalid')) throw new Error('Email rate limit exceeded')
      state.sentTo = email
    },
    async signOut() {
      state.user = null
      emit('signed-out')
    },
    async listSaved() {
      requireUser()
      return [...state.saved.values()]
    },
    async save(id) {
      requireUser()
      if (!state.saved.has(id)) state.saved.set(id, { game_id: id, created_at: SEED_DAY, target_cents: null })
    },
    async unsave(id) {
      requireUser()
      state.saved.delete(id)
    },
    async setTarget(id, cents) {
      requireUser()
      const before = state.saved.get(id)
      if (!before) throw new Error('Not saved')
      state.saved.set(id, { ...before, target_cents: cents })
    },
    async listCollection() {
      requireUser()
      const rows = [...state.collection.values()]
      if (!seed.legacy) return rows
      return rows.map((r) => {
        const row = { ...r }
        delete row.id
        return row
      })
    },
    async addCopy(copy: NewCopy) {
      requireUser()
      const item: CollectionItem = {
        id: nextId(),
        game_id: copy.game_id,
        condition: copy.condition,
        added_at: SEED_DAY,
        paid_cents: copy.paid_cents ?? null,
        acquired_on: copy.acquired_on ?? null,
        notes: copy.notes ?? null,
        sold_cents: null,
        sold_on: null,
        edition: copy.edition ?? null,
        barcode: copy.barcode ?? null,
        region: copy.region ?? null,
        serial: copy.serial ?? null,
      }
      state.collection.set(item.id!, item)
      return item
    },
    async addCopies(copies: NewCopy[]) {
      const out: CollectionItem[] = []
      for (const c of copies) out.push(await backend.addCopy(c))
      return out
    },
    async updateCopy(id, patch: CopyPatch) {
      requireUser()
      const before = state.collection.get(id)
      if (!before) throw new Error('No such copy')
      state.collection.set(id, { ...before, ...patch })
    },
    async removeCopy(id) {
      requireUser()
      state.collection.delete(id)
    },
    async listBarcodePairs() {
      requireUser()
      return [...state.barcodePairs].map(([code, game_id]) => ({ code, game_id }))
    },
    async saveBarcodePair(code, gameId) {
      requireUser()
      state.barcodePairs.set(code, gameId)
    },
    async lookupBarcode(code) {
      state.lookups.push(code)
      if (!state.user) throw new LookupRefused('signed-out')
      if (seed.lookup === 'fail') throw new Error('Failed to fetch')
      if (seed.lookup) throw new LookupRefused(seed.lookup)
      if (!/^[0-9]{13}$/.test(code)) throw new LookupRefused('malformed')
      return (seed.codes ?? []).find((r) => r.code === code) ?? null
    },
    async requestLookup(code) {
      requireUser()
      state.requests.add(code)
    },
    async getProfile() {
      requireUser()
      return state.profile
    },
    async saveProfile(p) {
      requireUser()
      if ((seed.takenSlugs ?? []).includes(p.slug)) throw new Error('That name is taken.')
      state.profile = { ...p }
    },
    async deleteAccount() {
      requireUser()
      state.deleted = true
      state.saved.clear()
      state.collection.clear()
      state.barcodePairs.clear()
      state.requests.clear()
      state.profile = null
      state.user = null
      emit('signed-out')
    },
    async isHunter() {
      if (seed.noHunt) return false
      if (huntFlaky > 0) {
        huntFlaky -= 1
        throw new Error('Failed to fetch')
      }
      return isHunter()
    },
    async listHunt() {
      // RLS answers a non-member with no rows, not with an error.
      if (!isHunter()) return []
      const rows = [...state.hunt.values()]
        .filter((l) => l.active)
        .sort((a, b) => b.first_seen_at.localeCompare(a.first_seen_at))
      await seed.huntHold
      if (seed.huntReadFail) throw new Error('Failed to fetch')
      return rows
    },
    watchHunt(onRow, onLive) {
      // Like Realtime: subscribing returns at once, and changes flow only
      // after the join, which is announced.
      huntWatchers.add(onRow)
      countWatchers()
      void Promise.resolve(seed.huntJoin).then(() => {
        if (!huntWatchers.has(onRow)) return
        huntJoined.add(onRow)
        countWatchers()
        onLive?.()
      })
      return () => {
        huntWatchers.delete(onRow)
        huntJoined.delete(onRow)
        countWatchers()
      }
    },
  }
  return { backend, state }
}
