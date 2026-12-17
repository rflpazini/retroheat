import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import type { Loadable } from '@/lib/data'
import {
  LookupRefused,
  onShelf,
  type AuthUser,
  type BarcodePair,
  type CodeRow,
  type CollectionItem,
  type CopyPatch,
  type NewCopy,
  type Profile,
  type SavedGame,
  type ShelfBackend,
} from '@/lib/shelf'
import { isAuthEnabled, loadSupabaseBackend } from '@/lib/supabase'
import type { Region } from '@/lib/region'
import type { Condition, Edition } from '@/lib/types'
import type { HuntListing } from '@/lib/hunt'

export type AccountStatus = 'disabled' | 'loading' | 'signed-out' | 'signed-in'

/** What a copy may carry beyond its game and condition when it joins the shelf. */
export interface AddCopyExtra {
  paid_cents?: number | null
  edition?: Edition | null
  /** The barcode it was scanned from, as 13 digits. */
  barcode?: string | null
  /** Its release when that is not its entry's, as a Japanese box scanned for a US entry. */
  region?: Region | null
  serial?: string | null
  /**
   * Skip the window asking what it cost. The scanner asks for the price
   * itself, and a window popping up between two boxes would stop the run.
   */
  quiet?: boolean
}

export interface Account {
  status: AccountStatus
  user: AuthUser | null
  signInOpen: boolean
  openSignIn: () => void
  closeSignIn: () => void
  signInWithGoogle: () => Promise<void>
  signInWithEmail: (email: string) => Promise<void>
  signOut: () => Promise<void>
  deleteAccount: () => Promise<void>
  /** Saved games by game id. */
  saved: Loadable<Map<string, SavedGame>>
  isSaved: (id: string) => boolean
  toggleSaved: (id: string) => Promise<void>
  /** False when the store has no target column yet (migration 0004 not applied). */
  targetSupported: boolean
  /** Sets, or with null forgets, the most the owner would pay for a saved game. */
  setTarget: (gameId: string, cents: number | null) => Promise<void>
  /** Every copy, sold ones included, keyed by copy id (by game id on a store from before migration 0004). */
  collection: Loadable<Map<string, CollectionItem>>
  /** False when the store has no copy ids yet: the shelf reads, but nothing on it can be written. */
  copiesSupported: boolean
  /** The copies of a game still on the shelf, oldest first. */
  copiesOf: (gameId: string) => CollectionItem[]
  /** The first copy of a game still on the shelf, for controls that speak of "the" copy. */
  owned: (gameId: string) => CollectionItem | undefined
  /** Sets the first copy's condition, adds a copy when there is none, or with null takes every copy off the shelf. */
  setOwned: (gameId: string, condition: Condition | null) => Promise<void>
  /** Puts one more copy on the shelf and returns it as the store named it; null when the write failed (the status strip says why). */
  addCopy: (gameId: string, condition: Condition, extra?: AddCopyExtra) => Promise<CollectionItem | null>
  /** Puts many copies on the shelf (an import) and says how many landed; throws with the store's words when it fails. */
  addCopies: (copies: NewCopy[]) => Promise<number>
  /** Changes a copy; true once the store has saved it, false when it did not (the status strip says why) or nothing was there. */
  updateCopy: (copyId: string, patch: CopyPatch) => Promise<boolean>
  /** Takes a copy off the shelf; true once the store has deleted it, false when it did not (the status strip says why) or nothing was there. */
  removeCopy: (copyId: string) => Promise<boolean>
  /** Records what a copy cost, or forgets it with null. */
  setPaid: (copyId: string, cents: number | null) => Promise<void>
  /** The copy just added to the shelf, for the window that asks what it cost; null when none. */
  pendingAdd: { copy_id: string; game_id: string; condition: Condition } | null
  dismissAdd: () => void
  /** The copy whose Info window is open, and whether it opened to record a sale. */
  infoCopy: { id: string; sell: boolean } | null
  openInfo: (copyId: string, opts?: { sell?: boolean }) => void
  closeInfo: () => void
  /** The sharing choices, fetched when the Sharing window opens; null data until the person made any. */
  profile: Loadable<Profile | null>
  /** Saves the sharing choices; throws with the store's words (e.g. "That name is taken.") so the window can say them. */
  saveProfile: (p: Profile) => Promise<void>
  sharingOpen: boolean
  openSharing: () => void
  closeSharing: () => void
  /** Whether the barcode scanner is open; opening it signed out asks to sign in instead. */
  scanOpen: boolean
  openScan: () => void
  closeScan: () => void
  /** The barcodes this person paired with games by hand; empty when the store has none or cannot say. */
  barcodePairs: () => Promise<BarcodePair[]>
  /** Remembers which game a barcode belongs to; says on the status strip when it could not. */
  saveBarcodePair: (code: string, gameId: string) => Promise<void>
  /**
   * The game and box the database knows a scanned code as, null when it has
   * no such code. Signed in only; throws LookupRefused (signed out, the day's
   * limit, a store without 0009) or an Error when it could not ask.
   */
  lookupBarcode: (code: string) => Promise<CodeRow | null>
  /**
   * Queues an unknown barcode for the scheduled lookup; true when queued.
   * Quiet on failure: a store without migration 0008 still scans.
   */
  requestLookup: (code: string) => Promise<boolean>
  /** Set when the lists came from the copy kept on this device because the network failed; says when that copy was saved. */
  offline: { at: string } | null
  /** The last failed write, in the backend's words; cleared by the next success. */
  error: string | null
  /** Why the last sign-in redirect failed, e.g. a magic link opened in another browser. */
  signInError: string | null
  /**
   * Whether the signed-in person is let into the hunt panel (migration 0010):
   * null while the store is still being asked, false for everyone else and
   * on a store without it.
   */
  hunter: boolean | null
  /** The hunt panel's active listings, newest first; throws with the store's words. */
  listHunt: () => Promise<HuntListing[]>
  /** Hears every listing the collector writes from now on, and onLive each time that starts; returns the unsubscribe. */
  watchHunt: (onRow: (row: HuntListing) => void, onLive?: () => void) => () => void
}

