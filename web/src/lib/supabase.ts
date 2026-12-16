import { explainError, retryOnClockSkew, retryWithoutColumns, type ApiError } from '@/lib/retry'
import {
  BARCODE_COLUMNS,
  REGION_COLUMNS,
  IMPORT_CHUNK,
  lookupFailure,
  type AuthEvent,
  type AuthUser,
  type BarcodePair,
  type CodeRow,
  type CollectionItem,
  type NewCopy,
  type Profile,
  type ShelfBackend,
} from '@/lib/shelf'
import type { Condition, Edition } from '@/lib/types'
import { HUNT_LIMIT, type HuntListing } from '@/lib/hunt'
import type { Region } from '@/lib/region'

export function supabaseEnv(): { url: string; anonKey: string } | null {
  const url = import.meta.env.VITE_SUPABASE_URL
  const anonKey = import.meta.env.VITE_SUPABASE_ANON_KEY
  return url && anonKey ? { url, anonKey } : null
}

/** A function rather than a constant so tests can flip the environment. */
export function isAuthEnabled(): boolean {
  return supabaseEnv() !== null
}

/**
 * The only module that touches the Supabase SDK, and it loads it on demand:
 * the account provider calls this when a stored session may exist, when the
 * browser returns from the provider, or on the first click on Sign in. An
 * anonymous visitor reading prices never downloads the chunk, and a build
 * without the environment never even references it.
 */
