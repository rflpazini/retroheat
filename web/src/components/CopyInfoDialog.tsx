import { useEffect, useRef, useState } from 'react'
import { useAccount } from '@/lib/account'
import { formatBarcode } from '@/lib/barcode'
import { useJson } from '@/lib/data'
import { useLibraryGame } from '@/lib/library'
import { parseDay, today } from '@/lib/day'
import { takeReturnFocus } from '@/lib/focus'
import { conditionColor, moneyExact, parseMoney } from '@/lib/format'
import { dollarSign } from '@/lib/currency'
import { DEFAULT_REGION, MAX_SERIAL, REGIONS, isRegion, normalizeSerial, regionFromSerial, type Region } from '@/lib/region'
import { MAX_NOTES, MAX_PAID_CENTS, type CopyPatch } from '@/lib/shelf'
import {
  CONDITIONS,
  CONDITION_LABELS,
  EDITIONS,
  EDITION_LABELS,
  PLATFORM_SHORT,
  type Condition,
  type Edition,
  type GameDetail,
} from '@/lib/types'
import { defaultRing, macButton, macField } from '@/components/mac'
import { MacCheckbox } from '@/components/MacCheckbox'

const toggle = (active: boolean) =>
  `press border-2 border-[var(--border)] px-3 py-1 text-xs font-semibold ${
    active ? 'bevel-in bg-[var(--accent)] text-[var(--accent-foreground)]' : 'bevel bg-[var(--secondary)]'
  }`

const money = (cents: number | null | undefined) => (cents == null ? '' : (cents / 100).toFixed(2))

/**
 * Get Info on one copy: everything the shelf knows about it in one window,
 * the way the Finder put a file's facts behind ⌘I. Condition, what it cost
 * and when, a note, and whether it has been sold, for how much and on what
 * day. One write on Save, nothing on Cancel. Built like the paid window: it
 * opens from a row's menu, and a menu's focus restore fights a dialog
 * primitive's focus trap.
 */
