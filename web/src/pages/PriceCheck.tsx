import { Suspense, lazy, useCallback, useEffect, useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { Camera, CircleCheck, TriangleAlert } from 'lucide-react'
import { useAccount } from '@/lib/account'
import { formatBarcode, lookupBarcode, normalizeBarcode, type BarcodeIndexFile, type ScannedFile } from '@/lib/barcode'
import { LANDED_FACTOR, useCurrency } from '@/lib/currency'
import { useJson } from '@/lib/data'
import { download } from '@/lib/export'
import { formatDate, money } from '@/lib/format'
import { today } from '@/lib/day'
import { importFresh } from '@/lib/lazy'
import { askingFor, lineFor, loadLot, lotCSV, saveLot, totals, type LotItem } from '@/lib/pricecheck'
import { usePriceIndex } from '@/lib/prices'
import { rank } from '@/lib/search'
import { CONDITIONS, CONDITION_LABELS, EDITION_LABELS, PLATFORM_SHORT, type CatalogFile, type CatalogGame } from '@/lib/types'
import type { ScanDeps } from '@/lib/scanner'
import { createWedge, readerSeen, rememberReader, useWedge } from '@/lib/wedge'
import { macButton, macField } from '@/components/mac'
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
  const barcodes = useJson<BarcodeIndexFile>('barcodes.json')
  const { index } = usePriceIndex()
  const [lot, setLot] = useState<LotItem[]>(loadLot)
  const [typed, setTyped] = useState('')
  const [notice, setNotice] = useState<string | null>(null)
  const [pairs, setPairs] = useState<Map<string, string>>(new Map())
  const [params, setParams] = useSearchParams()
  const [cameraOpen, setCameraOpen] = useState(false)
  const [reader, setReader] = useState(readerSeen)

  useEffect(() => saveLot(lot), [lot])

  // The barcodes this person taught by hand hold for them before anyone else.
  const signedIn = account.status === 'signed-in'
  const { barcodePairs } = account
  useEffect(() => {
    if (!signedIn) return
    let live = true
    void barcodePairs().then((list) => {
      if (live) setPairs(new Map(list.map((p) => [p.code, p.game_id])))
    })
    return () => {
      live = false
    }
  }, [signedIn, barcodePairs])

  const byId = useMemo(
    () => new Map<string, CatalogGame>(catalog.status === 'ready' ? catalog.data.games.map((g) => [g.id, g]) : []),
    [catalog],
  )
  const ready = catalog.status === 'ready' && barcodes.status === 'ready'

  const { requestLookup } = account
  const add = useCallback(
    (code: string) => {
      const hit = lookupBarcode(code, barcodes.status === 'ready' ? barcodes.data : null, pairs)
      const line = lineFor(code, hit, hit ? byId.get(hit.id)?.region : undefined, nextKey())
      setLot((l) => [line, ...l])
      if (hit) {
        setNotice(null)
        return
      }
      const shown = formatBarcode(code)
      if (!signedIn) {
        setNotice(`${shown} is not in the catalog yet. Pick the game below to price it; signed in, an unknown box is also looked up for everyone.`)
        return
      }
      // The box is queued for the scheduled lookup; nobody's phone calls eBay.
      setNotice(`${shown} is not in the catalog yet. Pick the game below to price it now.`)
      void requestLookup(code).then((queued) => {
        if (queued) setNotice(`${shown} is not in the catalog yet: it is queued to be looked up on eBay with the next update (twice a day), and then it scans by itself, for everyone. Pick the game below to price it now.`)
      })
    },
    [barcodes, pairs, byId, signedIn, requestLookup],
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
        if (ready && !windowOpen) add(code)
      },
      [add, markReader, ready, windowOpen],
    ),
  )
  // In the field, the form adds the code on Enter; this only notices the speed.
  const fieldWedge = useMemo(() => createWedge(markReader), [markReader])

  // A scan anywhere else on the site arrives as ?code=.
  useEffect(() => {
    const code = params.get('code')
    if (!code || !ready) return
    const clean = normalizeBarcode(code)
    if (clean) add(clean)
    setParams(
      (p) => {
        p.delete('code')
        return p
      },
      { replace: true },
    )
  }, [params, setParams, add, ready])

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

  const update = (key: string, patch: Partial<LotItem>) => setLot((l) => l.map((i) => (i.key === key ? { ...i, ...patch } : i)))

  const lines = lot.map((item) => {
    const game = item.gameId ? byId.get(item.gameId) : undefined
    const asking = askingFor(item, index)
    // Another release than the entry prices: the entry's figure, for reference only.
    const reference = item.gameId && item.region !== null ? (index.get(item.gameId)?.prices[item.condition] ?? null) : null
    return { item, game, asking, reference }
  })
  const sum = totals(lines.map((l) => l.asking))
  // Why a code is unknown, when the lookup already tried: read only once a
  // line needs it.
  const unknown = lines.some((l) => !l.game)
  const scannedFile = useJson<ScannedFile>(unknown ? 'scanned.json' : null)
  const lookedUp = scannedFile.status === 'ready' ? scannedFile.data.codes : {}
  const reais = currency.shown === 'BRL'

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
              placeholder="0 83717 20025 3"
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
            <Figure label="Asking today" value={money(sum.asking)} strong />
            {reais && sum.asking > 0 && <Figure label="Landed from the US" value={money(Math.round(sum.asking * LANDED_FACTOR))} />}
            <p className="eyebrow pb-1">
              {sum.priced} of {lines.length} priced
            </p>
            <span className="ml-auto flex gap-2">
              <button type="button" className={macButton} onClick={exportList}>
                Download list
              </button>
              <button type="button" className={macButton} onClick={() => setLot([])}>
                Clear
              </button>
            </span>
          </div>

          <ul className="divide-y-2 divide-dotted divide-[var(--input)]">
            {lines.map(({ item, game, asking, reference }) => (
              <li key={item.key} className="py-3">
                {game ? (
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div className="min-w-0">
                      <Link to={`/g/${game.id}`} className="text-xs font-semibold hover:text-[var(--primary)]">
                        {game.title}
                      </Link>
                      <p className="eyebrow mt-0.5">
                        {PLATFORM_SHORT[game.platform]}
                        {item.edition && ` · ${EDITION_LABELS[item.edition]}`}
                        {item.region && ` · ${item.region} box`}
                        {item.code && ` · ${formatBarcode(item.code)}`}
                        {game.shelf_only && ' · priced weekly'}
                      </p>
                    </div>
                    <div className="flex" role="group" aria-label={`Condition of ${game.title}`}>
                      {CONDITIONS.map((c) => (
                        <button key={c} type="button" aria-pressed={item.condition === c} className={toggle(item.condition === c)} onClick={() => update(item.key, { condition: c })}>
                          {CONDITION_LABELS[c]}
                        </button>
                      ))}
                    </div>
                  </div>
                ) : (
                  <Unknown
                    code={item.code}
                    tried={item.code ? lookedUp[item.code] : undefined}
                    games={catalog.status === 'ready' ? catalog.data.games : []}
                    onPick={(g) => {
                      update(item.key, { gameId: g.id, region: lineFor(item.code ?? '', null, g.region, item.key).region })
                      setNotice(null)
                      if (signedIn && item.code) {
                        void account.saveBarcodePair(item.code, g.id)
                        setPairs((p) => new Map(p).set(item.code!, g.id))
                      }
                    }}
                    signedIn={signedIn}
                  />
                )}

                {game && (
                  <div className="mt-2 flex flex-wrap items-end justify-between gap-3">
                    <Figure
                      label="Asking today"
                      value={asking !== null ? money(asking) : reference !== null ? `— (${game.region} ${money(reference)})` : '—'}
                      note={
                        asking !== null && reais
                          ? `landed ≈ ${money(Math.round(asking * LANDED_FACTOR))}`
                          : reference !== null
                            ? `the ${game.region} release's price, for reference`
                            : undefined
                      }
                    />
                    <span className="flex flex-wrap gap-2">
                      {signedIn && (
                        <button
                          type="button"
                          className={macButton}
                          onClick={() =>
                            void account
                              .addCopy(game.id, item.condition, { barcode: item.code, edition: item.edition, region: item.region })
                              .then((row) => row && setNotice(`${game.title} is on your shelf.`))
                          }
                        >
                          Add to my shelf
                        </button>
                      )}
                      <button type="button" className={macButton} onClick={() => setLot((l) => l.filter((i) => i.key !== item.key))} aria-label={`Remove ${game.title} from the counter`}>
                        Remove
                      </button>
                    </span>
                  </div>
                )}
              </li>
            ))}
          </ul>
          <p className="eyebrow mt-3">
            Asking prices of active eBay US listings at each copy&apos;s condition, not sales, and not a Brazilian price. The list stays in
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

/** A code the catalog does not know: search the catalog by name and say which game the box is. */
function Unknown({
  code,
  tried,
  games,
  onPick,
  signedIn,
}: {
  code: string | null
  tried?: ScannedFile['codes'][string]
  games: CatalogGame[]
  onPick: (g: CatalogGame) => void
  signedIn: boolean
}) {
  const [query, setQuery] = useState('')
  const hits = query.trim() ? rank(query, games, 6) : []
  return (
    <div>
      <p className="text-xs font-semibold">{code ? formatBarcode(code) : 'Unknown'} · not in the catalog yet</p>
      {tried?.status === 'unresolved' && (
        <p className="eyebrow mt-0.5">
          Looked up on {formatDate(tried.checked)}: {tried.reason}
          {tried.product && ` (eBay says: ${tried.product})`}
        </p>
      )}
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
          {hits.map(({ item: g }) => (
            <li key={g.id}>
              <button type="button" className="text-left text-xs underline" onClick={() => onPick(g)}>
                {g.title} · {PLATFORM_SHORT[g.platform]}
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
