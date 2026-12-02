import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useAccount } from '@/lib/account'
import { formatBarcode, lookupBarcode, normalizeBarcode, type BarcodeIndexFile } from '@/lib/barcode'
import { LANDED_FACTOR, activeRate, dollarSign, useCurrency } from '@/lib/currency'
import { useJson } from '@/lib/data'
import { money, parseMoney, pct } from '@/lib/format'
import {
  lineFor,
  loadLot,
  loadSettings,
  margin,
  saveLot,
  saveSettings,
  totals,
  type CheckSettings,
  type LotItem,
} from '@/lib/pricecheck'
import { usePriceIndex } from '@/lib/prices'
import { rank } from '@/lib/search'
import { CONDITIONS, CONDITION_LABELS, EDITION_LABELS, PLATFORM_SHORT, type CatalogFile, type CatalogGame } from '@/lib/types'
import { useWedge } from '@/lib/wedge'
import { macButton, macField } from '@/components/mac'
import { Window } from '@/components/Window'

const toggle = (active: boolean) =>
  `press border-2 border-[var(--border)] px-2 py-0.5 text-[0.65rem] font-semibold ${
    active ? 'bevel-in bg-[var(--accent)] text-[var(--accent-foreground)]' : 'bevel bg-[var(--secondary)]'
  }`

/** Cents of a dollar for an amount typed in the currency on screen; null when it is not an amount. */
function typedToCents(text: string): number | null {
  const cents = parseMoney(text)
  if (cents === null) return null
  return Math.round(cents / (activeRate() ?? 1))
}

/** Cents of a dollar shown as a plain amount in the currency on screen, for a field to edit. */
function centsToTyped(cents: number | null): string {
  if (cents === null) return ''
  return ((cents * (activeRate() ?? 1)) / 100).toFixed(2)
}

let seq = 0
const nextKey = () => `line-${Date.now().toString(36)}-${++seq}`

/**
 * The counter. A barcode reader in keyboard mode, or the digits typed by
 * hand, puts each box on a list with what it asks today, what the sale
 * leaves after fees, and the most to pay for the margin wanted. Built for a
 * table at a fair as much as for a shop: it works signed out and offline,
 * and nothing leaves the browser unless a signed-in person adds a copy to
 * their shelf or teaches the catalog a barcode.
 */