export function CopyInfoDialog({ copyId, sell, onClose }: { copyId: string; sell: boolean; onClose: () => void }) {
  const account = useAccount()
  const copy = account.collection.status === 'ready' ? account.collection.data.get(copyId) : undefined
  const detail = useJson<GameDetail>(copy ? `games/${copy.game_id}.json` : null)
  // A library game has no file of its own; the library names it, and says its region.
  const library = useLibraryGame(copy && detail.status === 'error' ? copy.game_id : null)
  const firstRef = useRef<HTMLButtonElement>(null)
  const restoreRef = useRef<Element | null>(null)

  const [condition, setCondition] = useState<Condition>(copy?.condition ?? 'cib')
  const [edition, setEdition] = useState<Edition | null>(copy?.edition ?? null)
  const [region, setRegion] = useState<Region | null>(copy?.region ?? null)
  const [serial, setSerial] = useState(copy?.serial ?? '')
  const [paid, setPaid] = useState(money(copy?.paid_cents))
  const [acquired, setAcquired] = useState(copy?.acquired_on ?? '')
  const [notes, setNotes] = useState(copy?.notes ?? '')
  const [sold, setSold] = useState(sell || copy?.sold_on != null)
  const [soldFor, setSoldFor] = useState(money(copy?.sold_cents))
  const [soldOn, setSoldOn] = useState(copy?.sold_on ?? (sell ? today() : ''))
  const [problem, setProblem] = useState<string | null>(null)

  useEffect(() => {
    restoreRef.current = takeReturnFocus() ?? document.activeElement
    const frame = requestAnimationFrame(() => firstRef.current?.focus())
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    }
    document.addEventListener('keydown', onKey)
    return () => {
      cancelAnimationFrame(frame)
      document.removeEventListener('keydown', onKey)
      if (restoreRef.current instanceof HTMLElement && restoreRef.current.isConnected) restoreRef.current.focus()
    }
  }, [onClose])

  if (!copy) return null
  const game = detail.status === 'ready' ? detail.data : library.game
  const title = game?.title ?? copy.game_id
  const editions = copy.edition !== undefined
  // A store from before 0007 has no region or serial; neither is offered there.
  const regions = copy.region !== undefined
  const entryRegion: Region = isRegion(game?.region) ? game.region : DEFAULT_REGION
  const otherRelease = region !== null && region !== entryRegion
  // The fields ask for dollars whatever the page shows: the shelf stores dollars.
  const dollar = dollarSign()

  // A serial names its market; typed for a copy with no region yet, it
  // answers the region too, unless it names the entry's own release.
  function readSerial() {
    const s = normalizeSerial(serial)
    if (!s) return
    setSerial(s)
    const r = regionFromSerial(s)
    if (r && region === null && r !== entryRegion) setRegion(r)
  }

  function readMoney(text: string, what: string): number | null | false {
    if (!text.trim()) return null
    const cents = parseMoney(text)
    if (cents === null) {
      setProblem(`Type ${what} like 12.50, or leave it empty.`)
      return false
    }
    if (cents > MAX_PAID_CENTS) {
      setProblem(`That is more than the shelf can record (${moneyExact(MAX_PAID_CENTS)}).`)
      return false
    }
    return cents
  }

  function readDay(text: string): string | null | false {
    if (!text.trim()) return null
    const day = parseDay(text)
    if (day === null) {
      setProblem('Type the day as YYYY-MM-DD.')
      return false
    }
    return day
  }

  async function save(e: React.FormEvent) {
    e.preventDefault()
    const paidCents = readMoney(paid, 'what you paid')
    if (paidCents === false) return
    const acquiredOn = readDay(acquired)
    if (acquiredOn === false) return
    if (notes.length > MAX_NOTES) {
      setProblem(`Notes hold ${MAX_NOTES} characters; these are ${notes.length}.`)
      return
    }
    const serialCode = serial.trim() ? normalizeSerial(serial) : null
    if (serial.trim() && !serialCode) {
      setProblem('Type the serial as the spine prints it, like SLUS-20946 or DOL-GM4J-JPN.')
      return
    }
    let soldCents: number | null = null
    let soldDay: string | null = null
    if (sold) {
      const c = readMoney(soldFor, 'what it sold for')
      if (c === false) return
      soldCents = c
      const d = readDay(soldOn)
      if (d === false) return
      soldDay = d ?? today()
    }
    const patch: CopyPatch = {
      condition,
      paid_cents: paidCents,
      acquired_on: acquiredOn,
      notes: notes.trim() ? notes.trim() : null,
      sold_cents: soldCents,
      sold_on: soldDay,
    }
    // A store from before 0006 has no edition column; the field is not offered there.
    if (editions) patch.edition = edition
    if (regions) {
      // Naming the entry's own region says nothing a missing one does not.
      patch.region = region === entryRegion ? null : region
      patch.serial = serialCode
    }
    onClose()
    await account.updateCopy(copyId, patch)
  }

  return (
    <div className="fixed inset-0 z-[90] flex items-start justify-center p-4 pt-16">
      <div className="absolute inset-0 bg-black/30" onClick={onClose} aria-hidden />
      <div role="dialog" aria-modal="true" aria-labelledby="info-title" className="window animate-window relative w-full max-w-lg">
        <div className="window-title flex items-center justify-center px-2 py-1">
          <span id="info-title" className="window-title-text pixel truncate text-[0.5rem] uppercase">
            {title} Info
          </span>
        </div>

        <form onSubmit={save} className="flex gap-5 p-5">
          <span className="bevel mt-1 flex size-12 shrink-0 items-center justify-center border-2 border-[var(--border)] bg-[var(--secondary)]" aria-hidden>
            <span className="flex size-full flex-col items-center justify-between p-1">
              <span className="h-3 w-5 border border-[var(--border)] bg-[var(--card)]" />
              <span className="h-3 w-8 border border-[var(--border)] bg-[var(--muted)]" />
            </span>
          </span>

          <div className="min-w-0 flex-1 space-y-4">
            <div>
              <p className="pixel text-[0.6rem] leading-relaxed">{title}</p>
              <p className="eyebrow mt-1 flex items-center gap-1.5">
                {game && <span>{PLATFORM_SHORT[game.platform]} ·</span>}
                <span className="size-2 border border-[var(--border)]" style={{ background: conditionColor(condition) }} aria-hidden />
                <span>{CONDITION_LABELS[condition]} copy</span>
              </p>
            </div>

            <div>
              <span className="eyebrow mb-1.5 block">Condition</span>
              <div className="flex" role="group" aria-label="Condition">
                {CONDITIONS.map((c, i) => (
                  <button
                    key={c}
                    ref={i === 0 ? firstRef : undefined}
                    type="button"
                    aria-pressed={condition === c}
                    className={toggle(condition === c)}
                    onClick={() => setCondition(c)}
                  >
                    {CONDITION_LABELS[c]}
                  </button>
                ))}
              </div>
            </div>

            {editions && (
              <div>
                <span className="eyebrow mb-1.5 block">Edition</span>
                {/* The printing: a Greatest Hits box is the same game as the black label, but not the same copy. */}
                <div className="flex flex-wrap" role="group" aria-label="Edition">
                  {[null, ...EDITIONS].map((e) => (
                    <button
                      key={e ?? 'none'}
                      type="button"
                      aria-pressed={edition === e}
                      className={toggle(edition === e)}
                      onClick={() => setEdition(e)}
                    >
                      {e ? EDITION_LABELS[e] : 'Standard'}
                    </button>
                  ))}
                </div>
                {copy.barcode && (
                  <p className="eyebrow mt-1.5">
                    Scanned from <span className="tabular">{formatBarcode(copy.barcode)}</span>
                  </p>
                )}
              </div>
            )}

            {regions && (
              <div className="space-y-3">
                <div>
                  <span className="eyebrow mb-1.5 block">Region</span>
                  {/* The release this copy is. The page's prices are the entry's release; another one is shown aside, not summed. */}
                  <div className="flex flex-wrap" role="group" aria-label="Region">
                    {[null, ...REGIONS.filter((r) => r !== entryRegion)].map((r) => (
                      <button
                        key={r ?? 'entry'}
                        type="button"
                        aria-pressed={region === r || (r === null && region === entryRegion)}
                        className={toggle(region === r || (r === null && region === entryRegion))}
                        onClick={() => setRegion(r)}
                      >
                        {r ?? entryRegion}
                      </button>
                    ))}
                  </div>
                  {otherRelease && (
                    <p className="eyebrow mt-1.5">
                      Prices here are for the {entryRegion} release, so this {region} copy shows one for reference and stays
                      out of the shelf value.
                    </p>
                  )}
                </div>
                <label className="block">
                  <span className="eyebrow mb-1.5 block">Serial</span>
                  <input
                    type="text"
                    value={serial}
                    maxLength={MAX_SERIAL + 4}
                    autoCapitalize="characters"
                    spellCheck={false}
                    onChange={(e) => {
                      setSerial(e.target.value)
                      setProblem(null)
                    }}
                    onBlur={readSerial}
                    aria-label="Serial, as printed on the spine"
                    placeholder="SLUS-20946"
                    className={`${macField} tabular w-full uppercase`}
                  />
                  <span className="mt-1 block text-[0.65rem] text-[var(--muted-foreground)]">
                    On the spine and the disc. It names the region, so typing it can fill the one above.
                  </span>
                </label>
              </div>
            )}

            <div className="grid grid-cols-2 gap-4">
              <label className="block">
                <span className="eyebrow mb-1.5 block">Paid</span>
                <span className="flex items-center gap-1.5">
                  <span className="text-sm text-[var(--muted-foreground)]" aria-hidden>
                    {dollar}
                  </span>
                  <input
                    type="text"
                    inputMode="decimal"
                    value={paid}
                    onChange={(e) => {
                      setPaid(e.target.value)
                      setProblem(null)
                    }}
                    aria-label="Paid, in dollars"
                    placeholder="0.00"
                    className={`${macField} tabular w-full text-right`}
                  />
                </span>
              </label>
              <label className="block">
                <span className="eyebrow mb-1.5 block">Acquired on</span>
                <input
                  type="text"
                  value={acquired}
                  onChange={(e) => {
                    setAcquired(e.target.value)
                    setProblem(null)
                  }}
                  aria-label="Acquired on, as a day"
                  placeholder="YYYY-MM-DD"
                  className={`${macField} tabular w-full`}
                />
              </label>
            </div>

            <label className="block">
              <span className="eyebrow mb-1.5 flex justify-between">
                <span>Notes</span>
                <span className={notes.length > MAX_NOTES ? 'text-[var(--destructive)]' : ''}>
                  {notes.length}/{MAX_NOTES}
                </span>
              </span>
              <textarea
                value={notes}
                onChange={(e) => {
                  setNotes(e.target.value)
                  setProblem(null)
                }}
                aria-label="Notes"
                rows={3}
                placeholder="Where it came from, a serial number, a loan…"
                className={`${macField} w-full resize-y`}
              />
            </label>

            <div className="space-y-3 border-t-2 border-dotted border-[var(--input)] pt-3">
              <MacCheckbox
                checked={sold}
                onChange={(v) => {
                  setSold(v)
                  setProblem(null)
                  if (v && !soldOn) setSoldOn(today())
                }}
              >
                Sold
              </MacCheckbox>
              {sold && (
                <div className="grid grid-cols-2 gap-4">
                  <label className="block">
                    <span className="eyebrow mb-1.5 block">Sold for</span>
                    <span className="flex items-center gap-1.5">
                      <span className="text-sm text-[var(--muted-foreground)]" aria-hidden>
                        {dollar}
                      </span>
                      <input
                        type="text"
                        inputMode="decimal"
                        value={soldFor}
                        onChange={(e) => {
                          setSoldFor(e.target.value)
                          setProblem(null)
                        }}
                        aria-label="Sold for, in dollars"
                        placeholder="0.00"
                        className={`${macField} tabular w-full text-right`}
                      />
                    </span>
                  </label>
                  <label className="block">
                    <span className="eyebrow mb-1.5 block">Sold on</span>
                    <input
                      type="text"
                      value={soldOn}
                      onChange={(e) => {
                        setSoldOn(e.target.value)
                        setProblem(null)
                      }}
                      aria-label="Sold on, as a day"
                      placeholder="YYYY-MM-DD"
                      className={`${macField} tabular w-full`}
                    />
                  </label>
                </div>
              )}
              <p className="text-[0.65rem] text-[var(--muted-foreground)]">
                A sold copy leaves the shelf value and shows under Sold with what it made.
              </p>
            </div>

            {problem && (
              <p role="alert" className="text-xs font-semibold text-[var(--destructive)]">
                {problem}
              </p>
            )}

            <div className="flex items-center justify-end gap-3 pt-1">
              <button type="button" className={macButton} onClick={onClose}>
                Cancel
              </button>
              <span className={defaultRing}>
                <button type="submit" className={macButton}>
                  Save
                </button>
              </span>
            </div>
          </div>
        </form>
      </div>
    </div>
  )
}

/** Mounts the window whenever the provider has a copy to show info on. */
export function AccountCopyInfo() {
  const account = useAccount()
  if (!account.infoCopy) return null
  return (
    <CopyInfoDialog
      key={account.infoCopy.id}
      copyId={account.infoCopy.id}
      sell={account.infoCopy.sell}
      onClose={account.closeInfo}
    />
  )
}
