import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { LookupRefused, type CodeRow } from './shelf'

/*
  The one module that speaks to the Supabase SDK, against a stand-in for
  the SDK that records every call: the table, the function and the
  arguments are what the migrations under supabase/migrations name, and a
  misspelt one would only show against the live database otherwise.
*/

type Result = { data: unknown; error: { code?: string; message: string } | null }
const calls: { kind: string; name: string; args: unknown[] }[] = []
let next: Result = { data: [], error: null }
let session: { user: { id: string; email?: string; user_metadata?: Record<string, unknown> } } | null = null

/** A query builder: every method records itself and returns the builder, which resolves to the next result. */
function builder(table: string) {
  const b: Record<string, unknown> = {}
  const chain = new Proxy(b, {
    get(_, prop: string) {
      if (prop === 'then') return (ok: (r: Result) => unknown, bad: (e: unknown) => unknown) => Promise.resolve(next).then(ok, bad)
      return (...args: unknown[]) => {
        calls.push({ kind: prop, name: table, args })
        return chain
      }
    },
  })
  return chain
}

const auth = {
  getSession: async () => ({ data: { session } }),
  onAuthStateChange: (cb: (event: string, s: typeof session) => void) => {
    cb('SIGNED_IN', session)
    cb('TOKEN_REFRESHED', session)
    return { data: { subscription: { unsubscribe: () => calls.push({ kind: 'unsubscribe', name: 'auth', args: [] }) } } }
  },
  signInWithOAuth: async (args: unknown) => (calls.push({ kind: 'oauth', name: 'auth', args: [args] }), { error: null }),
  signInWithOtp: async (args: unknown) => (calls.push({ kind: 'otp', name: 'auth', args: [args] }), { error: null }),
  signOut: async () => (calls.push({ kind: 'signOut', name: 'auth', args: [] }), { error: null }),
}

/** The realtime channel the hunt panel opens: what it listened for, and the callback to drive it. */
let heard: { filter: unknown; cb: (payload: { new: unknown }) => void } | null = null
/** The status callback the last channel subscribed with, to say it joined, failed or closed. */
let status: ((s: string) => void) | null = null
const channel = (name: string) => {
  const ch = {
    on: (type: string, filter: unknown, cb: (payload: { new: unknown }) => void) => {
      calls.push({ kind: 'on', name, args: [type, filter] })
      heard = { filter, cb }
      return ch
    },
    subscribe: (cb?: (s: string) => void) => {
      calls.push({ kind: 'subscribe', name, args: [] })
      status = cb ?? null
      return ch
    },
  }
  return ch
}

vi.mock('@supabase/supabase-js', () => ({
  createClient: () => ({
    auth,
    channel,
    removeChannel: async () => calls.push({ kind: 'removeChannel', name: 'realtime', args: [] }),
    from: (table: string) => builder(table),
    rpc: (name: string, args?: unknown) => {
      calls.push({ kind: 'rpc', name, args: [args] })
      return Promise.resolve(next)
    },
  }),
}))

const row: CodeRow = {
  code: '2000000000015',
  game_id: 'made-up-quest-ps2',
  title: 'Made-Up Quest',
  platform: 'ps2',
  game_region: 'NTSC-U',
  region: 'PAL',
  serial: 'SLES-00000',
  variant: null,
}

async function backend() {
  const { loadSupabaseBackend } = await import('./supabase')
  return loadSupabaseBackend()
}