export function PriceCheck() {
  const account = useAccount()
  const currency = useCurrency()
  const catalog = useJson<CatalogFile>('catalog.json')
  const barcodes = useJson<BarcodeIndexFile>('barcodes.json')
  const { index } = usePriceIndex()
  const [lot, setLot] = useState<LotItem[]>(loadLot)
  const [settings, setSettings] = useState<CheckSettings>(loadSettings)
  const [typed, setTyped] = useState('')
  const [notice, setNotice] = useState<string | null>(null)
  const [pairs, setPairs] = useState<Map<string, string>>(new Map())
  const inputRef = useRef<HTMLInputElement>(null)
  const [params, setParams] = useSearchParams()

  useEffect(() => saveLot(lot), [lot])
  useEffect(() => saveSettings(settings), [settings])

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

  const add = useCallback(
    (code: string) => {
      const index = barcodes.status === 'ready' ? barcodes.data : null
      const hit = lookupBarcode(code, index, pairs)
      const line = lineFor(code, hit, hit ? byId.get(hit.id)?.region : undefined, nextKey())
      setLot((l) => [line, ...l])
      setNotice(hit ? null : `${formatBarcode(code)} is not in the catalog yet. Pick the game below to price it.`)
    },
    [barcodes, pairs, byId],
  )

  // A reader pointed at the page while no field has the cursor still lands here.
  useWedge(add, ready)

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
    const sale = item.gameId ? (index.get(item.gameId)?.prices[item.condition] ?? null) : null
    // A box of another release than its entry prices has no price of its own here.
    const comparable = item.region === null
    return { item, game: item.gameId ? byId.get(item.gameId) : undefined, margin: margin(comparable ? sale : null, settings, item.buy), reference: comparable ? null : sale, buy: item.buy }
  })
  const sum = totals(lines)
  const sign = dollarSign()

  return (
    <div className="space-y-4">
      <Window title="Price check" stripe order={0}>
        <form onSubmit={submit} className="flex flex-wrap items-end gap-3">
          <label className="min-w-0 flex-1">
            <span className="eyebrow mb-1.5 block">Scan or type a barcode</span>
            <input
              ref={inputRef}
              autoFocus
              type="text"
              inputMode="numeric"
              autoComplete="off"
              value={typed}
              onChange={(e) => {
                setTyped(e.target.value)
                setNotice(null)
              }}
              aria-label="Barcode"
              placeholder="0 83717 20025 3"
              className={`${macField} tabular w-full text-base`}
            />
          </label>
          <button type="submit" className={macButton}>
            Add
          </button>
        </form>
        <p className="mt-2 text-[0.7rem] text-[var(--muted-foreground)]">
          A Bluetooth or USB barcode reader in keyboard mode works here and anywhere on the site: scan a box and it joins the
          list. On a phone, the camera scanner is under File ▸ Scan Barcode.
        </p>
        {notice && (
          <p role="status" className="mt-2 text-xs font-semibold">
            {notice}
          </p>
        )}

        <div className="mt-4 grid grid-cols-3 gap-3 border-t-2 border-dotted border-[var(--input)] pt-3">
          <NumberSetting
            label="Fees, % of sale"
            value={settings.feePct}
            onChange={(feePct) => setSettings((s) => ({ ...s, feePct: Math.min(100, feePct) }))}
            hint="Commission and payment fee"
          />
          <label className="block">
            <span className="eyebrow mb-1.5 block">Costs per item</span>
            <MoneyInput
              value={settings.fixedCents}
              sign={currency.shown === 'BRL' ? 'R$' : '$'}
              onCommit={(c) => setSettings((s) => ({ ...s, fixedCents: c ?? 0 }))}
              label="Costs per item"
            />
            <span className="mt-1 block text-[0.65rem] text-[var(--muted-foreground)]">Shipping you pay, packaging</span>
          </label>
          <NumberSetting
            label="Margin wanted, %"
            value={settings.marginPct}
            onChange={(marginPct) => setSettings((s) => ({ ...s, marginPct }))}
            hint="Over what you pay"
          />
        </div>
      </Window>

      {lines.length > 0 && (
        <Window title={`On the counter · ${lines.length}`} order={1}>
          <div className="mb-3 flex flex-wrap items-end gap-x-6 gap-y-2">
            <Figure label="Asking today" value={money(sum.sale)} />
            <Figure label="Pay at most" value={money(sum.maxBuy)} strong />
            {sum.compared > 0 && (
              <>
                <Figure label="Asked of you" value={money(sum.buy)} />
                <Figure label="Profit" value={money(sum.profit)} />
              </>
            )}
            <p className="eyebrow pb-1">
              {sum.priced} of {lines.length} priced
            </p>
            <button type="button" className={`${macButton} ml-auto`} onClick={() => setLot([])}>
              Clear
            </button>
          </div>

          <ul className="divide-y-2 divide-dotted divide-[var(--input)]">
            {lines.map(({ item, game, margin: m, reference }) => (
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
                  <div className="mt-2 grid grid-cols-2 gap-x-4 gap-y-2 sm:grid-cols-4">
                    <Figure
                      label="Asking today"
                      value={m.sale !== null ? money(m.sale) : reference !== null ? `— (${game.region} ${money(reference)})` : '—'}
                      note={m.sale !== null && currency.shown === 'BRL' ? `landed ≈ ${money(Math.round(m.sale * LANDED_FACTOR))}` : undefined}
                    />
                    <Figure label="Pay at most" value={money(m.maxBuy)} strong />
                    <label className="block">
                      <span className="eyebrow mb-1 block">Asked of you</span>
                      <MoneyInput value={item.buy} sign={currency.shown === 'BRL' ? 'R$' : '$'} onCommit={(c) => update(item.key, { buy: c })} label={`Asked for ${game.title}`} />
                    </label>
                    <Figure
                      label="Profit"
                      value={m.profit === null ? '—' : money(m.profit)}
                      note={m.marginPct === null ? undefined : `${pct(m.marginPct)} on cost`}
                    />
                  </div>
                )}

                <div className="mt-2 flex flex-wrap gap-2">
                  {game && signedIn && (
                    <button
                      type="button"
                      className={macButton}
                      onClick={() =>
                        void account
                          .addCopy(game.id, item.condition, {
                            barcode: item.code,
                            edition: item.edition,
                            region: item.region,
                            paid_cents: item.buy,
                            quiet: true,
                          })
                          .then((row) => row && setNotice(`${game.title} is on your shelf.`))
                      }
                    >
                      Add to my shelf
                    </button>
                  )}
                  <button type="button" className={macButton} onClick={() => setLot((l) => l.filter((i) => i.key !== item.key))} aria-label={`Remove ${game?.title ?? item.code} from the counter`}>
                    Remove
                  </button>
                </div>
              </li>
            ))}
          </ul>
          <p className="eyebrow mt-3">
            Asking prices of active eBay US listings at each copy&apos;s condition, not sales; fields take {sign === 'US$' ? 'reais' : 'dollars'} and
            the list stays in this browser. No Brazilian source yet.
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

function NumberSetting({ label, value, onChange, hint }: { label: string; value: number; onChange: (n: number) => void; hint: string }) {
  const [text, setText] = useState(String(value))
  return (
    <label className="block">
      <span className="eyebrow mb-1.5 block">{label}</span>
      <input
        type="text"
        inputMode="decimal"
        value={text}
        onChange={(e) => setText(e.target.value)}
        onBlur={() => {
          const n = Number(text.replace(',', '.'))
          if (Number.isFinite(n) && n >= 0) onChange(n)
          else setText(String(value))
        }}
        aria-label={label}
        className={`${macField} tabular w-full text-right`}
      />
      <span className="mt-1 block text-[0.65rem] text-[var(--muted-foreground)]">{hint}</span>
    </label>
  )
}

/** An amount in the currency on screen, committed on blur or Enter as cents of a dollar. */
function MoneyInput({ value, sign, onCommit, label }: { value: number | null; sign: string; onCommit: (cents: number | null) => void; label: string }) {
  const [text, setText] = useState(centsToTyped(value))
  function commit() {
    if (!text.trim()) return onCommit(null)
    const cents = typedToCents(text)
    if (cents === null) setText(centsToTyped(value))
    else onCommit(cents)
  }
  return (
    <span className="flex items-center gap-1">
      <span className="text-xs text-[var(--muted-foreground)]" aria-hidden>
        {sign}
      </span>
      <input
        type="text"
        inputMode="decimal"
        value={text}
        onChange={(e) => setText(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault()
            e.currentTarget.blur()
          }
        }}
        aria-label={label}
        placeholder="—"
        className={`${macField} tabular w-full text-right`}
      />
    </span>
  )
}

/** A code the catalog does not know: search the catalog by name and say which game the box is. */
function Unknown({ code, games, onPick, signedIn }: { code: string | null; games: CatalogGame[]; onPick: (g: CatalogGame) => void; signedIn: boolean }) {
  const [query, setQuery] = useState('')
  const hits = query.trim() ? rank(query, games, 6) : []
  return (
    <div>
      <p className="text-xs font-semibold">{code ? formatBarcode(code) : 'Unknown'} · not in the catalog yet</p>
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
