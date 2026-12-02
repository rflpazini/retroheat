import { useSyncExternalStore } from 'react'

/*
  The boards are in dollars, the currency eBay's listings are in. A visitor
  in Brazil can read them in reais: the collector publishes the day's PTAX
  (the Banco Central's reference rate) in meta.json, and the money formatters
  multiply at display time. Nothing stored changes: a copy's paid price stays
  in dollars and the history stays in cents of a dollar, so switching back is
  free and a rate that moves does not rewrite anyone's shelf.
*/

export type Currency = 'USD' | 'BRL'

/** meta.json's fx: one dollar in reais, the day of the quote, and who said so. */
export interface FxRate {
  usd_brl: number
  date: string
  source: string
}

/**
 * What a game bought in the US costs once it is in Brazil, as a multiple of
 * its price there: US shipping and a forwarder, international freight, the
 * 60% import duty and ICMS charged on top of the duty. An estimate for a
 * typical single game, written out in METHODOLOGY.md; a heavy box or a
 * consolidated parcel lands differently.
 */
export const LANDED_FACTOR = 1.95

const KEY = 'retroheat-currency'

function stored(): Currency {
  try {
    return localStorage.getItem(KEY) === 'BRL' ? 'BRL' : 'USD'
  } catch {
    return 'USD'
  }
}

let chosen: Currency = stored()
let rate: FxRate | null = null
const listeners = new Set<() => void>()
const emit = () => listeners.forEach((l) => l())

function usable(r: FxRate | null | undefined): r is FxRate {
  return r != null && Number.isFinite(r.usd_brl) && r.usd_brl > 0
}

/** Hands the formatters the rate meta.json published; null when it published none. */
export function setRate(r: FxRate | null | undefined): void {
  const next = usable(r) ? r : null
  if (next?.usd_brl === rate?.usd_brl && next?.date === rate?.date) return
  rate = next
  emit()
}

export function setCurrency(c: Currency): void {
  if (c === chosen) return
  chosen = c
  try {
    localStorage.setItem(KEY, c)
  } catch {
    // Private browsing; the choice lasts until the tab closes.
  }
  emit()
}

/**
 * The currency prices are shown in right now. Reais need a rate: chosen
 * before meta.json has loaded, or on a site that has never read one, the
 * page stays in dollars rather than inventing a conversion.
 */
export function shownCurrency(): Currency {
  return chosen === 'BRL' && rate ? 'BRL' : 'USD'
}

/** Reais per dollar when prices are shown in reais, otherwise null. */
export function activeRate(): number | null {
  return shownCurrency() === 'BRL' ? rate!.usd_brl : null
}

export function currentRate(): FxRate | null {
  return rate
}

interface CurrencyState {
  chosen: Currency
  shown: Currency
  rate: FxRate | null
}

let snapshot: CurrencyState = { chosen, shown: shownCurrency(), rate }

function getSnapshot(): CurrencyState {
  const shown = shownCurrency()
  if (snapshot.chosen !== chosen || snapshot.shown !== shown || snapshot.rate !== rate) {
    snapshot = { chosen, shown, rate }
  }
  return snapshot
}

function subscribe(l: () => void): () => void {
  listeners.add(l)
  return () => listeners.delete(l)
}

/** The currency choice, for the components that offer it or re-render on it. */
export function useCurrency(): CurrencyState & { set: (c: Currency) => void } {
  const s = useSyncExternalStore(subscribe, getSnapshot, getSnapshot)
  return { ...s, set: setCurrency }
}

/** For tests: back to dollars with no rate. */
export function resetCurrency(): void {
  chosen = 'USD'
  rate = null
  emit()
}

/**
 * The sign a price field shows. Fields ask for and store dollars whatever the
 * page shows, so with reais on screen they say US$ rather than a bare $ that
 * would read as the same currency as everything around them.
 */
export function dollarSign(): string {
  return shownCurrency() === 'BRL' ? 'US$' : '$'
}
