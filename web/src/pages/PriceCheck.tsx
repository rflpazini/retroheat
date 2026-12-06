import { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { Camera, CircleCheck, TriangleAlert } from 'lucide-react'
import { useAccount } from '@/lib/account'
import { formatBarcode, normalizeBarcode } from '@/lib/barcode'
import { LANDED_FACTOR, useCurrency } from '@/lib/currency'
import { loadJson, useJson } from '@/lib/data'
import { download } from '@/lib/export'
import { today } from '@/lib/day'
import { importFresh } from '@/lib/lazy'
import { findBarcode, nameHit, useGameSource, useGamesMatching, type KnownGame } from '@/lib/library'
import { askingFor, counterFigures, foundLine, loadLot, lotCSV, pendingLine, saveLot, shelfFacts, totals, type Figures, type LotItem } from '@/lib/pricecheck'
import { onShelf, type CollectionItem, type CopyPatch } from '@/lib/shelf'
import { matchBox, shelfSummary } from '@/lib/shelfmatch'
import { usePriceIndex } from '@/lib/prices'
import { CONDITIONS, CONDITION_LABELS, EDITION_LABELS, platformShort, type CatalogFile, type CatalogGame, type Platform } from '@/lib/types'
import type { ScanDeps } from '@/lib/scanner'
import { createWedge, readerSeen, rememberReader, useWedge } from '@/lib/wedge'
import { macButton, macField } from '@/components/mac'
import { CoverThumb } from '@/components/CoverThumb'
import { Window } from '@/components/Window'

const toggle = (active: boolean) =>
  `press border-2 border-[var(--border)] px-2 py-0.5 text-[0.65rem] font-semibold ${
    active ? 'bevel-in bg-[var(--accent)] text-[var(--accent-foreground)]' : 'bevel bg-[var(--secondary)]'
  }`

// The camera and its barcode reader load only when someone presses Camera.
const ScanDialog = lazy(() => importFresh(() => import('@/components/ScanDialog')).then((m) => ({ default: m.ScanDialog })))

let seq = 0
const nextKey = () => `line-${Date.now().toString(36)}-${++seq}`

/**
 * The counter. A barcode reader in keyboard mode, or the digits typed by
 * hand, or the camera, puts each box on a list with what it asks today at the condition in
 * hand, in dollars or reais, and what it costs landed from the US. Built for
 * a table at a fair: it works signed out and offline, and the list leaves
 * as a file for whatever arithmetic comes next. Nothing leaves the browser
 * unless a signed-in person adds a copy to their shelf or teaches the
 * catalog a barcode.
 */
export function PriceCheck({ scanDeps }: { scanDeps?: ScanDeps } = {}) {
  const account = useAccount()
  const currency = useCurrency()
  const catalog = useJson<CatalogFile>('catalog.json')
  const { index } = usePriceIndex()
  const [lot, setLot] = useState<LotItem[]>(loadLot)
  const [typed, setTyped] = useState('')
  const [notice, setNotice] = useState<string | null>(null)
  const [pairs, setPairs] = useState<Map<string, string>>(new Map())
  const [params, setParams] = useSearchParams()
  const [cameraOpen, setCameraOpen] = useState(false)
  // Shelf mode: each named box goes onto the shelf as it is scanned.
  const [shelfMode, setShelfMode] = useState(false)
  const shelfModeRef = useRef(shelfMode)
  shelfModeRef.current = shelfMode
  // What shelf mode wrote, last first, so the last write can be taken back.
  const [undo, setUndo] = useState<Undo[]>([])
  // Lines whose copy is being added by hand, so a second tap adds nothing.
  const [adding, setAdding] = useState<Set<string>>(() => new Set())
  const [reader, setReader] = useState(readerSeen)
  // Lines whose code is still being looked up, or got no answer: on screen in
  // their place, and never called unknown.
  const [lookups, setLookups] = useState<Map<string, LineState>>(() => new Map())
  const games = useGameSource()
  const looking = (key: string) => lookups.get(key) === 'looking'
  // Read when a lookup comes back, not when it started: a pairing made meanwhile counts.
  const pairsRef = useRef(pairs)
  pairsRef.current = pairs

  useEffect(() => saveLot(lot), [lot])

  // The barcodes this person taught by hand hold for them before anyone else.
  const signedIn = account.status === 'signed-in'
  const { barcodePairs } = account
  const [pairsLoaded, setPairsLoaded] = useState(false)
  useEffect(() => {
    if (!signedIn) return
    let live = true
    void barcodePairs().then((list) => {
      if (!live) return
      setPairs(new Map(list.map((p) => [p.code, p.game_id])))
      setPairsLoaded(true)
    })
    return () => {
      live = false
    }
  }, [signedIn, barcodePairs])
  // A box that arrives before those pairings are known (a scan from another
  // page lands here as the page opens) waits for them, so it is not named
  // from the shared list, or queued for a lookup, when the reader paired it.
  // A slow account does not hold the counter up for long.
  const pairsKnown = account.status === 'disabled' || account.status === 'signed-out' || pairsLoaded
  const [pairsGate] = useState(gate)
  useEffect(() => {
    if (pairsKnown) pairsGate.open()
  }, [pairsKnown, pairsGate])

  const byId = useMemo(
    () => new Map<string, CatalogGame>(catalog.status === 'ready' ? catalog.data.games.map((g) => [g.id, g]) : []),
    [catalog],
  )

  const update = useCallback((key: string, patch: Partial<LotItem>) => setLot((l) => l.map((i) => (i.key === key ? { ...i, ...patch } : i))), [])

  // Read when the answer comes back: a box that waited for the account sees it signed in.
  const accountRef = useRef(account)
  accountRef.current = account
  // A box goes on the counter the moment it is scanned, in the order it came,
  // and is named when its lookup answers: a burst from a reader loses no box
  // and keeps its order however the answers arrive. A line removed or
  // cleared meanwhile is simply not there to name.
  // Shelf mode writes one box at a time, against the shelf as this page last
  // left it, so two boxes of a burst never both claim the same copy.
  const shelfQueue = useRef<Promise<void>>(Promise.resolve())
  const written = useRef(new Map<string, CollectionItem>())
  const shelfNow = useCallback((): CollectionItem[] => {
    const acc = accountRef.current
    const copies = new Map<string, CollectionItem>()
    if (acc.collection.status === 'ready') for (const c of acc.collection.data.values()) if (c.id) copies.set(c.id, c)
    for (const [id, c] of written.current) copies.set(id, c)
    return [...copies.values()].filter(onShelf)
  }, [])
  const shelve = useCallback(
    (item: LotItem) => {
      shelfQueue.current = shelfQueue.current.then(async () => {
        const acc = accountRef.current
        if (!item.gameId || !item.code) return
        const match = matchBox(item.code, item.gameId, item.region, shelfNow())
        if (match.kind === 'has-box') {
          update(item.key, { shelf: { status: 'had', copyId: match.copyId } })
        } else if (match.kind === 'check') {
          const count = shelfNow().filter((c) => c.game_id === item.gameId && !c.barcode).length
          update(item.key, { shelf: { status: 'check', reason: match.reason, count } })
        } else if (match.kind === 'attach') {
          const copy = shelfNow().find((c) => c.id === match.copyId)!
          const patch: CopyPatch = { barcode: item.code }
          if (item.region) patch.region = item.region
          if (item.serial) patch.serial = item.serial
          const before: CopyPatch = { barcode: copy.barcode ?? null, region: copy.region ?? null, serial: copy.serial ?? null }
          if (!(await acc.updateCopy(match.copyId, patch))) return update(item.key, { shelf: { status: 'failed' } })
          written.current.set(match.copyId, { ...copy, ...patch })
          update(item.key, { shelf: { status: 'attached', copyId: match.copyId } })
          setUndo((u) => [{ key: item.key, copyId: match.copyId, before, copy }, ...u])
        } else {
          const row = await acc.addCopy(item.gameId, item.condition, { ...shelfFacts(item), quiet: true })
          if (!row?.id) return update(item.key, { shelf: { status: 'failed' } })
          written.current.set(row.id, row)
          update(item.key, { shelf: { status: 'added', copyId: row.id } })
          setUndo((u) => [{ key: item.key, copyId: row.id! }, ...u])
        }
      })
    },
    [shelfNow, update],
  )
  // Takes back the last write: a match loses the box it was given, a new copy leaves the shelf.
  async function undoLast() {
    const [last, ...rest] = undo
    if (!last) return
    setUndo(rest)
    const acc = accountRef.current
    const undone = last.before ? await acc.updateCopy(last.copyId, last.before) : await acc.removeCopy(last.copyId)
    if (!undone) {
      // Nothing changed on the shelf: the undo stays, to be tried again.
      setUndo((u) => [last, ...u])
      setNotice('The undo was not saved to your shelf. Try it again.')
      return
    }
    if (last.before) written.current.set(last.copyId, { ...last.copy!, ...last.before })
    else written.current.delete(last.copyId)
    setNotice(null)
    update(last.key, { shelf: undefined })
  }

  // A copy added by hand goes on without the what-did-you-pay window, which
  // would take the next scan into its price field; the line then says so.
  function addByHand(item: LotItem, gameId: string) {
    setAdding((a) => new Set(a).add(item.key))
    void account.addCopy(gameId, item.condition, { ...shelfFacts(item), quiet: true }).then((row) => {
      setAdding((a) => {
        const next = new Set(a)
        next.delete(item.key)
        return next
      })
      if (!row?.id) return update(item.key, { shelf: { status: 'failed' } })
      written.current.set(row.id, row)
      update(item.key, { shelf: { status: 'added', copyId: row.id } })
    })
  }

  const add = useCallback(
    (code: string) => {
      const key = nextKey()
      setLot((l) => [pendingLine(code, key), ...l])
      setLookups((m) => new Map(m).set(key, 'looking'))
      void (async () => {
        await pairsGate.wait(PAIRS_WAIT_MS)
        const { status, lookupBarcode, requestLookup } = accountRef.current
        const found = await findBarcode(code, pairsRef.current, status === 'signed-in' ? lookupBarcode : null)
        const listed = found.kind === 'hit' ? await catalogById() : null
        const game = found.kind === 'hit' ? await nameHit(found.hit, listed!, games) : null
        // A site without accounts has nobody to sign in: a box it cannot name is simply unknown.
        const outcome = found.kind === 'signed-out' && status === 'disabled' ? 'unknown' : found.kind
        setLookups((m) => {
          const next = new Map(m)
          if (outcome === 'failed' || outcome === 'signed-out' || outcome === 'limit') next.set(key, outcome)
          else next.delete(key)
          return next
        })
        if (found.kind === 'hit' && game) {
          const named = foundLine(code, found.hit, game)
          update(key, named)
          setNotice(null)
          if (shelfModeRef.current && status === 'signed-in') shelve({ ...pendingLine(code, key), ...named })
          return
        }
        const shown = formatBarcode(code)
        if (outcome === 'failed') {
          setNotice(`The barcode lookup could not be reached, so ${shown} cannot be named yet. Pick the game below to price it, or scan it again with a signal.`)
          return
        }
        if (outcome === 'signed-out') {
          setNotice(`${shown} is not one of the catalog's own barcodes. Sign in to identify any box: barcodes are looked up for signed-in people only. Or pick the game below to price it.`)
          return
        }
        if (outcome === 'limit') {
          setNotice(`You have looked up as many barcodes as a day allows, so ${shown} cannot be named until tomorrow. Pick the game below to price it now.`)
          return
        }
        // A pairing to a game nothing names any more: the picker is there, and nothing to look up.
        if (found.kind === 'hit') return
        if (status !== 'signed-in') {
          setNotice(`${shown} is not in the catalog yet. Pick the game below to price it.`)
          return
        }
        // The box is queued for the scheduled lookup; nobody's phone calls eBay.
        setNotice(`${shown} is not in the catalog yet. Pick the game below to price it now.`)
        void requestLookup(code).then((queued) => {
          if (!queued) return
          setLookups((m) => new Map(m).set(key, 'queued'))
          setNotice(`${shown} is not in the catalog yet: it is queued to be looked up on eBay with the next update (twice a day), and then it scans by itself for anyone signed in. Pick the game below to price it now.`)
        })
      })()
    },
    [update, pairsGate, games, shelve],
  )

  // A reader cannot be seen until it scans; the first scan says it is there.
  const markReader = useCallback(() => {
    setReader(true)
    rememberReader()
  }, [])

  // A reader pointed at the page while no field has the cursor still lands
  // here. While a camera window is open, that window takes the scan, and
  // this only notices it came from a reader.
  const windowOpen = cameraOpen || account.scanOpen
  useWedge(
    useCallback(
      (code: string) => {
        markReader()
        if (!windowOpen) add(code)
      },
      [add, markReader, windowOpen],
    ),
  )
  // In the field, the form adds the code on Enter; this only notices the speed.
  const fieldWedge = useMemo(() => createWedge(markReader), [markReader])

  // A scan anywhere else on the site arrives as ?code=.
  useEffect(() => {
    const code = params.get('code')
    if (!code) return
    const clean = normalizeBarcode(code)
    if (clean) add(clean)
    setParams(
      (p) => {
        p.delete('code')
        return p
      },
      { replace: true },
    )
  }, [params, setParams, add])

  function submit(e: React.FormEvent) {
    e.preventDefault()
    const code = normalizeBarcode(typed)
    if (!code) {
      setNotice('That is not a product barcode. A box prints 12 or 13 digits under the bars.')
      return
    }
    setTyped('')
    add(code)
  }

  const lines = lot.map((item) => {
    const game: KnownGame | undefined = item.gameId ? (byId.get(item.gameId) ?? libraryLine(item)) : undefined
    const asking = askingFor(item, index)
    // Another release than the entry prices: the entry's figure, for reference only.
    const reference = item.gameId && item.region !== null ? (index.get(item.gameId)?.prices[item.condition] ?? null) : null
    return { item, game, asking, reference }
  })
  const sum = totals(lines.map((l) => l.asking))
  const rate = currency.rate?.usd_brl ?? null

  function exportList() {
    download(`retroheat-counter-${today()}.csv`, lotCSV(lot, byId, index, currency.rate, LANDED_FACTOR))
  }

  return (
    <div className="space-y-4">
      <Window title="Price check" stripe order={0}>
        <form onSubmit={submit} className="flex flex-wrap items-end gap-3">
          {/* On a phone the field takes the row, and Add and Camera share the next one at a thumb's width. */}
          <label className="min-w-0 basis-full sm:basis-0 sm:flex-1">
            <span className="eyebrow mb-1.5 block">Scan or type a barcode</span>
            <input
              autoFocus
              type="text"
              inputMode="numeric"
              autoComplete="off"
              value={typed}
              onChange={(e) => {
                setTyped(e.target.value)
                setNotice(null)
              }}
              onKeyDown={(e) => void fieldWedge.feed(e.key, e.timeStamp)}
              aria-label="Barcode"
              placeholder="0 00001 00001 6"
              className={`${macField} tabular w-full text-base`}
            />
          </label>
          <button type="submit" className={`${macButton} flex-1 sm:flex-none`}>
            Add
          </button>
          <button
            type="button"
            className={`${macButton} inline-flex flex-1 items-center justify-center gap-1.5 sm:flex-none`}
            onClick={() => setCameraOpen(true)}
          >
            <Camera className="size-3.5" aria-hidden />
            Camera
          </button>
        </form>
        <div className="mt-2 flex items-start gap-1.5 text-[0.7rem]" aria-live="polite">
          {reader ? (
            <>
              <CircleCheck className="mt-px size-3.5 shrink-0" aria-hidden />
              <p>
                <span className="font-semibold">Barcode reader ready.</span> Scan boxes here, or from any page.
              </p>
            </>
          ) : (
            <>
              <TriangleAlert className="mt-px size-3.5 shrink-0 text-[var(--heat-hot)]" aria-hidden />
              <p>
                <span className="font-semibold">No barcode reader detected.</span> Scan any box with a USB or Bluetooth reader to
                connect it, or use Camera.
              </p>
            </>
          )}
        </div>
        {signedIn && (
          <div className="mt-3 flex flex-wrap items-center gap-x-3 gap-y-2">
            <button type="button" aria-pressed={shelfMode} className={toggle(shelfMode)} onClick={() => setShelfMode((m) => !m)}>
              Shelf mode
            </button>
            <p className="min-w-0 flex-1 text-[0.7rem]">
              {shelfMode
                ? 'On: each box you scan goes onto your shelf, given to a copy you entered without a barcode when there is exactly one.'
                : 'Turn on to put every box you scan onto your shelf as you go.'}
            </p>
            {undo.length > 0 && (
              <button type="button" className={macButton} onClick={() => void undoLast()}>
                Undo last
              </button>
            )}
          </div>
        )}
        {notice && (
          <p role="status" className="mt-2 text-xs font-semibold">
            {notice}
          </p>
        )}
      </Window>

      {cameraOpen && (
        <Suspense fallback={null}>
          <ScanDialog onClose={() => setCameraOpen(false)} onCode={add} deps={scanDeps} />
        </Suspense>
      )}

      {lines.length > 0 && (
        <Window title={`On the counter · ${lines.length}`} order={1}>
          <div className="mb-3 flex flex-wrap items-end gap-x-6 gap-y-2">
            <PriceFigures label="Asking today" figures={sum.asking > 0 ? counterFigures(sum.asking, rate, currency.shown) : null} strong />
            <p className="eyebrow pb-1">
              {sum.priced} of {lines.length} priced
            </p>
            {currency.rate && (
              <div className="pb-0.5">
                <div className="flex" role="group" aria-label="Currency">
                  {(['USD', 'BRL'] as const).map((c) => (
                    <button key={c} type="button" aria-pressed={currency.shown === c} className={toggle(currency.shown === c)} onClick={() => currency.set(c)}>
                      {c === 'USD' ? 'US$' : 'R$'}
                    </button>
                  ))}
                </div>
                <p className="tabular mt-0.5 text-[0.6rem] text-[var(--muted-foreground)]">
                  PTAX R$ {currency.rate.usd_brl.toFixed(2).replace('.', ',')} · {currency.rate.date}
                </p>
              </div>
            )}
            <span className="ml-auto flex gap-2">
              <button type="button" className={macButton} onClick={exportList}>
                Download list
              </button>
              <button type="button" className={macButton} onClick={() => setLot([])}>
                Clear
              </button>
            </span>
          </div>

          <ul className="divide-y-2 divide-dotted divide-[var(--input)]" aria-label="On the counter">
            {lines.map(({ item, game, asking, reference }) => {
              const busy = looking(item.key)
              const named = game && !busy
              return (
                <li key={item.key} className="py-3">
                  {/* The cover on the left on every line, the facts beside it, the price at the right on a wide screen and under the facts on a phone. */}
                  <div className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-2 sm:grid-cols-[auto_minmax(0,1fr)_auto]">
                    <CoverThumb coverURL={named ? game.info?.cover_url : undefined} platform={named ? game.platform : undefined} state={busy ? 'looking' : game ? undefined : 'unknown'} />
                    <div className="min-w-0">
                      {busy ? (
                        <p className="text-xs">
                          <span className="tabular font-semibold">{item.code ? formatBarcode(item.code) : ''}</span>
                          <span className="eyebrow ml-2">looking up…</span>
                        </p>
                      ) : game ? (
                        <>
                          <Link to={`/g/${game.id}`} className="line-clamp-2 text-sm leading-tight font-semibold hover:text-[var(--primary)]">
                            {game.title}
                          </Link>
                          <p className="eyebrow mt-1">
                            {platformShort(game.platform)}
                            {item.edition && ` · ${EDITION_LABELS[item.edition]}`}
                            {item.region && ` · ${item.region} box`}
                            {game.shelf_only && ' · priced weekly'}
                          </p>
                          {/* The serial tells a printing apart; the barcode stays off a named line, which may be on a screen recording. */}
                          {item.serial && <p className="tabular mt-0.5 text-[0.65rem] text-[var(--muted-foreground)]">{item.serial}</p>}
                          <div className="mt-2 flex" role="group" aria-label={`Condition of ${game.title}`}>
                            {CONDITIONS.map((c) => (
                              <button key={c} type="button" aria-pressed={item.condition === c} className={toggle(item.condition === c)} onClick={() => update(item.key, { condition: c })}>
                                {CONDITION_LABELS[c]}
                              </button>
                            ))}
                          </div>
                        </>
                      ) : (
                        <Unknown
                          code={item.code}
                          state={lookups.get(item.key)}
                          onSignIn={account.openSignIn}
                          games={catalog.status === 'ready' ? catalog.data.games : []}
                          onPick={(g) => {
                            update(item.key, foundLine(item.code, { id: g.id, variant: null }, g))
                            setLookups((m) => {
                              const next = new Map(m)
                              next.delete(item.key)
                              return next
                            })
                            setNotice(null)
                            if (signedIn && item.code) {
                              void account.saveBarcodePair(item.code, g.id)
                              setPairs((p) => new Map(p).set(item.code!, g.id))
                            }
                          }}
                          signedIn={signedIn}
                        />
                      )}
                    </div>

                    {named && (
                      <div className="col-start-2 flex flex-col gap-2 sm:col-start-3 sm:row-start-1 sm:items-end sm:text-right">
                        {game.library ? (
                          // Named by the library, priced by nobody yet: not a zero, and not a gap in the listings.
                          <Figure label="Asking today" value="No price yet" note="pricing starts with the next weekly check once it is on a shelf" />
                        ) : asking !== null ? (
                          <PriceFigures label="Asking today · eBay US" figures={counterFigures(asking, rate, currency.shown)} strong />
                        ) : (
                          <Figure
                            label="Asking today · eBay US"
                            value={reference !== null ? `— (${game.region} ${counterFigures(reference, rate, currency.shown).main})` : '—'}
                            note={reference !== null ? `the ${game.region} release's price, for reference` : undefined}
                          />
                        )}
                        {signedIn && (item.shelf || account.copiesOf(game.id).length > 0) && (
                          <p
                            className={`pixel flex items-center gap-1.5 text-[0.45rem] leading-relaxed uppercase sm:justify-end ${item.shelf?.status === 'failed' ? 'text-[var(--destructive)]' : 'text-[var(--heat-hot)]'}`}
                          >
                            {item.shelf && item.shelf.status !== 'check' && item.shelf.status !== 'failed' && <CircleCheck className="size-3 shrink-0" aria-hidden />}
                            {item.shelf ? shelfSays(item.shelf) : `On your shelf · ${shelfSummary(account.copiesOf(game.id))}`}
                          </p>
                        )}
                        <div className="flex flex-wrap gap-2 sm:justify-end">
                        {signedIn && (!item.shelf || item.shelf.status === 'check' || item.shelf.status === 'failed') && (
                          <button type="button" className={macButton} disabled={adding.has(item.key)} onClick={() => addByHand(item, game.id)}>
                            {account.copiesOf(game.id).length > 0 ? 'Add another copy' : 'Add to my shelf'}
                          </button>
                        )}
                        <button type="button" className={macButton} onClick={() => setLot((l) => l.filter((i) => i.key !== item.key))} aria-label={`Remove ${game.title} from the counter`}>
                          Remove
                        </button>
                        </div>
                      </div>
                    )}
                  </div>
                </li>
              )
            })}
          </ul>
          <p className="eyebrow mt-3">
            Asking prices of active eBay US listings at each copy&apos;s condition, not sales, and not a Brazilian price.
            {rate !== null && " Reais at the day's PTAX; landed adds US shipping, freight and import taxes, as an estimate."} The list stays in
            this browser; Download list writes it as a spreadsheet file.
          </p>
        </Window>
      )}
    </div>
  )
}

function Figure({ label, value, note, strong }: { label: string; value: string; note?: string; strong?: boolean }) {
  return (
    <div>
      <p className="eyebrow">{label}</p>
      <p className={`tabular ${strong ? 'text-base font-bold' : 'text-sm font-semibold'}`}>{value}</p>
      {note && <p className="tabular text-[0.65rem] text-[var(--muted-foreground)]">{note}</p>}
    </div>
  )
}

/** A price read three ways (counterFigures): the leading figure, the other currency under it, and what it lands at in Brazil. */
function PriceFigures({ label, figures, strong }: { label: string; figures: Figures | null; strong?: boolean }) {
  return (
    <div>
      <p className="eyebrow">{label}</p>
      <p className={`tabular font-bold ${strong ? 'text-lg' : 'text-sm'}`}>{figures?.main ?? '—'}</p>
      {figures?.sub && <p className="tabular text-[0.65rem] text-[var(--muted-foreground)]">{figures.sub}</p>}
      {figures?.landed && <p className="tabular text-[0.65rem] font-semibold text-[var(--heat-warm)]">{figures.landed}</p>}
    </div>
  )
}

/** A shelf-mode write that can be taken back: the copy matched and what it held before, or a copy added. */
interface Undo {
  key: string
  copyId: string
  before?: CopyPatch
  copy?: CollectionItem
}

/** What a line says about the shelf, once the box was put there or looked for there. */
function shelfSays(outcome: NonNullable<LotItem['shelf']>): string {
  switch (outcome.status) {
    case 'added':
      return 'Added to your shelf'
    case 'attached':
      return 'Matched your copy'
    case 'had':
      return 'This box is on your shelf'
    case 'check':
      return outcome.reason === 'several'
        ? `${outcome.count} copies without a barcode could be this box`
        : 'Your copy without a barcode is of another region'
    case 'failed':
      return 'Not saved to your shelf. Scan it again or add it by hand.'
  }
}

/** Why a line has no game yet: still looking, no answer and why, or queued for the scheduled lookup. */
type LineState = 'looking' | 'failed' | 'signed-out' | 'limit' | 'queued'

const LINE_SAYS: Record<Exclude<LineState, 'looking'>, string> = {
  failed: 'could not be looked up without a signal',
  'signed-out': 'sign in to identify this box',
  limit: 'lookups are used up for today',
  queued: 'queued for a lookup',
}

/**
 * A code nobody could name: search by name and say which game the box is.
 * The catalog answers at once; every other released game joins the search
 * as the database finds it.
 */
function Unknown({
  code,
  state,
  onSignIn,
  games,
  onPick,
  signedIn,
}: {
  code: string | null
  /** Why nobody can say yet whether the code is known; undefined when nobody knows it. */
  state?: LineState
  onSignIn: () => void
  games: CatalogGame[]
  onPick: (g: KnownGame) => void
  signedIn: boolean
}) {
  const [query, setQuery] = useState('')
  const { hits } = useGamesMatching(query, games)
  return (
    <div>
      <p className="text-xs font-semibold">
        {code ? formatBarcode(code) : 'Unknown'} · {state && state !== 'looking' ? LINE_SAYS[state] : 'not in the catalog yet'}
        {state === 'signed-out' && (
          <button type="button" className={`${macButton} ml-2`} onClick={onSignIn}>
            Sign in
          </button>
        )}
      </p>
      <input
        type="text"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        aria-label="Which game is it?"
        placeholder="Which game is it? Type the title"
        className={`${macField} mt-1.5 w-full`}
      />
      {hits.length > 0 && (
        <ul className="mt-1 space-y-1">
          {hits.map((g) => (
            <li key={g.id}>
              <button type="button" className="text-left text-xs underline" onClick={() => onPick(g)}>
                {g.title} · {platformShort(g.platform)}
                {g.library && ' · no price yet'}
              </button>
            </li>
          ))}
        </ul>
      )}
      <p className="mt-1 text-[0.65rem] text-[var(--muted-foreground)]">
        {signedIn ? 'Your answer is remembered for your next scan of this box, and sent to the catalog to check.' : 'Sign in and the answer is remembered for your next scan.'}
      </p>
    </div>
  )
}

/** The catalog by id, for naming a found code: the copy the page already has, or the one a moment from arriving. */
async function catalogById(): Promise<Map<string, CatalogGame>> {
  try {
    return new Map((await loadJson<CatalogFile>('catalog.json')).games.map((g) => [g.id, g]))
  } catch {
    return new Map()
  }
}

/** A library game as its line carries it, since catalog.json cannot name it. */
function libraryLine(item: LotItem): KnownGame | undefined {
  if (!item.gameId || !item.title) return undefined
  return { id: item.gameId, title: item.title, platform: (item.platform ?? '') as Platform, region: item.gameRegion ?? '', variant: 'none', library: true }
}

/** How long a box waits for the reader's own pairings before it is looked up without them. */
const PAIRS_WAIT_MS = 3000

/**
 * A latch that opens once. A wait on it ends when it opens, or after at most
 * ms, and then opens it: one slow account costs the first box the wait, not
 * every box after it.
 */
function gate() {
  let open = () => {}
  const opened = new Promise<void>((resolve) => {
    open = resolve
  })
  return {
    open: () => open(),
    wait: (ms: number) => {
      const timer = setTimeout(open, ms)
      return opened.then(() => clearTimeout(timer))
    },
  }
}