export async function loadSupabaseBackend(): Promise<ShelfBackend> {
  const env = supabaseEnv()
  if (!env) throw new Error('Supabase is not configured')
  const { createClient } = await import('@supabase/supabase-js')
  const client = createClient(env.url, env.anonKey, {
    auth: {
      // PKCE puts the code in the query string, ahead of the hash the router
      // owns; the implicit flow would put tokens in the fragment and collide.
      flowType: 'pkce',
      detectSessionInUrl: true,
      persistSession: true,
      autoRefreshToken: true,
      storageKey: 'retroheat-auth',
    },
  })

  type RawUser = { id: string; email?: string; user_metadata?: Record<string, unknown> }
  const toUser = (u: RawUser | null | undefined): AuthUser | null => {
    if (!u) return null
    const meta = u.user_metadata ?? {}
    const str = (v: unknown) => (typeof v === 'string' && v ? v : null)
    return {
      id: u.id,
      email: u.email ?? null,
      name: str(meta.full_name) ?? str(meta.name),
      avatarUrl: str(meta.avatar_url) ?? str(meta.picture),
    }
  }

  const uid = async (): Promise<string> => {
    const { data } = await client.auth.getSession()
    const id = data.session?.user.id
    if (!id) throw new Error('Sign in first')
    return id
  }

  // Numbers the hunt panel's realtime channels, so no two share a topic.
  let huntChannels = 0

  const check = (error: ApiError | null) => {
    if (error) throw new Error(explainError(error))
  }

  // Row mirrors collection_items by hand: keep it in step with
  // supabase/migrations. A key missing from the row altogether means the
  // column does not exist yet: without paid_cents the page hides the field
  // (0003); without id the shelf reads but refuses to write (0004); without
  // edition the Info window has no edition to offer (0006); without region it
  // offers no region or serial (0007).
  type Row = {
    id?: string
    game_id: string
    condition: Condition
    added_at: string
    paid_cents?: number | null
    acquired_on?: string | null
    notes?: string | null
    sold_cents?: number | null
    sold_on?: string | null
    edition?: Edition | null
    barcode?: string | null
    region?: Region | null
    serial?: string | null
  }
  const toItem = (r: Row): CollectionItem => {
    const copies = 'id' in r
    return {
      id: copies ? r.id : undefined,
      game_id: r.game_id,
      condition: r.condition,
      added_at: r.added_at,
      paid_cents: 'paid_cents' in r ? (r.paid_cents ?? null) : undefined,
      acquired_on: copies ? (r.acquired_on ?? null) : undefined,
      notes: copies ? (r.notes ?? null) : undefined,
      sold_cents: copies ? (r.sold_cents ?? null) : undefined,
      sold_on: copies ? (r.sold_on ?? null) : undefined,
      edition: 'edition' in r ? (r.edition ?? null) : undefined,
      barcode: 'barcode' in r ? (r.barcode ?? null) : undefined,
      region: 'region' in r ? (r.region ?? null) : undefined,
      serial: 'serial' in r ? (r.serial ?? null) : undefined,
    }
  }

  // A scanned copy names its edition and barcode, and a copy may name its
  // region and serial; on a store from before 0006 or 0007 the insert is
  // refused for those columns and goes again without them, one migration's
  // columns at a time, so the copy is on the shelf either way and keeps what
  // the store can hold.
  const insertCopies = (rows: (NewCopy & { user_id: string })[]) =>
    retryWithoutColumns(rows, REGION_COLUMNS, (outer) =>
      retryWithoutColumns(outer, BARCODE_COLUMNS, (r) => retryOnClockSkew(() => client.from('collection_items').insert(r).select())),
    )

  return {
    async getUser() {
      const { data } = await client.auth.getSession()
      return toUser(data.session?.user)
    },
    onAuthChange(cb) {
      const events: Record<string, AuthEvent> = {
        INITIAL_SESSION: 'initial',
        SIGNED_IN: 'signed-in',
        SIGNED_OUT: 'signed-out',
      }
      const { data } = client.auth.onAuthStateChange((event, session) => {
        // Nothing else from the SDK is awaited in here: supabase-js warns that
        // doing so deadlocks. The provider fetches lists in an effect instead.
        cb(toUser(session?.user), events[event] ?? 'refresh')
      })
      return () => data.subscription.unsubscribe()
    },
    async signInWithGoogle(redirectTo) {
      const { error } = await client.auth.signInWithOAuth({ provider: 'google', options: { redirectTo } })
      check(error)
    },
    async signInWithEmail(email, redirectTo) {
      const { error } = await client.auth.signInWithOtp({
        email,
        options: { emailRedirectTo: redirectTo, shouldCreateUser: true },
      })
      check(error)
    },
    async signOut() {
      const { error } = await client.auth.signOut()
      check(error)
    },
    // Every database call goes through retryOnClockSkew: a token minted a
    // moment ago can be refused as "issued at future" and pass seconds later.
    async listSaved() {
      // Every column, for the same reason as the collection: a row without
      // the target_cents key means migration 0004 is not applied yet.
      const { data, error } = await retryOnClockSkew(() =>
        client.from('saved_games').select('*').order('created_at', { ascending: false }),
      )
      check(error)
      type SavedRow = { game_id: string; created_at: string; target_cents?: number | null }
      return ((data ?? []) as SavedRow[]).map((r) => ({
        game_id: r.game_id,
        created_at: r.created_at,
        target_cents: 'target_cents' in r ? (r.target_cents ?? null) : undefined,
      }))
    },
    async setTarget(gameId, cents) {
      const user_id = await uid()
      const { error } = await retryOnClockSkew(() =>
        client.from('saved_games').update({ target_cents: cents }).eq('user_id', user_id).eq('game_id', gameId),
      )
      check(error)
    },
    async save(gameId) {
      const user_id = await uid()
      const { error } = await retryOnClockSkew(() =>
        client
          .from('saved_games')
          .upsert({ user_id, game_id: gameId }, { onConflict: 'user_id,game_id', ignoreDuplicates: true }),
      )
      check(error)
    },
    async unsave(gameId) {
      const user_id = await uid()
      const { error } = await retryOnClockSkew(() =>
        client.from('saved_games').delete().eq('user_id', user_id).eq('game_id', gameId),
      )
      check(error)
    },
    async listCollection() {
      // Every column, so a site deployed ahead of a migration still loads the
      // shelf; toItem reads what is there.
      const { data, error } = await retryOnClockSkew(() =>
        client.from('collection_items').select('*').order('added_at', { ascending: false }),
      )
      check(error)
      return ((data ?? []) as Row[]).map(toItem)
    },
    async addCopy(copy) {
      const user_id = await uid()
      // The store names the copy, so the row comes back rather than a count.
      const { data, error } = await insertCopies([{ user_id, ...copy }])
      check(error)
      const row = (data as Row[] | null)?.[0]
      if (!row) throw new Error('The copy was not saved; try again')
      return toItem(row)
    },
    async addCopies(copies) {
      const user_id = await uid()
      const out: CollectionItem[] = []
      // A shelf of hundreds goes in a few requests; a failure names the chunk
      // and leaves the earlier ones in place, which the review list can show.
      for (let start = 0; start < copies.length; start += IMPORT_CHUNK) {
        const chunk = copies.slice(start, start + IMPORT_CHUNK).map((c) => ({ user_id, ...c }))
        const { data, error } = await insertCopies(chunk)
        check(error)
        out.push(...((data ?? []) as Row[]).map(toItem))
      }
      return out
    },
    async updateCopy(id, patch) {
      const user_id = await uid()
      const { error } = await retryOnClockSkew(() =>
        client.from('collection_items').update(patch).eq('id', id).eq('user_id', user_id),
      )
      check(error)
    },
    async removeCopy(id) {
      const user_id = await uid()
      const { error } = await retryOnClockSkew(() =>
        client.from('collection_items').delete().eq('id', id).eq('user_id', user_id),
      )
      check(error)
    },
    async listBarcodePairs() {
      const { data, error } = await retryOnClockSkew(() => client.from('barcode_reports').select('code,game_id'))
      check(error)
      return (data ?? []) as BarcodePair[]
    },
    async saveBarcodePair(code, gameId) {
      const user_id = await uid()
      const { error } = await retryOnClockSkew(() =>
        client.from('barcode_reports').upsert({ user_id, code, game_id: gameId, created_at: new Date().toISOString() }, { onConflict: 'user_id,code' }),
      )
      check(error)
    },
    async lookupBarcode(code) {
      // One code at a time, signed in, counted per day by the database
      // (0009): the site never holds a list of codes to look through.
      const { data, error } = await retryOnClockSkew(() => client.rpc('lookup_barcode', { p_code: code }))
      if (error) throw lookupFailure(error)
      return ((data ?? []) as CodeRow[])[0] ?? null
    },
    async requestLookup(code) {
      const user_id = await uid()
      // Asking twice about one box is the same request; the first stands.
      const { error } = await retryOnClockSkew(() =>
        client.from('barcode_requests').upsert({ user_id, code }, { onConflict: 'user_id,code', ignoreDuplicates: true }),
      )
      check(error)
    },
    async getProfile() {
      const user_id = await uid()
      const { data, error } = await retryOnClockSkew(() =>
        client.from('profiles').select('slug,is_public,share_paid').eq('user_id', user_id).maybeSingle(),
      )
      check(error)
      return (data as Profile | null) ?? null
    },
    async saveProfile(p) {
      const user_id = await uid()
      const { error } = await retryOnClockSkew(() =>
        client
          .from('profiles')
          .upsert({ user_id, slug: p.slug, is_public: p.is_public, share_paid: p.share_paid, updated_at: new Date().toISOString() }, { onConflict: 'user_id' }),
      )
      check(error)
    },
    async deleteAccount() {
      const { error } = await retryOnClockSkew(() => client.rpc('delete_my_account'))
      check(error)
      await client.auth.signOut()
    },
    async isHunter() {
      const { data, error } = await retryOnClockSkew(() => client.rpc('is_hunter'))
      // A store without 0010 has no such function (PostgREST's PGRST202): the
      // panel stays hidden, and nobody else is told it exists. Any other
      // failure is not an answer, and the caller may ask again.
      if (error?.code === 'PGRST202' || error?.code === '42883') return false
      check(error)
      return data === true
    },
    async listHunt() {
      const { data, error } = await retryOnClockSkew(() =>
        client
          .from('hunt_listings')
          .select('*')
          .eq('active', true)
          .order('first_seen_at', { ascending: false })
          .limit(HUNT_LIMIT),
      )
      check(error)
      return (data ?? []) as HuntListing[]
    },
    watchHunt(onRow, onLive) {
      // Realtime holds each insert and update to the select policy, so only a
      // member hears anything. A delete carries no row and is skipped; 0010
      // takes delete away from the collector, which retires a listing by
      // marking it inactive, and that arrives as an update.
      //
      // A topic of its own each time: the client hands back an existing
      // channel with the same topic, and one still leaving (the panel closed
      // and opened again quickly) would swallow the new subscription.
      huntChannels += 1
      const channel = client
        .channel(`hunt-listings-${huntChannels}`)
        .on('postgres_changes', { event: '*', schema: 'public', table: 'hunt_listings' }, (payload) => {
          const row = payload.new as Partial<HuntListing> | null
          if (row && typeof row.id === 'string') onRow(row as HuntListing)
        })
        .subscribe((status) => {
          // Changes flow only after the join, here and after every reconnect;
          // whatever was written before it is in the table, so read it now.
          // A channel that fails to join only means no live updates: the
          // page keeps what it read.
          if (status === 'SUBSCRIBED') onLive?.()
        })
      return () => {
        void client.removeChannel(channel)
      }
    },
  }
}