/** What a write is refused with on a store that predates copies. */
export const COPIES_MIGRATION =
  'The database has not been updated for copies yet (apply supabase/migrations/0004_copies.sql)'

const noop = async () => {}

/**
 * What every hook sees when there is no provider or no backend: accounts off,
 * empty lists, every action a no-op. Pages render exactly as they did before
 * accounts existed.
 */
const disabled: Account = {
  status: 'disabled',
  user: null,
  signInOpen: false,
  openSignIn: () => {},
  closeSignIn: () => {},
  signInWithGoogle: noop,
  signInWithEmail: noop,
  signOut: noop,
  deleteAccount: noop,
  saved: { status: 'ready', data: new Map() },
  isSaved: () => false,
  toggleSaved: noop,
  targetSupported: true,
  setTarget: noop,
  collection: { status: 'ready', data: new Map() },
  copiesSupported: true,
  copiesOf: () => [],
  owned: () => undefined,
  setOwned: noop,
  addCopy: async () => null,
  addCopies: async () => 0,
  updateCopy: async () => false,
  removeCopy: async () => false,
  setPaid: noop,
  pendingAdd: null,
  dismissAdd: () => {},
  infoCopy: null,
  openInfo: () => {},
  closeInfo: () => {},
  profile: { status: 'ready', data: null },
  saveProfile: noop,
  sharingOpen: false,
  openSharing: () => {},
  closeSharing: () => {},
  scanOpen: false,
  openScan: () => {},
  closeScan: () => {},
  barcodePairs: async () => [],
  saveBarcodePair: noop,
  lookupBarcode: () => Promise.reject(new LookupRefused('signed-out')),
  requestLookup: async () => false,
  offline: null,
  error: null,
  signInError: null,
  hunter: false,
  listHunt: async () => [],
  watchHunt: () => () => {},
}

const AccountContext = createContext<Account>(disabled)

/** True below a provider, so a nested one (the shell's own) steps aside. */
const Provided = createContext(false)

export function useAccount(): Account {
  return useContext(AccountContext)
}

