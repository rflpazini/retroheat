import { useCallback, useEffect, useEffectEvent, useMemo, useRef, useState } from 'react'
import { ScanBarcode, Flashlight } from 'lucide-react'
import { useAccount } from '@/lib/account'
import { formatBarcode, normalizeBarcode, type BarcodeHit } from '@/lib/barcode'
import { copyFacts, findBarcode, nameHit, ownRegion, useGameSource, useGamesMatching, type KnownGame, type Lookup } from '@/lib/library'
import { dollarSign } from '@/lib/currency'
import { useWedge } from '@/lib/wedge'
import { useJson } from '@/lib/data'
import { today } from '@/lib/day'
import { takeReturnFocus } from '@/lib/focus'
import { conditionColor, moneyExact, parseMoney } from '@/lib/format'
import { usePriceIndex } from '@/lib/prices'
import { browserScanDeps, beep, cameraProblem, stopStream, torchOf, type Detector, type ScanDeps } from '@/lib/scanner'
import { MAX_PAID_CENTS, type CollectionItem } from '@/lib/shelf'
import {
  CONDITIONS,
  CONDITION_LABELS,
  EDITION_LABELS,
  platformShort,
  type CatalogFile,
  type Condition,
  type Edition,
  type GameDetail,
} from '@/lib/types'
import { defaultRing, macButton, macField } from '@/components/mac'
import { GameAbout } from '@/components/GameAbout'

const toggle = (active: boolean) =>
  `press border-2 border-[var(--border)] px-3 py-1 text-xs font-semibold ${
    active ? 'bevel-in bg-[var(--accent)] text-[var(--accent-foreground)]' : 'bevel bg-[var(--secondary)]'
  }`

/** How many looks without the code it just handled before the same box may be read again. */
const AWAY_FRAMES = 3

/** A game to confirm; paired when the person picked it for a code the catalog did not know, or corrected it. */
type Found = { kind: 'found'; code: string | null; hit: BarcodeHit; game: KnownGame; paired: boolean }

/** A code read and on its way to a name: its file is being fetched. */
type Looking = { kind: 'looking'; code: string }

/** A code to pair by hand; at the day's lookup limit, one nobody could look up. */
type Unpaired = { kind: 'unknown'; code: string; limit?: boolean }
type Phase = { kind: 'scanning' } | { kind: 'typing' } | Looking | Unpaired | Found

type Camera = { kind: 'starting' } | { kind: 'live' } | { kind: 'problem'; text: string }

interface Added {
  key: string
  /** Absent on a store from before copies had ids (0004): the copy landed, but cannot be undone from here. */
  copyId?: string
  title: string
  condition: Condition
  edition: Edition | null
}

/** What a scan does on the shelf: puts a copy on it, or takes one off. */
type Mode = 'add' | 'out'

/** A copy the store has named, so a sale or a removal can address it. */
type ShelfCopy = CollectionItem & { id: string }

interface TakenOut {
  key: string
  copyId: string
  title: string
  condition: Condition
  /** What it sold for, null when no price was given; null as a whole when it was removed without a sale. */
  sale: { cents: number | null } | null
}

/** A box sent to the counter, named once its lookup answers. */
interface Counted {
  key: string
  code: string
  state: 'looking' | 'found' | Exclude<Lookup['kind'], 'hit'>
  title: string | null
  /** Named by the library and priced by nobody yet. */
  library?: boolean
}

const NO_PRICE_YET = 'No price yet: pricing starts with the next weekly check once it is on a shelf.'

/** Why a box could not be named, when nobody could say whether it is known. */
const UNANSWERED = {
  failed: 'The barcode lookup could not be reached, so this box cannot be matched yet. Scan it again when you have a signal.',
  'signed-out': 'Your session has run out, so this box cannot be looked up. Sign in again to go on scanning.',
} as const

/**
 * The scanner: point the phone at the barcode on the back of a box, confirm
 * the game it found, and the copy is on the shelf; the camera then waits for
 * the next box, so a whole shelf goes in one sitting. A barcode the catalog
 * does not know is paired by hand, once, and remembered. Built like the other
 * account windows, a System 7 movable modal, because it opens from a menu.
 *
 * Switched to Take Out, a scan finds the copies of that game on the shelf
 * instead, and the one leaving is recorded as sold (the default, since a
 * sale is worth keeping) or, if asked twice, removed without a record. The
 * camera, a photo, a typed number and a reader all reach either mode.
 *
 * Given onCode, it scans to the Price check counter instead: every box it
 * reads goes to onCode and the camera stays on for the next one, with no
 * step to confirm and nothing written to the shelf. It works signed out.
 */