describe('the Supabase backend', () => {
  beforeEach(() => {
    vi.stubEnv('VITE_SUPABASE_URL', 'https://example.supabase.co')
    vi.stubEnv('VITE_SUPABASE_ANON_KEY', 'anon-key')
    calls.length = 0
    next = { data: [], error: null }
    session = { user: { id: 'user-1', email: 'collector@example.com', user_metadata: { full_name: 'Collector', avatar_url: 'https://a/b.png' } } }
  })
  afterEach(() => vi.unstubAllEnvs())

  it('refuses to start without the project in the environment', async () => {
    vi.stubEnv('VITE_SUPABASE_URL', '')
    await expect(backend()).rejects.toThrow(/not configured/)
  })

  it('asks lookup_barcode for one code by p_code and answers with its one row, or null', async () => {
    const b = await backend()
    next = { data: [row], error: null }
    expect(await b.lookupBarcode(row.code)).toEqual(row)
    expect(calls).toEqual([{ kind: 'rpc', name: 'lookup_barcode', args: [{ p_code: row.code }] }])
    next = { data: [], error: null }
    expect(await b.lookupBarcode('2000000000022')).toBeNull()
  })

  it("says why lookup_barcode refused, from the function's own words", async () => {
    const b = await backend()
    next = { data: null, error: { code: 'P0001', message: 'barcode lookup limit reached' } }
    await expect(b.lookupBarcode(row.code)).rejects.toEqual(new LookupRefused('limit'))
    next = { data: null, error: { code: 'PGRST202', message: 'Could not find the function public.lookup_barcode(p_code) in the schema cache' } }
    await expect(b.lookupBarcode(row.code)).rejects.toBeInstanceOf(LookupRefused)
    // Only signed-in people may run it, so a call made with the anon key is refused by the grant.
    next = { data: null, error: { code: '42501', message: 'permission denied for function lookup_barcode' } }
    await expect(b.lookupBarcode(row.code)).rejects.toEqual(new LookupRefused('signed-out'))
    next = { data: null, error: { message: 'Failed to fetch' } }
    await expect(b.lookupBarcode(row.code)).rejects.toThrow('Failed to fetch')
  })

  it('reads and writes the tables the migrations name', async () => {
    const b = await backend()
    expect(await b.getUser()).toEqual({ id: 'user-1', email: 'collector@example.com', name: 'Collector', avatarUrl: 'https://a/b.png' })
    const events: string[] = []
    b.onAuthChange((_, e) => events.push(e))()
    expect(events).toEqual(['signed-in', 'refresh'])
    await b.signInWithGoogle('https://site/')
    await b.signInWithEmail('collector@example.com', 'https://site/')

    next = { data: [{ game_id: 'a-ps2', created_at: 'x', target_cents: 500 }, { game_id: 'b-ps2', created_at: 'y' }], error: null }
    expect(await b.listSaved()).toEqual([
      { game_id: 'a-ps2', created_at: 'x', target_cents: 500 },
      { game_id: 'b-ps2', created_at: 'y', target_cents: undefined },
    ])
    next = { data: null, error: null }
    await b.save('a-ps2')
    await b.unsave('a-ps2')
    await b.setTarget('a-ps2', 900)

    const stored = { id: 'c1', game_id: 'a-ps2', condition: 'cib', added_at: 'z', paid_cents: null, region: 'PAL', serial: null }
    next = { data: [stored], error: null }
    expect((await b.listCollection())[0]).toMatchObject({ id: 'c1', game_id: 'a-ps2', region: 'PAL', edition: undefined })
    expect(await b.addCopy({ game_id: 'a-ps2', condition: 'cib' })).toMatchObject({ id: 'c1' })
    expect(await b.addCopies([{ game_id: 'a-ps2', condition: 'cib' }])).toHaveLength(1)
    next = { data: [], error: null }
    await expect(b.addCopy({ game_id: 'a-ps2', condition: 'cib' })).rejects.toThrow(/not saved/)
    next = { data: null, error: null }
    await b.updateCopy('c1', { notes: 'x' })
    await b.removeCopy('c1')

    next = { data: [{ code: '2000000000015', game_id: 'a-ps2' }], error: null }
    expect(await b.listBarcodePairs()).toEqual([{ code: '2000000000015', game_id: 'a-ps2' }])
    next = { data: null, error: null }
    await b.saveBarcodePair('2000000000015', 'a-ps2')
    await b.requestLookup('2000000000015')

    next = { data: { slug: 'rafa', is_public: true, share_paid: false }, error: null }
    expect(await b.getProfile()).toEqual({ slug: 'rafa', is_public: true, share_paid: false })
    next = { data: null, error: null }
    await b.saveProfile({ slug: 'rafa', is_public: true, share_paid: false })
    await b.deleteAccount()
    await b.signOut()

    const tables = new Set(calls.filter((c) => c.kind === 'from' || c.name !== 'auth').map((c) => c.name))
    expect([...tables].sort()).toEqual(['barcode_reports', 'barcode_requests', 'collection_items', 'delete_my_account', 'profiles', 'saved_games'])
    expect(calls.some((c) => c.kind === 'upsert' && c.name === 'barcode_requests')).toBe(true)
  })

  it('asks is_hunter, takes a store without it as not a member, and any other failure as no answer', async () => {
    const b = await backend()
    next = { data: true, error: null }
    expect(await b.isHunter()).toBe(true)
    expect(calls).toEqual([{ kind: 'rpc', name: 'is_hunter', args: [undefined] }])
    next = { data: false, error: null }
    expect(await b.isHunter()).toBe(false)
    next = { data: null, error: { code: 'PGRST202', message: 'Could not find the function public.is_hunter without parameters' } }
    expect(await b.isHunter()).toBe(false)
    // Not a no: the caller may ask again rather than hide the panel.
    next = { data: null, error: { message: 'Failed to fetch' } }
    await expect(b.isHunter()).rejects.toThrow(/Failed to fetch/)
  })

  it('reads the active hunt listings newest first, and hears every one written after', async () => {
    const b = await backend()
    const listed = { id: 'olx:1', title: 'Test Kart 64' }
    next = { data: [listed], error: null }
    expect(await b.listHunt()).toEqual([listed])
    expect(calls.filter((c) => c.name === 'hunt_listings')).toEqual([
      { kind: 'select', name: 'hunt_listings', args: ['*'] },
      { kind: 'eq', name: 'hunt_listings', args: ['active', true] },
      { kind: 'order', name: 'hunt_listings', args: ['first_seen_at', { ascending: false }] },
      { kind: 'limit', name: 'hunt_listings', args: [500] },
    ])
    next = { data: null, error: { message: 'permission denied for table hunt_listings' } }
    await expect(b.listHunt()).rejects.toThrow(/permission denied/)

    const rows: unknown[] = []
    let joins = 0
    const stop = b.watchHunt(
      (r) => rows.push(r),
      () => (joins += 1),
    )
    expect(heard?.filter).toEqual({ event: '*', schema: 'public', table: 'hunt_listings' })
    heard!.cb({ new: listed })
    // A delete carries no row: nothing to show.
    heard!.cb({ new: {} })
    expect(rows).toEqual([listed])
    // Each join, the first and any after a dropped connection, is announced;
    // a failure to join is not.
    expect(joins).toBe(0)
    status!('SUBSCRIBED')
    status!('CHANNEL_ERROR')
    status!('SUBSCRIBED')
    expect(joins).toBe(2)
    stop()
    expect(calls.at(-1)).toEqual({ kind: 'removeChannel', name: 'realtime', args: [] })

    // A panel opened again gets a channel of its own, not the one leaving.
    b.watchHunt(() => {})()
    const topics = calls.filter((c) => c.kind === 'subscribe').map((c) => c.name)
    expect(topics).toHaveLength(2)
    expect(new Set(topics).size).toBe(2)
    expect(topics.every((t) => t.startsWith('hunt-listings'))).toBe(true)
  })

  it('stops a write when nobody is signed in, and says why a call failed', async () => {
    const b = await backend()
    session = null
    expect(await b.getUser()).toBeNull()
    await expect(b.save('a-ps2')).rejects.toThrow('Sign in first')
    session = { user: { id: 'user-1' } }
    next = { data: null, error: { code: '23505', message: 'duplicate key' } }
    await expect(b.saveProfile({ slug: 'rafa', is_public: true, share_paid: false })).rejects.toThrow('That name is taken.')
  })
})