export function messageOf(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

const RETURN_KEY = 'retroheat-auth-return'
const SESSION_KEY = 'retroheat-auth'
const AUTH_PARAMS = ['code', 'error', 'error_code', 'error_description']
/** How long a failed "am I in the hunt panel?" waits before it is asked again, once. */
const HUNT_RETRY_MS = 1500

/**
 * Whether the SDK must load on arrival: only when a session may exist or the
 * provider just sent the browser back. An anonymous visitor reading prices
 * never downloads it; the first click on Sign in does.
 */
function needsBackendNow(): boolean {
  try {
    if (localStorage.getItem(SESSION_KEY)) return true
  } catch {
    // Private browsing; no stored session to resume.
  }
  const params = new URL(window.location.href).searchParams
  return AUTH_PARAMS.some((k) => params.has(k))
}

/** Where the provider sends the browser back to: the site root, hash and all. */
function redirectTarget(): string {
  return `${window.location.origin}${import.meta.env.BASE_URL}`
}

function stashReturn(path: string) {
  try {
    sessionStorage.setItem(RETURN_KEY, path)
  } catch {
    // Private browsing; the user lands on the home board instead.
  }
}

function takeReturn(): string | null {
  try {
    const v = sessionStorage.getItem(RETURN_KEY)
    sessionStorage.removeItem(RETURN_KEY)
    return v
  } catch {
    return null
  }
}

/**
 * Strips the provider's query parameters once the SDK has read them. The hash
 * belongs to the router and replaceState leaves it alone, so no navigation
 * happens here.
 */
function consumeAuthParams(): { errorDescription: string | null } {
  const url = new URL(window.location.href)
  const errorDescription = url.searchParams.get('error_description')
  if (AUTH_PARAMS.some((k) => url.searchParams.has(k))) {
    for (const k of AUTH_PARAMS) url.searchParams.delete(k)
    window.history.replaceState(window.history.state, '', url)
  }
  return { errorDescription }
}

type Shelf = Loadable<Map<string, CollectionItem>>

/** The map key of a copy: its id, or the game on a store that has none yet. */
const keyOf = (item: CollectionItem) => item.id ?? item.game_id

/*
  The last good shelf, kept on this device, so a collector with no signal
  still sees what they own. It is written after every successful load and
  write and read only when the network fails; it is never a source of writes.
*/
interface Mirror {
  at: string
  saved: SavedGame[]
  collection: CollectionItem[]
}
const mirrorKey = (uid: string) => `retroheat-shelf-${uid}`

function readMirror(uid: string): Mirror | null {
  try {
    const raw = localStorage.getItem(mirrorKey(uid))
    if (!raw) return null
    const m = JSON.parse(raw) as Mirror
    return Array.isArray(m.saved) && Array.isArray(m.collection) && typeof m.at === 'string' ? m : null
  } catch {
    return null
  }
}

function writeMirror(uid: string, m: Mirror) {
  try {
    localStorage.setItem(mirrorKey(uid), JSON.stringify(m))
  } catch {
    // Private browsing or a full disk; the shelf simply has no offline copy.
  }
}

/** Whether every row carries a copy id; an empty shelf can be written to. */
function supported(shelf: Shelf): boolean {
  return shelf.status === 'ready' && [...shelf.data.values()].every((i) => i.id !== undefined)
}

/** The copies of a game still on the shelf, oldest first. */
function copiesIn(shelf: Map<string, CollectionItem>, gameId: string): CollectionItem[] {
  return [...shelf.values()]
    .filter((i) => i.game_id === gameId && onShelf(i))
    .sort((a, b) => a.added_at.localeCompare(b.added_at))
}

/**
 * Holds the signed-in user and their lists for everything under it. The
 * backend is loaded once, on demand; pass one explicitly in tests, or null to
 * run with accounts off.
 */
export function AccountProvider(props: {
  backend?: (() => Promise<ShelfBackend>) | null
  /** Load the backend on mount rather than on the first sign-in; defaults to when a session may exist. */
  eager?: boolean
  children: React.ReactNode
}) {
  // The shell mounts a provider of its own. When a test, or a future host,
  // has already put one above it, the inner one must not shadow it with a
  // fresh, disabled account.
  if (useContext(Provided)) return <>{props.children}</>
  return (
    <Provided.Provider value={true}>
      <AccountState {...props} />
    </Provided.Provider>
  )
}

function AccountState({
  backend,
  eager,
  children,
}: {
  backend?: (() => Promise<ShelfBackend>) | null
  eager?: boolean
  children: React.ReactNode
}) {
  // Fixed for the provider's life, so an inline loader in a test does not
  // restart the sign-in machinery on every render.
  const [load] = useState(() => (backend === undefined ? (isAuthEnabled() ? loadSupabaseBackend : null) : backend))
  // A backend handed in explicitly (tests) is wanted at once; the real one
  // only when a visitor may be signed in or is returning from the provider.
  const [loadNow] = useState(() => eager ?? (backend !== undefined || needsBackendNow()))
  const navigate = useNavigate()
  const location = useLocation()
  const navigateRef = useRef(navigate)
  navigateRef.current = navigate
  const locationRef = useRef(location)
  locationRef.current = location

  const ref = useRef<ShelfBackend | null>(null)
  const pending = useRef<Promise<ShelfBackend> | null>(null)
  const cancelled = useRef(false)
  const unsubscribe = useRef<() => void>(() => {})
  const [status, setStatus] = useState<AccountStatus>(!load ? 'disabled' : loadNow ? 'loading' : 'signed-out')
  const [user, setUser] = useState<AuthUser | null>(null)
  const [signInOpen, setSignInOpen] = useState(false)
  const [saved, setSaved] = useState<Loadable<Map<string, SavedGame>>>({ status: 'ready', data: new Map() })
  const [collection, setCollection] = useState<Shelf>({ status: 'ready', data: new Map() })
  const [error, setError] = useState<string | null>(null)
  const [offline, setOffline] = useState<Account['offline']>(null)
  const [pendingAdd, setPendingAdd] = useState<Account['pendingAdd']>(null)
  const [infoCopy, setInfoCopy] = useState<Account['infoCopy']>(null)
  const [profile, setProfile] = useState<Loadable<Profile | null>>({ status: 'ready', data: null })
  const [sharingOpen, setSharingOpen] = useState(false)
  const [scanOpen, setScanOpen] = useState(false)
  // A failed write's message belongs to the page it happened on; leaving the
  // page gives the status strip back to the price caveat. The same goes for
  // the windows about one copy, the shelf's sharing and the scanner.
  useEffect(() => {
    setError(null)
    setPendingAdd(null)
    setInfoCopy(null)
    setSharingOpen(false)
    setScanOpen(false)
  }, [location.pathname])
  const [signInError, setSignInError] = useState<string | null>(null)
  const savedRef = useRef(saved)
  savedRef.current = saved
  const errorRef = useRef(error)
  errorRef.current = error
  const collectionRef = useRef(collection)
  collectionRef.current = collection

  // ensure loads the backend once and wires it up; every action goes through
  // it, so the SDK arrives on the first click when it did not arrive on load.
  const ensure = useCallback((): Promise<ShelfBackend> => {
    if (!load) return Promise.reject(new Error('Accounts are not available right now'))
    if (!pending.current) {
      pending.current = (async () => {
        const b = await load()
        ref.current = b
        // getUser waits for the SDK to finish reading any ?code= from the
        // URL, which is why the parameters are only stripped afterwards.
        const u = await b.getUser()
        if (cancelled.current) return b
        const { errorDescription } = consumeAuthParams()
        if (errorDescription) {
          setSignInError(errorDescription)
          setSignInOpen(true)
        }
        setUser(u)
        setStatus(u ? 'signed-in' : 'signed-out')
        unsubscribe.current = b.onAuthChange((next, event) => {
          setUser(next)
          setStatus(next ? 'signed-in' : 'signed-out')
          if (event === 'signed-in') {
            setSignInOpen(false)
            setSignInError(null)
            consumeAuthParams()
            const back = takeReturn()
            if (back) navigateRef.current(back, { replace: true })
          }
        })
        return b
      })().catch((e: unknown) => {
        pending.current = null
        if (!cancelled.current) {
          setStatus('signed-out')
          setSignInError(messageOf(e))
        }
        throw e
      })
    }
    return pending.current
  }, [load])

  useEffect(() => {
    cancelled.current = false
    if (load && loadNow) void ensure().catch(() => {})
    return () => {
      cancelled.current = true
      unsubscribe.current()
    }
  }, [load, loadNow, ensure])

  // Lists follow the user. They are fetched here, never inside the auth
  // callback, which the SDK documents as a deadlock. When the fetch fails
  // and this device kept a copy, the copy is shown and marked as such.
  const userId = user?.id ?? null
  // Barcode answers are the asker's: another person starts from none.
  const codeAnswers = useRef(new Map<string, Promise<CodeRow | null>>())
  useEffect(() => {
    codeAnswers.current = new Map()
  }, [userId])
  const mirrorable = useRef(false)
  useEffect(() => {
    const b = ref.current
    mirrorable.current = false
    setOffline(null)
    if (!userId || !b) {
      setSaved({ status: 'ready', data: new Map() })
      setCollection({ status: 'ready', data: new Map() })
      return
    }
    let cancelled = false
    setSaved({ status: 'loading' })
    setCollection({ status: 'loading' })
    Promise.all([b.listSaved(), b.listCollection()])
      .then(([s, c]) => {
        if (cancelled) return
        mirrorable.current = true
        setSaved({ status: 'ready', data: new Map(s.map((g) => [g.game_id, g])) })
        setCollection({ status: 'ready', data: new Map(c.map((i) => [keyOf(i), i])) })
      })
      .catch((e: unknown) => {
        if (cancelled) return
        const m = readMirror(userId)
        if (m) {
          setSaved({ status: 'ready', data: new Map(m.saved.map((g) => [g.game_id, g])) })
          setCollection({ status: 'ready', data: new Map(m.collection.map((i) => [keyOf(i), i])) })
          setOffline({ at: m.at })
          return
        }
        setSaved({ status: 'error', error: messageOf(e) })
        setCollection({ status: 'error', error: messageOf(e) })
      })
    return () => {
      cancelled = true
    }
  }, [userId])

  // Membership of the hunt panel is asked once per person, quietly: a store
  // without 0010 answers no and the panel stays hidden, saying nothing. A
  // failure is not an answer, so it is asked once more before the panel
  // stays hidden for the visit. The answer names whom it is about, so a
  // second account never inherits it.
  const [huntAnswer, setHuntAnswer] = useState<{ user: string; yes: boolean } | null>(null)
  useEffect(() => {
    const b = ref.current
    if (!userId || !b) return
    let cancelled = false
    let retry: ReturnType<typeof setTimeout> | undefined
    const ask = (again: boolean) =>
      b.isHunter().then(
        (yes) => !cancelled && setHuntAnswer({ user: userId, yes }),
        () => {
          if (cancelled) return
          if (again) retry = setTimeout(() => ask(false), HUNT_RETRY_MS)
          else setHuntAnswer({ user: userId, yes: false })
        },
      )
    void ask(true)
    return () => {
      cancelled = true
      clearTimeout(retry)
    }
  }, [userId])
  const listHunt = useCallback(async () => (await ensure()).listHunt(), [ensure])
  // The panel only opens for a member, by which time the backend is loaded.
  const watchHunt = useCallback(
    (onRow: (row: HuntListing) => void, onLive?: () => void) => ref.current?.watchHunt(onRow, onLive) ?? (() => {}),
    [],
  )
  const hunter = status !== 'signed-in' ? false : huntAnswer?.user === userId ? huntAnswer.yes : null

  // Every good state of the lists goes to disk; a state served from disk does not.
  useEffect(() => {
    if (!userId || !mirrorable.current || saved.status !== 'ready' || collection.status !== 'ready') return
    writeMirror(userId, { at: new Date().toISOString(), saved: [...saved.data.values()], collection: [...collection.data.values()] })
  }, [userId, saved, collection])

  const signInWithGoogle = useCallback(async () => {
    stashReturn(locationRef.current.pathname)
    const b = await ensure()
    await b.signInWithGoogle(redirectTarget())
  }, [ensure])

  const signInWithEmail = useCallback(
    async (email: string) => {
      stashReturn(locationRef.current.pathname)
      const b = await ensure()
      await b.signInWithEmail(email, redirectTarget())
    },
    [ensure],
  )

  const signOut = useCallback(async () => {
    const b = await ensure()
    await b.signOut()
  }, [ensure])

  const deleteAccount = useCallback(async () => {
    const b = await ensure()
    await b.deleteAccount()
  }, [ensure])

  const toggleSaved = useCallback(async (id: string) => {
    const b = await ensure()
    const cur = savedRef.current
    if (cur.status !== 'ready') return
    const was = cur.data.has(id)
    const next = new Map(cur.data)
    if (was) next.delete(id)
    else next.set(id, { game_id: id, created_at: new Date().toISOString(), target_cents: null })
    setSaved({ status: 'ready', data: next })
    try {
      if (was) await b.unsave(id)
      else await b.save(id)
      setError(null)
    } catch (e) {
      setSaved(cur)
      setError(messageOf(e))
    }
  }, [])

  // As with a copy's fields: the latest target typed wins over a slower write.
  const targetSeq = useRef(new Map<string, number>())
  const setTarget = useCallback(async (gameId: string, cents: number | null) => {
    const seq = (targetSeq.current.get(gameId) ?? 0) + 1
    targetSeq.current.set(gameId, seq)
    let b: ShelfBackend
    try {
      b = await ensure()
    } catch (e) {
      setError(messageOf(e))
      return
    }
    const cur = savedRef.current
    if (cur.status !== 'ready') return
    const before = cur.data.get(gameId)
    if (!before) return
    if (before.target_cents === undefined) {
      setError(COPIES_MIGRATION)
      return
    }
    setSaved({ status: 'ready', data: new Map(cur.data).set(gameId, { ...before, target_cents: cents }) })
    try {
      await b.setTarget(gameId, cents)
      if (targetSeq.current.get(gameId) !== seq) return
      setError(null)
    } catch (e) {
      if (targetSeq.current.get(gameId) !== seq) return
      setSaved((s) => (s.status === 'ready' ? { status: 'ready', data: new Map(s.data).set(gameId, before) } : s))
      setError(messageOf(e))
    }
  }, [])

  // A shelf write needs the backend and a store with copy ids; either
  // missing is said once on the status strip and nothing moves.
  const ready = useCallback(async (): Promise<{ b: ShelfBackend; shelf: Map<string, CollectionItem> } | null> => {
    let b: ShelfBackend
    try {
      b = await ensure()
    } catch (e) {
      setError(messageOf(e))
      return null
    }
    const cur = collectionRef.current
    if (cur.status !== 'ready') return null
    if (!supported(cur)) {
      setError(COPIES_MIGRATION)
      return null
    }
    return { b, shelf: cur.data }
  }, [ensure])

  // Change one copy in place, whatever the shelf looks like by the time the
  // write comes back; a row put back after a failure keeps the rest as is.
  const patchShelf = useCallback((fn: (next: Map<string, CollectionItem>) => void) => {
    setCollection((c) => {
      if (c.status !== 'ready') return c
      const next = new Map(c.data)
      fn(next)
      return { status: 'ready', data: next }
    })
  }, [])

  // Copies whose insert is in flight carry a key of their own until the store
  // names them; nothing else may address them in the meantime.
  const tempSeq = useRef(0)
  const inFlight = useRef(new Set<string>())

  const addCopy = useCallback(
    async (gameId: string, condition: Condition, extra: AddCopyExtra = {}): Promise<CollectionItem | null> => {
      const r = await ready()
      if (!r) return null
      const { quiet, ...fields } = extra
      // Only what was given goes to the store, so an ordinary add never names
      // a column a store from before 0006 lacks.
      const copy: NewCopy = { game_id: gameId, condition }
      if (fields.paid_cents != null) copy.paid_cents = fields.paid_cents
      if (fields.edition) copy.edition = fields.edition
      if (fields.barcode) copy.barcode = fields.barcode
      if (fields.region) copy.region = fields.region
      if (fields.serial) copy.serial = fields.serial
      const temp = `pending-${++tempSeq.current}`
      inFlight.current.add(temp)
      patchShelf((next) =>
        next.set(temp, {
          id: temp,
          game_id: gameId,
          condition,
          added_at: new Date().toISOString(),
          paid_cents: copy.paid_cents ?? null,
          edition: copy.edition ?? null,
          barcode: copy.barcode ?? null,
          region: copy.region ?? null,
          serial: copy.serial ?? null,
        }),
      )
      const from = locationRef.current.pathname
      try {
        const row = await r.b.addCopy(copy)
        patchShelf((next) => {
          next.delete(temp)
          next.set(keyOf(row), row)
        })
        setError(null)
        // The copy gets the window asking what it cost once the write has
        // landed, and only if the visitor is still on the same page.
        if (!quiet && row.id && locationRef.current.pathname === from) setPendingAdd({ copy_id: row.id, game_id: gameId, condition })
        return row
      } catch (e) {
        patchShelf((next) => next.delete(temp))
        setError(messageOf(e))
        return null
      } finally {
        inFlight.current.delete(temp)
      }
    },
    [ready, patchShelf],
  )

  // An import: nothing optimistic, since the store names every row; the rows
  // come back and join the shelf, and the caller reports the count.
  const addCopies = useCallback(
    async (copies: NewCopy[]): Promise<number> => {
      const r = await ready()
      if (!r) throw new Error(errorRef.current ?? COPIES_MIGRATION)
      const rows = await r.b.addCopies(copies)
      patchShelf((next) => {
        for (const row of rows) next.set(keyOf(row), row)
      })
      setError(null)
      return rows.length
    },
    [ready, patchShelf],
  )

  // The latest edit of a copy wins: a slower earlier write must not put its
  // value, or its failure, over a later one.
  const copySeq = useRef(new Map<string, number>())
  const updateCopy = useCallback(
    async (copyId: string, patch: CopyPatch): Promise<boolean> => {
      const seq = (copySeq.current.get(copyId) ?? 0) + 1
      copySeq.current.set(copyId, seq)
      const r = await ready()
      if (!r || inFlight.current.has(copyId)) return false
      const before = r.shelf.get(copyId)
      if (!before) return false
      patchShelf((next) => next.set(copyId, { ...before, ...patch }))
      try {
        await r.b.updateCopy(copyId, patch)
        if (copySeq.current.get(copyId) === seq) setError(null)
        return true
      } catch (e) {
        if (copySeq.current.get(copyId) !== seq) return false
        // Put back this one copy, not the whole shelf as it was.
        patchShelf((next) => next.set(copyId, before))
        setError(messageOf(e))
        return false
      }
    },
    [ready, patchShelf],
  )

  const removeCopy = useCallback(
    async (copyId: string): Promise<boolean> => {
      const r = await ready()
      if (!r || inFlight.current.has(copyId)) return false
      const before = r.shelf.get(copyId)
      if (!before) return false
      patchShelf((next) => next.delete(copyId))
      try {
        await r.b.removeCopy(copyId)
        setError(null)
        return true
      } catch (e) {
        patchShelf((next) => next.set(copyId, before))
        setError(messageOf(e))
        return false
      }
    },
    [ready, patchShelf],
  )

  const setOwned = useCallback(
    async (gameId: string, condition: Condition | null) => {
      const cur = collectionRef.current
      if (cur.status !== 'ready') return
      const copies = copiesIn(cur.data, gameId)
      if (condition) {
        const first = copies[0]
        if (!first) {
          await addCopy(gameId, condition)
          return
        }
        if (!first.id) {
          setError(COPIES_MIGRATION)
          return
        }
        await updateCopy(first.id, { condition })
        return
      }
      if (copies.length === 0) return
      if (!supported(cur)) {
        setError(COPIES_MIGRATION)
        return
      }
      await Promise.all(copies.map((c) => removeCopy(c.id!)))
    },
    [addCopy, updateCopy, removeCopy],
  )

  const setPaid = useCallback(
    async (copyId: string, cents: number | null) => {
      await updateCopy(copyId, { paid_cents: cents })
    },
    [updateCopy],
  )

  // Stable, so the windows' mount effects do not re-run on every provider render.
  const dismissAdd = useCallback(() => setPendingAdd(null), [])
  const openInfo = useCallback((id: string, opts?: { sell?: boolean }) => setInfoCopy({ id, sell: opts?.sell ?? false }), [])
  const closeInfo = useCallback(() => setInfoCopy(null), [])

  // The sharing choices are read when the window opens, not on sign-in: most
  // visits never open it.
  const openSharing = useCallback(() => {
    setSharingOpen(true)
    setProfile({ status: 'loading' })
    void (async () => {
      try {
        const b = await ensure()
        setProfile({ status: 'ready', data: await b.getProfile() })
      } catch (e) {
        setProfile({ status: 'error', error: messageOf(e) })
      }
    })()
  }, [ensure])
  const closeSharing = useCallback(() => setSharingOpen(false), [])

  // Scanning adds copies, so it is for a signed-in shelf; anyone else is
  // asked to sign in first, the way every other add control does.
  const statusRef = useRef(status)
  statusRef.current = status
  const openScan = useCallback(() => {
    if (statusRef.current === 'signed-in') {
      setScanOpen(true)
      return
    }
    void ensure().catch(() => {})
    setSignInOpen(true)
  }, [ensure])
  const closeScan = useCallback(() => setScanOpen(false), [])

  // A store from before 0006 has no pairings to give; the scanner then
  // knows only the catalog's barcodes, which is no reason to say anything.
  const barcodePairs = useCallback(async (): Promise<BarcodePair[]> => {
    try {
      const b = await ensure()
      return await b.listBarcodePairs()
    } catch {
      return []
    }
  }, [ensure])
  // A code asked twice (a burst from a reader, a box scanned again) costs
  // one lookup of the day's allowance: an answer is kept for the person who
  // asked, and a lookup in flight is joined. A code the database did not know
  // is asked again next time, since the scheduled job may have placed it
  // since, and a failure is never kept.
  const lookupBarcode = useCallback(
    (code: string): Promise<CodeRow | null> => {
      if (statusRef.current !== 'signed-in') return Promise.reject(new LookupRefused('signed-out'))
      const answers = codeAnswers.current
      const known = answers.get(code)
      if (known) return known
      const asked = ensure().then((b) => b.lookupBarcode(code))
      answers.set(code, asked)
      asked.then(
        (row) => {
          if (!row) answers.delete(code)
        },
        () => answers.delete(code),
      )
      return asked
    },
    [ensure],
  )
  const requestLookup = useCallback(
    async (code: string): Promise<boolean> => {
      if (statusRef.current !== 'signed-in') return false
      try {
        const b = await ensure()
        await b.requestLookup(code)
        return true
      } catch {
        return false
      }
    },
    [ensure],
  )
  const saveBarcodePair = useCallback(
    async (code: string, gameId: string) => {
      try {
        const b = await ensure()
        await b.saveBarcodePair(code, gameId)
      } catch (e) {
        // The copy itself landed; only the pairing is missing, and the strip says so.
        setError(`the barcode pairing (${messageOf(e)})`)
      }
    },
    [ensure],
  )
  const saveProfile = useCallback(
    async (p: Profile) => {
      const b = await ensure()
      await b.saveProfile(p)
      setProfile({ status: 'ready', data: p })
    },
    [ensure],
  )

  const value = useMemo<Account>(() => {
    const copiesOf = (gameId: string) => (collection.status === 'ready' ? copiesIn(collection.data, gameId) : [])
    return {
      status,
      user,
      signInOpen,
      openSignIn: () => {
        // The first click is when an anonymous visitor's SDK download starts.
        void ensure().catch(() => {})
        setSignInOpen(true)
      },
      closeSignIn: () => {
        setSignInOpen(false)
        setSignInError(null)
      },
      signInWithGoogle,
      signInWithEmail,
      signOut,
      deleteAccount,
      saved,
      isSaved: (id) => saved.status === 'ready' && saved.data.has(id),
      toggleSaved,
      targetSupported: saved.status === 'ready' && [...saved.data.values()].every((s) => s.target_cents !== undefined),
      setTarget,
      collection,
      copiesSupported: supported(collection),
      copiesOf,
      owned: (gameId) => copiesOf(gameId)[0],
      setOwned,
      addCopy,
      addCopies,
      updateCopy,
      removeCopy,
      setPaid,
      pendingAdd,
      dismissAdd,
      infoCopy,
      openInfo,
      closeInfo,
      profile,
      saveProfile,
      sharingOpen,
      openSharing,
      closeSharing,
      scanOpen,
      openScan,
      closeScan,
      barcodePairs,
      saveBarcodePair,
      lookupBarcode,
      requestLookup,
      offline,
      error,
      signInError,
      hunter,
      listHunt,
      watchHunt,
    }
  }, [
    status,
    user,
    signInOpen,
    ensure,
    signInWithGoogle,
    signInWithEmail,
    signOut,
    deleteAccount,
    saved,
    toggleSaved,
    setTarget,
    collection,
    setOwned,
    addCopy,
    addCopies,
    updateCopy,
    removeCopy,
    setPaid,
    pendingAdd,
    dismissAdd,
    infoCopy,
    openInfo,
    closeInfo,
    profile,
    saveProfile,
    sharingOpen,
    openSharing,
    closeSharing,
    scanOpen,
    openScan,
    closeScan,
    barcodePairs,
    saveBarcodePair,
    lookupBarcode,
    requestLookup,
    offline,
    error,
    signInError,
    hunter,
    listHunt,
    watchHunt,
  ])

  return <AccountContext.Provider value={value}>{children}</AccountContext.Provider>
}