export function ScanDialog({
  onClose,
  onCode,
  deps = browserScanDeps,
}: {
  onClose: () => void
  onCode?: (code: string) => void
  deps?: ScanDeps
}) {
  const account = useAccount()
  const { requestLookup } = account
  const library = useGameSource()
  // Read when a lookup starts: the person the window was opened for, signed in or not by then.
  const accountRef = useRef(account)
  accountRef.current = account
  const catalog = useJson<CatalogFile>('catalog.json')
  const { index: prices } = usePriceIndex()

  const [phase, setPhase] = useState<Phase>({ kind: 'scanning' })
  const [camera, setCamera] = useState<Camera>({ kind: 'starting' })
  const [detector, setDetector] = useState<Detector | 'failed' | null>(null)
  const [pairs, setPairs] = useState<Map<string, string> | null>(null)
  const [added, setAdded] = useState<Added[]>([])
  const [notice, setNotice] = useState<string | null>(null)
  const [torch, setTorch] = useState<{ set: (on: boolean) => Promise<void>; on: boolean } | null>(null)
  const [hidden, setHidden] = useState(() => typeof document !== 'undefined' && document.visibilityState === 'hidden')
  const [undoing, setUndoing] = useState<Set<string>>(() => new Set())
  const [counted, setCounted] = useState<Counted[]>([])
  // Every opening starts on Add; the choice is shown only while the camera is up.
  const [mode, setMode] = useState<Mode>('add')
  const [takenOut, setTakenOut] = useState<TakenOut[]>([])

  const windowRef = useRef<HTMLDivElement>(null)
  const videoRef = useRef<HTMLVideoElement>(null)
  const streamRef = useRef<MediaStream | null>(null)
  const doneRef = useRef<HTMLButtonElement>(null)
  const photoRef = useRef<HTMLInputElement>(null)
  const restoreRef = useRef<Element | null>(null)
  // The last code handled stays ignored until the box has left the frame,
  // or the same box would be read again the moment the camera resumes.
  const handled = useRef<{ code: string; away: number } | null>(null)
  // The step on screen now, for a write or a lookup that comes back after the person moved on.
  const phaseRef = useRef<Phase>(phase)
  phaseRef.current = phase
  // Read when a lookup starts; a pairing that arrived late counts.
  const pairsRef = useRef(pairs)
  pairsRef.current = pairs
  const countSeq = useRef(0)

  const games = useMemo(() => (catalog.status === 'ready' ? catalog.data.games : []), [catalog])
  const byId = useMemo(() => new Map(games.map((g) => [g.id, g])), [games])
  // The codes themselves are fetched a file at a time as boxes are read, so
  // only the catalog and the pairings are waited for.
  const settled = catalog.status !== 'loading' && pairs !== null

  // Once per opening. A slow store must not hold the camera up: after a few
  // seconds scanning starts on the catalog alone, and the pairings join when
  // they come, with any made since the window opened winning over them.
  useEffect(() => {
    let live = true
    const timer = setTimeout(() => live && setPairs((p) => p ?? new Map()), deps.pairsTimeout)
    void account.barcodePairs().then((list) => {
      if (!live) return
      clearTimeout(timer)
      setPairs((p) => {
        const merged = new Map(list.map((x) => [x.code, x.game_id]))
        for (const [code, id] of p ?? []) merged.set(code, id)
        return merged
      })
    })
    return () => {
      live = false
      clearTimeout(timer)
    }
  }, [])

  useEffect(() => {
    let live = true
    deps.loadDetector().then(
      (d) => live && setDetector(d),
      () => live && setDetector('failed'),
    )
    return () => {
      live = false
    }
  }, [deps])

  // The camera runs while the window is open and the page is in view; a
  // phone locked or switched away lets it go, and it comes back on return.
  useEffect(() => {
    const onVisibility = () => setHidden(document.visibilityState === 'hidden')
    document.addEventListener('visibilitychange', onVisibility)
    return () => document.removeEventListener('visibilitychange', onVisibility)
  }, [])

  useEffect(() => {
    if (hidden) return
    let live = true
    setCamera({ kind: 'starting' })
    deps.openCamera().then(
      (stream) => {
        if (!live) {
          stopStream(stream)
          return
        }
        streamRef.current = stream
        const video = videoRef.current
        if (video) {
          video.srcObject = stream
          try {
            void Promise.resolve(video.play()).catch(() => {})
          } catch {
            // A browser that plays on its own (autoplay) needs no nudge.
          }
        }
        const set = torchOf(stream)
        setTorch(set ? { set, on: false } : null)
        setCamera({ kind: 'live' })
      },
      (e: unknown) => live && setCamera({ kind: 'problem', text: cameraProblem(e) }),
    )
    return () => {
      live = false
      stopStream(streamRef.current)
      streamRef.current = null
      setTorch(null)
    }
  }, [deps, hidden])

  useEffect(() => {
    restoreRef.current = takeReturnFocus() ?? document.activeElement
    const frame = requestAnimationFrame(() => doneRef.current?.focus())
    return () => {
      cancelAnimationFrame(frame)
      if (restoreRef.current instanceof HTMLElement && restoreRef.current.isConnected) restoreRef.current.focus()
    }
  }, [])

  // A code becomes a step, or, when nobody could say what it is, a notice
  // and no step: a known box offered for pairing by hand because the lookup
  // was out of reach would be paired wrong. At the day's lookup limit the
  // person may still pair it, since a pairing is their own record and asks
  // nobody; it is not queued, as nobody knows it is unknown. The step is "looking" until the
  // lookup answers; an answer for a step the person has left is dropped.
  // Says whether it moved on, which stops the camera's loop.
  const resolve = useCallback(
    (code: string): boolean => {
      handled.current = { code, away: 0 }
      const find = () => {
        const { status, lookupBarcode } = accountRef.current
        return findBarcode(code, pairsRef.current ?? new Map(), status === 'signed-in' ? lookupBarcode : null)
      }
      if (onCode) {
        // The counter prices it and asks about it; this only shows it went.
        onCode(code)
        const key = `${code}-${++countSeq.current}`
        setCounted((list) => [{ key, code, state: 'looking', title: null }, ...list])
        void (async () => {
          const found = await find()
          const game = found.kind === 'hit' ? await nameHit(found.hit, byId, library) : null
          const named: Partial<Counted> = game ? { state: 'found', title: game.title, library: game.library } : { state: found.kind === 'hit' ? 'unknown' : found.kind }
          setCounted((list) => list.map((c) => (c.key === key ? { ...c, ...named } : c)))
        })()
        return false
      }
      if (byId.size === 0) {
        setNotice('The game list did not load, so this box cannot be matched yet. Reload when you have a signal.')
        return false
      }
      setNotice(null)
      const step: Looking = { kind: 'looking', code }
      setPhase(step)
      // At once, not at the next render: an answer already known arrives before then.
      phaseRef.current = step
      void (async () => {
        const found = await find()
        const game = found.kind === 'hit' ? await nameHit(found.hit, byId, library) : null
        if (phaseRef.current !== step) return
        if (found.kind === 'limit') {
          setPhase({ kind: 'unknown', code, limit: true })
          return
        }
        if (found.kind === 'failed' || found.kind === 'signed-out') {
          setNotice(UNANSWERED[found.kind])
          setPhase({ kind: 'scanning' })
          return
        }
        setPhase(found.kind === 'hit' && game ? { kind: 'found', code, hit: found.hit, game, paired: false } : { kind: 'unknown', code })
        // An unknown box is queued for the scheduled lookup, so it scans by itself next time for anyone signed in.
        if (found.kind === 'unknown') void requestLookup(code)
      })()
      return true
    },
    [byId, requestLookup, onCode, library],
  )
  // A barcode reader in keyboard mode works while the camera is open too.
  useWedge(
    useCallback((code: string) => void resolve(code), [resolve]),
    true,
  )
  // The loop reads through this, so new pairings or a late index do not
  // restart it and lose a read halfway through its confirmation.
  const onRead = useEffectEvent((code: string) => resolve(code))

  // The look loop: one frame every interval while scanning. A code counts
  // once two looks in a row agree, which is how a smudge is told from a read.
  const reader = detector === 'failed' ? null : detector
  const scanning = phase.kind === 'scanning' && camera.kind === 'live' && reader !== null && settled
  // Keyed on the scanning step itself, not only on whether there is one: a
  // lookup that answers before the "looking" step was ever drawn leaves a new
  // scanning step behind, and the loop, which stopped on the read, must start again.
  const scanStep = scanning ? phase : null
  useEffect(() => {
    if (!scanStep || !reader) return
    let live = true
    let timer: ReturnType<typeof setTimeout>
    let previous: string | null = null
    const look = async () => {
      const video = videoRef.current
      let code: string | null = null
      if (video) {
        try {
          for (const d of await reader.detect(video)) {
            code = normalizeBarcode(d.rawValue, d.format)
            if (code) break
          }
        } catch {
          // A frame the detector cannot read yet (the video still starting) is just a miss.
        }
      }
      if (!live) return
      const last = handled.current
      if (last && code !== last.code) {
        last.away++
        if (last.away >= AWAY_FRAMES) handled.current = null
      }
      if (code && code !== handled.current?.code) {
        if (code === previous) {
          beep()
          if (onRead(code)) return
        }
        previous = code
      } else {
        previous = null
      }
      timer = setTimeout(look, deps.interval)
    }
    timer = setTimeout(look, deps.interval)
    return () => {
      live = false
      clearTimeout(timer)
    }
  }, [scanStep, reader, deps.interval])

  const backToScanning = useCallback(() => {
    setPhase({ kind: 'scanning' })
    requestAnimationFrame(() => doneRef.current?.focus())
  }, [])

  // Escape is Cancel: out of a step back to the camera, out of the camera, closed.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      if (phase.kind === 'scanning') onClose()
      else backToScanning()
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [phase.kind, onClose, backToScanning])

  async function readPhoto(file: File) {
    setNotice(null)
    if (!reader) {
      setNotice(
        detector === 'failed'
          ? 'The barcode reader did not load, so photos cannot be read either. Type the number under the bars.'
          : 'The barcode reader is still loading; try the photo again in a moment.',
      )
      return
    }
    try {
      const image = await deps.imageOf(file)
      for (const d of await reader.detect(image)) {
        const code = normalizeBarcode(d.rawValue, d.format)
        if (code) {
          // A refusal leaves its own notice.
          resolve(code)
          return
        }
      }
    } catch {
      // Unreadable files read as no barcode.
    }
    setNotice('No barcode was found in that photo. Take it closer, with the bars level and in focus.')
  }

  async function add(step: Found, condition: Condition, paid: number | null) {
    const { game, hit, code } = step
    // A box of another release than the game's own is a copy of that release:
    // the database says which, or a JAN does by itself.
    const { region, serial } = copyFacts(code, hit.box, ownRegion(game))
    const row = await account.addCopy(game.id, condition, {
      paid_cents: paid,
      edition: hit.variant,
      barcode: code,
      region,
      serial,
      quiet: true,
    })
    if (!row) {
      setNotice(`${game.title} was not added; the status strip says why.`)
      return
    }
    const key = row.id ?? `added-${game.id}-${row.added_at}`
    setAdded((list) => [{ key, copyId: row.id, title: game.title, condition, edition: hit.variant }, ...list])
    landed(step)
  }

  // A write for this box went through: a code paired by hand is remembered,
  // and the camera comes back for the next box.
  function landed(step: Found) {
    const { game, code } = step
    if (step.paired && code) setPairs((p) => new Map(p).set(code, game.id))
    // Back to the camera only from the step this write began on: a person who
    // went on to the next box while the write was on its way keeps that box.
    // Focus goes to the window, not Done, so a second Return closes nothing
    // and a reader's next scan is heard.
    if (phaseRef.current === step) {
      setPhase((p) => (p === step ? { kind: 'scanning' } : p))
      requestAnimationFrame(() => windowRef.current?.focus())
    }
    // The pairing needs no wait; a failure says so on the status strip.
    if (step.paired && code) void account.saveBarcodePair(code, game.id)
  }

  // A sale goes through the same write as Get Info's Sold box: the copy
  // keeps everything it had and gains what it sold for and the day.
  async function sell(step: Found, copy: ShelfCopy, cents: number | null) {
    const sold = await account.updateCopy(copy.id, { sold_cents: cents, sold_on: today() })
    if (!sold) {
      setNotice(`${step.game.title} was not marked sold; the status strip says why.`)
      return
    }
    setTakenOut((list) => [
      { key: copy.id, copyId: copy.id, title: step.game.title, condition: copy.condition, sale: { cents } },
      ...list,
    ])
    landed(step)
  }

  async function takeOff(step: Found, copy: ShelfCopy) {
    const removed = await account.removeCopy(copy.id)
    if (!removed) {
      setNotice(`${step.game.title} was not taken off the shelf; the status strip says why.`)
      return
    }
    setTakenOut((list) => [{ key: copy.id, copyId: copy.id, title: step.game.title, condition: copy.condition, sale: null }, ...list])
    landed(step)
  }

  // A sale is put back by forgetting it; the row leaves once the store agrees.
  async function unsell(item: TakenOut) {
    const { copyId } = item
    setUndoing((s) => new Set(s).add(copyId))
    const restored = await account.updateCopy(copyId, { sold_cents: null, sold_on: null })
    setUndoing((s) => {
      const next = new Set(s)
      next.delete(copyId)
      return next
    })
    if (restored) setTakenOut((list) => list.filter((t) => t.key !== item.key))
    else setNotice(`The sale of ${item.title} was not undone; the status strip says why.`)
  }

  // The row leaves the list only once the copy has left the shelf.
  async function undo(item: Added) {
    const copyId = item.copyId
    if (!copyId) return
    setUndoing((s) => new Set(s).add(copyId))
    const removed = await account.removeCopy(copyId)
    setUndoing((s) => {
      const next = new Set(s)
      next.delete(copyId)
      return next
    })
    if (removed) setAdded((list) => list.filter((a) => a.key !== item.key))
    else setNotice(`${item.title} was not taken off the shelf; the status strip says why.`)
  }

  const status =
    detector === 'failed'
      ? 'The barcode reader did not load. Type the number under the bars instead.'
      : camera.kind === 'problem'
        ? camera.text
        : camera.kind === 'starting' || !reader || !settled
          ? 'Starting the camera…'
          : mode === 'out'
            ? 'Point the camera at the barcode of the box leaving the shelf.'
            : 'Point the camera at the barcode on the back of the case.'

  return (
    <div className="fixed inset-0 z-[90] flex items-start justify-center overflow-y-auto p-3 pt-10 sm:p-4 sm:pt-16">
      <div className="fixed inset-0 bg-black/30" onClick={onClose} aria-hidden />
      <div
        ref={windowRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby="scan-title"
        tabIndex={-1}
        className="window animate-window relative w-full max-w-md outline-none"
      >
        <div className="window-title flex items-center justify-center px-2 py-1">
          <span id="scan-title" className="window-title-text pixel flex items-center gap-1.5 truncate text-[0.5rem] uppercase">
            <ScanBarcode className="size-3 shrink-0" aria-hidden />
            {onCode ? 'Scan to the Counter' : 'Scan Barcode'}
          </span>
        </div>

        <div className="space-y-3 p-4">
          {/* The video stays mounted while a step is up, so the camera resumes at once. */}
          <div className={phase.kind === 'scanning' ? 'space-y-3' : 'hidden'}>
            {/* The counter never writes to the shelf, so it has nothing to switch. */}
            {!onCode && (
              <div className="flex" role="group" aria-label="What a scan does">
                <button type="button" aria-pressed={mode === 'add'} className={toggle(mode === 'add')} onClick={() => setMode('add')}>
                  Add
                </button>
                <button type="button" aria-pressed={mode === 'out'} className={toggle(mode === 'out')} onClick={() => setMode('out')}>
                  Take Out
                </button>
              </div>
            )}
            <div className="bevel-in relative aspect-[4/3] w-full overflow-hidden border-2 border-[var(--border)] bg-black">
              <video ref={videoRef} className="size-full object-cover" muted playsInline autoPlay aria-label="Camera" />
              {camera.kind === 'live' && (
                <div className="pointer-events-none absolute inset-[12%_8%]" aria-hidden>
                  <span className="absolute top-0 left-0 size-5 border-t-2 border-l-2 border-white" />
                  <span className="absolute top-0 right-0 size-5 border-t-2 border-r-2 border-white" />
                  <span className="absolute bottom-0 left-0 size-5 border-b-2 border-l-2 border-white" />
                  <span className="absolute right-0 bottom-0 size-5 border-r-2 border-b-2 border-white" />
                  <span className="absolute inset-x-2 top-1/2 h-0.5 bg-[var(--destructive)]" />
                </div>
              )}
              {camera.kind !== 'live' && (
                <div className="absolute inset-0 flex items-center justify-center p-4">
                  <ScanBarcode className="size-10 text-white/60" aria-hidden />
                </div>
              )}
            </div>
            <p className="text-xs" role="status">
              {status}
            </p>
          </div>

          {notice && (
            <p role="alert" className="text-xs font-semibold text-[var(--destructive)]">
              {notice}
            </p>
          )}

          {phase.kind === 'found' && mode === 'out' && (
            <TakeOut
              key={`${phase.code}:${phase.game.id}`}
              game={phase.game}
              hit={phase.hit}
              code={phase.code}
              copies={account.copiesOf(phase.game.id).filter((c): c is ShelfCopy => c.id != null)}
              onSell={(copy, cents) => sell(phase, copy, cents)}
              onRemove={(copy) => takeOff(phase, copy)}
              onSkip={backToScanning}
              onWrongGame={phase.code ? () => setPhase({ kind: 'unknown', code: phase.code! }) : undefined}
              onScan={(code) => void resolve(code)}
            />
          )}

          {phase.kind === 'found' && mode === 'add' && (
            <Confirm
              key={`${phase.code}:${phase.game.id}`}
              game={phase.game}
              hit={phase.hit}
              code={phase.code}
              held={account.copiesOf(phase.game.id).map((c) => c.condition)}
              asking={(c) => prices.get(phase.game.id)?.prices[c] ?? null}
              onAdd={(condition, paid) => add(phase, condition, paid)}
              onSkip={backToScanning}
              onWrongGame={phase.code ? () => setPhase({ kind: 'unknown', code: phase.code! }) : undefined}
            />
          )}

          {phase.kind === 'unknown' && (
            <Pair
              code={phase.code}
              limit={phase.limit}
              games={games}
              onPick={(game) => setPhase({ kind: 'found', code: phase.code, hit: { id: game.id, variant: null }, game, paired: true })}
              onSkip={backToScanning}
            />
          )}

          {phase.kind === 'typing' && <TypeNumber onCode={(code) => void resolve(code)} onCancel={backToScanning} />}

          {phase.kind === 'looking' && (
            <div className="space-y-3">
              <p className="text-xs" role="status">
                Looking up <span className="tabular font-semibold">{formatBarcode(phase.code)}</span>…
              </p>
              <div className="flex justify-end">
                <button type="button" className={macButton} onClick={backToScanning}>
                  Cancel
                </button>
              </div>
            </div>
          )}

          {phase.kind === 'scanning' && (
            <div className="flex flex-wrap items-center justify-end gap-3 pt-1">
              {torch && (
                <button
                  type="button"
                  className={`${macButton} mr-auto inline-flex items-center gap-1.5`}
                  aria-pressed={torch.on}
                  onClick={() => {
                    const on = !torch.on
                    void torch.set(on).then(
                      () => setTorch({ ...torch, on }),
                      () => {},
                    )
                  }}
                >
                  <Flashlight className="size-3.5" aria-hidden />
                  Light
                </button>
              )}
              {/* Not before the lists a code is matched against are in, or a known box could be offered for pairing.
                  On the counter, the field to type in is right behind this window. */}
              {!onCode && (
                <button type="button" className={macButton} disabled={!settled} onClick={() => setPhase({ kind: 'typing' })}>
                  Type Number…
                </button>
              )}
              <button type="button" className={macButton} disabled={!settled} onClick={() => photoRef.current?.click()}>
                Choose Photo…
              </button>
              <input
                ref={photoRef}
                type="file"
                accept="image/*"
                capture="environment"
                className="hidden"
                aria-label="Photo of a barcode"
                onChange={(e) => {
                  const file = e.target.files?.[0]
                  e.target.value = ''
                  if (file) void readPhoto(file)
                }}
              />
              <span className={defaultRing}>
                <button ref={doneRef} type="button" className={macButton} onClick={onClose}>
                  Done
                </button>
              </span>
            </div>
          )}

          {counted.length > 0 && (
            <div className="border-t-2 border-dotted border-[var(--input)] pt-3">
              <p className="eyebrow mb-1.5">Scanned this session · {counted.length}</p>
              <ul className="divide-y divide-dotted divide-[var(--input)]" aria-label="Scanned this session">
                {counted.map((c) => (
                  <li key={c.key} className="py-1.5 text-xs">
                    {c.title ? (
                      <>
                        <span className="font-semibold">{c.title}</span>
                        {c.library && <span className="eyebrow ml-2">no price yet</span>}
                      </>
                    ) : (
                      <>
                        <span className="tabular font-semibold">{formatBarcode(c.code)}</span>
                        <span className="eyebrow ml-2">
                          {c.state === 'looking'
                            ? 'looking up…'
                            : c.state === 'failed'
                              ? 'could not be looked up · pick the game on the counter'
                              : c.state === 'signed-out'
                                ? 'sign in to identify it · or pick the game on the counter'
                                : c.state === 'limit'
                                  ? 'lookups are used up for today · pick the game on the counter'
                                  : 'not in the catalog yet · pick the game on the counter'}
                        </span>
                      </>
                    )}
                  </li>
                ))}
              </ul>
            </div>
          )}

          {added.length > 0 && (
            <div className="border-t-2 border-dotted border-[var(--input)] pt-3">
              <p className="eyebrow mb-1.5">Added this session · {added.length}</p>
              <ul className="divide-y divide-dotted divide-[var(--input)]" aria-label="Added this session">
                {added.map((a) => (
                  <li key={a.key} className="flex items-center justify-between gap-3 py-1.5 text-xs">
                    <span className="min-w-0">
                      <span className="font-semibold">{a.title}</span>
                      <span className="eyebrow ml-2">
                        {CONDITION_LABELS[a.condition]}
                        {a.edition && ` · ${EDITION_LABELS[a.edition]}`}
                      </span>
                    </span>
                    {a.copyId && (
                      <button
                        type="button"
                        className={macButton}
                        disabled={undoing.has(a.copyId)}
                        onClick={() => void undo(a)}
                        aria-label={`Undo ${a.title}`}
                      >
                        Undo
                      </button>
                    )}
                  </li>
                ))}
              </ul>
            </div>
          )}

          {takenOut.length > 0 && (
            <div className="border-t-2 border-dotted border-[var(--input)] pt-3">
              <p className="eyebrow mb-1.5">Taken out this session · {takenOut.length}</p>
              <ul className="divide-y divide-dotted divide-[var(--input)]" aria-label="Taken out this session">
                {takenOut.map((t) => (
                  <li key={t.key} className="flex items-center justify-between gap-3 py-1.5 text-xs">
                    <span className="min-w-0">
                      <span className="font-semibold">{t.title}</span>
                      <span className="eyebrow ml-2">
                        {CONDITION_LABELS[t.condition]} ·{' '}
                        {t.sale === null ? 'removed' : t.sale.cents === null ? 'sold' : `sold for ${moneyExact(t.sale.cents)}`}
                      </span>
                    </span>
                    {/* A removal keeps nothing to put back; a sale is undone by forgetting it. */}
                    {t.sale && (
                      <button
                        type="button"
                        className={macButton}
                        disabled={undoing.has(t.copyId)}
                        onClick={() => void unsell(t)}
                        aria-label={`Undo sale of ${t.title}`}
                      >
                        Undo
                      </button>
                    )}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}

/** A price typed in dollars: its cents, null for an empty field, or what is wrong with it in the site's words. */
function readPrice(text: string, what: string): { cents: number | null } | { problem: string } {
  if (!text.trim()) return { cents: null }
  const cents = parseMoney(text)
  if (cents === null) return { problem: `Type ${what} like 12.50, or leave it empty.` }
  if (cents > MAX_PAID_CENTS) return { problem: `That is more than the shelf can record (${moneyExact(MAX_PAID_CENTS)}).` }
  return { cents }
}

/**
 * The box in hand: its cover, its name and printing, and the year, publisher
 * and genre that tell one game from another of the same name. What a step
 * asks goes beside it as children.
 */
function BoxHeading({
  game,
  hit,
  code,
  note,
  children,
}: {
  game: KnownGame
  hit: BarcodeHit
  code: string | null
  note?: React.ReactNode
  children?: React.ReactNode
}) {
  const facts = [game.info?.year, game.info?.publisher, game.info?.genre].filter(Boolean).join(' · ')
  return (
    <div className="flex gap-4">
      <span className="bevel flex h-20 w-16 shrink-0 items-center justify-center overflow-hidden border-2 border-[var(--border)] bg-[var(--secondary)]">
        {game.info?.cover_url ? (
          <img src={game.info.cover_url} alt="" className="size-full object-cover" loading="lazy" />
        ) : (
          <ScanBarcode className="size-6" aria-hidden />
        )}
      </span>
      <div className="min-w-0 flex-1 space-y-3">
        <div>
          <p className="pixel text-[0.6rem] leading-relaxed">{game.title}</p>
          <p className="eyebrow mt-1">
            {platformShort(game.platform)}
            {hit.variant && ` · ${EDITION_LABELS[hit.variant]}`}
            {hit.box?.region && ` · ${hit.box.region}`}
            {hit.box?.serial && ` · ${hit.box.serial}`}
            {code && ` · ${formatBarcode(code)}`}
          </p>
          {facts && <p className="mt-1 text-[0.65rem] text-[var(--muted-foreground)]">{facts}</p>}
          {note}
        </div>
        {children}
      </div>
    </div>
  )
}

/** The game a code belongs to, and the two questions a copy needs: what shape it is in, and what it cost. */
function Confirm({
  game,
  hit,
  code,
  held,
  asking,
  onAdd,
  onSkip,
  onWrongGame,
}: {
  game: KnownGame
  hit: BarcodeHit
  code: string | null
  held: Condition[]
  asking: (c: Condition) => number | null
  onAdd: (condition: Condition, paid: number | null) => Promise<void>
  onSkip: () => void
  onWrongGame?: () => void
}) {
  // A box in hand is most often complete; a sealed one or a bare cart is one tap away.
  const [condition, setCondition] = useState<Condition>('cib')
  const [paid, setPaid] = useState('')
  const [problem, setProblem] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  // Set before the first await, so a second Return or click in the same
  // moment finds the write already under way and adds nothing.
  const pending = useRef(false)
  const addRef = useRef<HTMLButtonElement>(null)
  // The about is in the game's own file, not the catalog: it comes when it
  // comes, and a box offline or without one adds just the same. A library
  // game has no file of its own.
  const detail = useJson<GameDetail>(game.library ? null : `games/${game.id}.json`)

  useEffect(() => {
    const frame = requestAnimationFrame(() => addRef.current?.focus())
    return () => cancelAnimationFrame(frame)
  }, [])

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    if (pending.current) return
    const read = readPrice(paid, 'a price')
    if ('problem' in read) {
      setProblem(read.problem)
      return
    }
    pending.current = true
    setBusy(true)
    try {
      await onAdd(condition, read.cents)
    } finally {
      pending.current = false
      setBusy(false)
    }
  }

  const price = asking(condition)
  const count = held.length
  return (
    <form onSubmit={submit} className="space-y-3" aria-label={`Add ${game.title}`}>
      <BoxHeading
        game={game}
        hit={hit}
        code={code}
        note={
          count > 0 && (
            <p className="mt-1 text-xs">
              Already on your shelf: {count} {count === 1 ? 'copy' : 'copies'} (
              {[...new Set(held)].map((c) => CONDITION_LABELS[c]).join(', ')})
            </p>
          )
        }
      >
        <div className="flex" role="group" aria-label="Condition">
          {CONDITIONS.map((c) => (
            <button
              key={c}
              type="button"
              aria-pressed={condition === c}
              className={toggle(condition === c)}
              onClick={() => setCondition(c)}
            >
              {CONDITION_LABELS[c]}
            </button>
          ))}
        </div>

        <div className="flex flex-wrap items-end gap-x-4 gap-y-2">
          <label className="block">
            <span className="eyebrow mb-1 block">Paid</span>
            <span className="flex items-center gap-1.5">
              <span className="text-sm text-[var(--muted-foreground)]" aria-hidden>
                {dollarSign()}
              </span>
              <input
                type="text"
                inputMode="decimal"
                value={paid}
                onChange={(e) => {
                  setPaid(e.target.value)
                  setProblem(null)
                }}
                aria-label={`Paid for ${game.title}, in dollars`}
                placeholder="0.00"
                className={`${macField} tabular w-24 text-right`}
              />
            </span>
          </label>
          {!game.library && (
            <p className="eyebrow flex items-center gap-1.5 pb-2">
              <span className="size-2 border border-[var(--border)]" style={{ background: conditionColor(condition) }} aria-hidden />
              {price === null ? 'no price at this condition' : `asking ${moneyExact(price)} today`}
            </p>
          )}
        </div>
        {game.library && <p className="text-[0.65rem] text-[var(--muted-foreground)]">{NO_PRICE_YET}</p>}
      </BoxHeading>

      <GameAbout info={detail.status === 'ready' ? detail.data.info : undefined} compact className="text-xs leading-relaxed" />

      {problem && (
        <p role="alert" className="text-xs font-semibold text-[var(--destructive)]">
          {problem}
        </p>
      )}

      <div className="flex flex-wrap items-center justify-end gap-3 pt-1">
        {onWrongGame && (
          <button type="button" className={`${macButton} mr-auto`} onClick={onWrongGame}>
            Wrong Game…
          </button>
        )}
        <button type="button" className={macButton} onClick={onSkip}>
          Skip
        </button>
        <span className={defaultRing}>
          <button ref={addRef} type="submit" className={macButton} disabled={busy}>
            Add to Shelf
          </button>
        </span>
      </div>
    </form>
  )
}

/** What tells two copies of one game apart: shape, printing, release and what was paid. */
function copyLine(copy: ShelfCopy, game: KnownGame): string {
  return [
    CONDITION_LABELS[copy.condition],
    copy.edition ? EDITION_LABELS[copy.edition] : null,
    copy.region ?? game.region,
    copy.paid_cents != null ? `paid ${moneyExact(copy.paid_cents)}` : null,
  ]
    .filter(Boolean)
    .join(' · ')
}

/**
 * A box leaving the shelf: which of the game's copies it is, and whether it
 * sold. Selling is the default, since a sale is kept under Sold with what it
 * made; taking a copy off without one is there too, behind a second question,
 * because it keeps no record at all. The copies are the shelf as the box was
 * scanned, so a write on its way does not empty the list under the buttons.
 */
function TakeOut({
  game,
  hit,
  code,
  copies: shelf,
  onSell,
  onRemove,
  onSkip,
  onWrongGame,
  onScan,
}: {
  game: KnownGame
  hit: BarcodeHit
  code: string | null
  copies: ShelfCopy[]
  onSell: (copy: ShelfCopy, cents: number | null) => Promise<void>
  onRemove: (copy: ShelfCopy) => Promise<void>
  onSkip: () => void
  onWrongGame?: () => void
  /** A barcode that arrived in the price field: the next box, scanned by a reader while the field had the focus. */
  onScan: (code: string) => void
}) {
  const [copies] = useState(shelf)
  // The copy scanned in from this very box, else one of the printing scanned, else the oldest.
  const [picked, setPicked] = useState(
    () => (copies.find((c) => code && c.barcode === code) ?? copies.find((c) => c.edition === hit.variant) ?? copies[0])?.id,
  )
  const [soldFor, setSoldFor] = useState('')
  const [problem, setProblem] = useState<string | null>(null)
  const [confirming, setConfirming] = useState(false)
  const [busy, setBusy] = useState(false)
  // Set before the first await, so a second Return finds the write under way.
  const pending = useRef(false)
  const soldRef = useRef<HTMLInputElement>(null)
  const okRef = useRef<HTMLButtonElement>(null)
  const cancelRef = useRef<HTMLButtonElement>(null)
  const copy = copies.find((c) => c.id === picked)

  // The price is what a sale needs, so the field takes the focus; with nothing to take out, OK does.
  useEffect(() => {
    const frame = requestAnimationFrame(() => (soldRef.current ?? okRef.current)?.focus())
    return () => cancelAnimationFrame(frame)
  }, [])
  useEffect(() => {
    if (!confirming) return
    const frame = requestAnimationFrame(() => cancelRef.current?.focus())
    return () => cancelAnimationFrame(frame)
  }, [confirming])

  async function write(fn: () => Promise<void>) {
    if (pending.current) return
    pending.current = true
    setBusy(true)
    try {
      await fn()
    } finally {
      pending.current = false
      setBusy(false)
    }
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    if (!copy || confirming) return
    // A reader types into the focused field like a keyboard. Nobody types a
    // price as eight or more bare digits (ten million dollars and up, past
    // what the shelf records), so a run that reads as a whole barcode is the
    // next box.
    const typed = soldFor.trim()
    const scanned = /^\d{8,}$/.test(typed) ? normalizeBarcode(typed) : null
    if (scanned) {
      setSoldFor('')
      onScan(scanned)
      return
    }
    const read = readPrice(soldFor, 'what it sold for')
    if ('problem' in read) {
      setProblem(read.problem)
      return
    }
    await write(() => onSell(copy, read.cents))
  }

  if (copies.length === 0) {
    return (
      <form onSubmit={(e) => e.preventDefault()} className="space-y-3" aria-label={`Take out ${game.title}`}>
        <BoxHeading game={game} hit={hit} code={code}>
          <p className="text-xs">No copy of {game.title} is on your shelf.</p>
        </BoxHeading>
        <div className="flex flex-wrap items-center justify-end gap-3 pt-1">
          {onWrongGame && (
            <button type="button" className={`${macButton} mr-auto`} onClick={onWrongGame}>
              Wrong Game…
            </button>
          )}
          <span className={defaultRing}>
            <button ref={okRef} type="button" className={macButton} onClick={onSkip}>
              OK
            </button>
          </span>
        </div>
      </form>
    )
  }

  return (
    <form onSubmit={submit} className="space-y-3" aria-label={`Take out ${game.title}`}>
      <BoxHeading game={game} hit={hit} code={code} />

      <div role="radiogroup" aria-labelledby="takeout-copies">
        <p id="takeout-copies" className="eyebrow mb-1">
          {copies.length === 1 ? 'On your shelf' : `${copies.length} copies on your shelf · which one is leaving?`}
        </p>
        {copies.map((c) => (
          <label key={c.id} className="flex items-center gap-2 py-1 text-xs">
            <input
              type="radio"
              name="takeout-copy"
              value={c.id}
              checked={picked === c.id}
              onChange={() => setPicked(c.id)}
              className="accent-[var(--foreground)]"
            />
            <span className="size-2 shrink-0 border border-[var(--border)]" style={{ background: conditionColor(c.condition) }} aria-hidden />
            {copyLine(c, game)}
          </label>
        ))}
      </div>

      <div>
        <label className="block">
          <span className="eyebrow mb-1 block">Sold for</span>
          <span className="flex items-center gap-1.5">
            <span className="text-sm text-[var(--muted-foreground)]" aria-hidden>
              {dollarSign()}
            </span>
            <input
              ref={soldRef}
              type="text"
              inputMode="decimal"
              value={soldFor}
              onChange={(e) => {
                setSoldFor(e.target.value)
                setProblem(null)
              }}
              aria-label="Sold for, in dollars"
              placeholder="0.00"
              className={`${macField} tabular w-24 text-right`}
            />
          </span>
        </label>
        <p className="mt-1.5 text-[0.65rem] text-[var(--muted-foreground)]">
          Recorded as sold today. A sold copy leaves the shelf value and shows under Sold with what it made.
        </p>
      </div>

      {problem && (
        <p role="alert" className="text-xs font-semibold text-[var(--destructive)]">
          {problem}
        </p>
      )}

      {confirming ? (
        <div className="bevel-in space-y-3 border-2 border-[var(--border)] p-2.5">
          <p className="text-xs">Take this copy off the shelf without recording a sale? What you paid for it goes too.</p>
          <div className="flex flex-wrap items-center justify-end gap-3">
            <span className={defaultRing}>
              <button ref={cancelRef} type="button" className={macButton} onClick={() => setConfirming(false)}>
                Cancel
              </button>
            </span>
            <button type="button" className={macButton} disabled={busy} onClick={() => copy && void write(() => onRemove(copy))}>
              Remove
            </button>
          </div>
        </div>
      ) : (
        <div className="flex flex-wrap items-center justify-end gap-3 pt-1">
          <button type="button" className={`${macButton} mr-auto`} onClick={() => setConfirming(true)}>
            Remove from Shelf…
          </button>
          <button type="button" className={macButton} onClick={onSkip}>
            Skip
          </button>
          <span className={defaultRing}>
            <button type="submit" className={macButton} disabled={busy}>
              Record Sale
            </button>
          </span>
        </div>
      )}
    </form>
  )
}

/**
 * A code nobody has paired yet: find the game by title, and the pairing is
 * remembered for next time. Any released game can be picked: the catalog
 * answers at once, and every other released game joins as the database
 * finds it.
 */
function Pair({
  code,
  limit = false,
  games,
  onPick,
  onSkip,
}: {
  code: string
  /** Looked up as many barcodes as a day allows, so nobody could name it. */
  limit?: boolean
  games: KnownGame[]
  onPick: (game: KnownGame) => void
  onSkip: () => void
}) {
  const [query, setQuery] = useState('')
  const inputRef = useRef<HTMLInputElement>(null)
  const { hits, searching } = useGamesMatching(query, games)

  useEffect(() => {
    const frame = requestAnimationFrame(() => inputRef.current?.focus())
    return () => cancelAnimationFrame(frame)
  }, [])

  return (
    <div className="space-y-3">
      <div>
        <p className="pixel text-[0.6rem] leading-relaxed">Which game is this?</p>
        <p className="mt-1 text-xs">
          {limit ? (
            <>
              You have looked up as many barcodes as a day allows, so <span className="tabular font-semibold">{formatBarcode(code)}</span>{' '}
              cannot be looked up until tomorrow. Find the game yourself, and the next scan of this box will know it.
            </>
          ) : (
            <>
              RetroHeat does not know <span className="tabular font-semibold">{formatBarcode(code)}</span> yet. Find the game, and the next
              scan of this box will know it.
            </>
          )}
        </p>
      </div>
      <input
        ref={inputRef}
        type="search"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        aria-label="Find the game"
        placeholder="Title, or title + platform: bully ps2"
        autoComplete="off"
        className={`${macField} w-full`}
      />
      {hits.length > 0 && (
        <ul className="divide-y divide-dotted divide-[var(--input)]" aria-label="Matching games">
          {hits.map((g) => (
            <li key={g.id}>
              <button
                type="button"
                className="flex w-full items-center justify-between gap-2 px-1 py-1.5 text-left text-xs hover:bg-[var(--secondary)]"
                onClick={() => onPick(g)}
              >
                <span className="font-semibold">{g.title}</span>
                <span className="eyebrow shrink-0">
                  {platformShort(g.platform)}
                  {g.library && ' · no price yet'}
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {query.trim() && hits.length === 0 && (
        <p className="eyebrow">{searching ? 'Looking through every released game…' : `No game matches “${query}”.`}</p>
      )}
      <div className="flex justify-end pt-1">
        <button type="button" className={macButton} onClick={onSkip}>
          Skip
        </button>
      </div>
    </div>
  )
}

/** The digits under the bars, typed: for a camera that will not focus, or no camera at all. */
function TypeNumber({ onCode, onCancel }: { onCode: (code: string) => void; onCancel: () => void }) {
  const [text, setText] = useState('')
  const [problem, setProblem] = useState<string | null>(null)
  const inputRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    const frame = requestAnimationFrame(() => inputRef.current?.focus())
    return () => cancelAnimationFrame(frame)
  }, [])

  return (
    <form
      className="space-y-3"
      onSubmit={(e) => {
        e.preventDefault()
        const code = normalizeBarcode(text)
        if (!code) {
          setProblem('That is not a whole barcode. Type all 12 or 13 digits under the bars, the small ones at the ends included.')
          return
        }
        onCode(code)
      }}
    >
      <label className="block">
        <span className="eyebrow mb-1.5 block">The number under the bars</span>
        <input
          ref={inputRef}
          type="text"
          inputMode="numeric"
          value={text}
          onChange={(e) => {
            setText(e.target.value)
            setProblem(null)
          }}
          placeholder="0 00001 00001 6"
          autoComplete="off"
          className={`${macField} tabular w-full`}
        />
      </label>
      {problem && (
        <p role="alert" className="text-xs font-semibold text-[var(--destructive)]">
          {problem}
        </p>
      )}
      <div className="flex items-center justify-end gap-3 pt-1">
        <button type="button" className={macButton} onClick={onCancel}>
          Cancel
        </button>
        <span className={defaultRing}>
          <button type="submit" className={macButton}>
            Find
          </button>
        </span>
      </div>
    </form>
  )
}
