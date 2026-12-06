import { useEffect, useRef } from 'react'
import { normalizeBarcode } from '@/lib/barcode'

/*
  The cheap Bluetooth and USB barcode readers sold for shops are keyboards
  as far as the computer is concerned ("HID" or "keyboard wedge" mode): a
  scan types the digits under the bars and presses Enter. No driver, no
  permission and no camera, on a laptop, an Android phone or an iPhone.

  Telling a scan from a person typing is a matter of speed, taken over the
  whole run rather than key by key. A reader over a cable or its own
  receiver sends keys a few milliseconds apart; over Bluetooth they come in
  pairs about every 33 ms, and now and then one is held back to 85 ms (a
  Shawty S2001, measured 2026-12-05). A person typing digits averages 80 ms
  a key and up. So a run of digits whose keys average under sixty
  milliseconds and that ends in Enter (or Tab, which some readers send
  instead) is a barcode, and anything slower is a person, whose keys go on
  to wherever they were going. Only a pause no reader makes breaks a run.
*/

/** The slowest average pace of one scan, per key. Readers average 2 to 30 ms; people, 80 ms and up. */
export const SCAN_GAP_MS = 60

/** A pause between two keys that starts a new run: longer than any reader leaves inside one scan. */
export const SCAN_PAUSE_MS = 250

/** Fewer digits than a UPC-E is not a product barcode. */
const MIN_DIGITS = 8

export interface Wedge {
  /** Feeds one key; true when it ended a scan, so the caller can keep Enter from also submitting a form. */
  feed(key: string, at: number): boolean
}

/** A detector that calls onCode with the 13-digit form of each scan it recognises. */
export function createWedge(onCode: (code: string) => void, gapMs = SCAN_GAP_MS): Wedge {
  let digits = ''
  let start = -Infinity
  let last = -Infinity
  return {
    feed(key, at) {
      const together = at - last <= SCAN_PAUSE_MS
      if (/^\d$/.test(key)) {
        // A run starts at its first digit: after a pause, a scan, or any other key.
        if (!together || digits === '') {
          digits = ''
          start = at
        }
        digits += key
        last = at
        return false
      }
      // One interval per digit: from the first digit to the Enter that closes the run.
      const quick = together && (at - start) / digits.length <= gapMs
      if ((key === 'Enter' || key === 'Tab') && quick && digits.length >= MIN_DIGITS) {
        const code = normalizeBarcode(digits)
        digits = ''
        if (code) {
          onCode(code)
          return true
        }
        return false
      }
      digits = ''
      return false
    },
  }
}

/** Whether a key is going into something a person types in, where a reader's keys are theirs to handle. */
export function isEditable(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false
  if (target.isContentEditable) return true
  const tag = target.tagName
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT'
}

/**
 * Listens for a barcode reader anywhere on the page while enabled. Keys
 * aimed at a text field are left alone: a field that wants a barcode reads
 * the typed digits and the Enter itself, the way every form already does.
 */
export function useWedge(onCode: (code: string) => void, enabled = true): void {
  const handler = useRef(onCode)
  useEffect(() => {
    handler.current = onCode
  }, [onCode])

  useEffect(() => {
    if (!enabled) return
    const wedge = createWedge((code) => handler.current(code))
    const onKey = (e: KeyboardEvent) => {
      if (e.ctrlKey || e.metaKey || e.altKey || isEditable(e.target)) return
      if (wedge.feed(e.key, e.timeStamp)) e.preventDefault()
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [enabled])
}

const READER_KEY = 'retroheat-reader-seen'

/**
 * Whether a barcode reader has scanned in this browser. A reader in keyboard
 * mode is a keyboard, so the page cannot see one plugged in or paired; it
 * only knows one is there once a scan arrives faster than a hand types.
 */
export function readerSeen(): boolean {
  try {
    return localStorage.getItem(READER_KEY) !== null
  } catch {
    return false
  }
}

export function rememberReader(): void {
  try {
    localStorage.setItem(READER_KEY, new Date().toISOString())
  } catch {
    // The page still knows for this visit.
  }
}
