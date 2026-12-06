import { renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createWedge, isEditable, readerSeen, rememberReader, useWedge } from './wedge'

/** Types keys as a reader would: one every `gap` ms, starting at `start`. */
function type(feed: (k: string, t: number) => boolean, keys: string[], gap: number, start = 1000): boolean[] {
  return keys.map((k, i) => feed(k, start + i * gap))
}

const UPC = '000001000016'.split('')

describe('createWedge', () => {
  it('reads a fast run of digits ending in Enter as a barcode, in its 13-digit form', () => {
    const onCode = vi.fn()
    const w = createWedge(onCode)
    const ended = type(w.feed, [...UPC, 'Enter'], 12)
    expect(onCode).toHaveBeenCalledWith('0000001000016')
    // Only the Enter that closed the scan is reported, so a form does not also submit.
    expect(ended.at(-1)).toBe(true)
    expect(ended.slice(0, -1).every((e) => !e)).toBe(true)
  })

  it('takes Tab as the end of a scan too, as some readers are set to send', () => {
    const onCode = vi.fn()
    const w = createWedge(onCode)
    type(w.feed, ['4', '9', '0', '2', '3', '7', '0', '5', '0', '4', '7', '2', '9', 'Tab'], 8)
    expect(onCode).toHaveBeenCalledTimes(1)
  })

  it('leaves a person typing alone', () => {
    const onCode = vi.fn()
    const w = createWedge(onCode)
    const ended = type(w.feed, [...UPC, 'Enter'], 140)
    expect(onCode).not.toHaveBeenCalled()
    expect(ended.every((e) => !e)).toBe(true)
  })

  it('ignores a run too short to be a product code, and a code whose check digit fails', () => {
    const onCode = vi.fn()
    const w = createWedge(onCode)
    type(w.feed, ['1', '2', '3', '4', 'Enter'], 10)
    type(w.feed, ['0', '8', '3', '7', '1', '7', '2', '0', '0', '2', '5', '9', 'Enter'], 10, 5000)
    expect(onCode).not.toHaveBeenCalled()
  })

  it('starts over when a slow key breaks the run, and reads the next scan cleanly', () => {
    const onCode = vi.fn()
    const w = createWedge(onCode)
    w.feed('7', 0)
    // A pause, then a real scan: the stray digit is not glued to its front.
    type(w.feed, [...UPC, 'Enter'], 10, 2000)
    expect(onCode).toHaveBeenCalledWith('0000001000016')
    type(w.feed, [...UPC, 'Enter'], 10, 9000)
    expect(onCode).toHaveBeenCalledTimes(2)
  })

  /*
    Two scans as a Shawty S2001 sent them over Bluetooth (2026-12-05): keys
    in pairs every ~33 ms, with one key now and then held back to 66 or
    85 ms. A limit on the single slowest gap dropped both.
  */
  const BLUETOOTH_PACES = [
    [84.6, 2, 29.8, 34.9, 0.7, 30.8, 32.5, 0.7, 33.3, 33.7, 0.1, 34],
    [56.1, 32.5, 33.5, 0.4, 32.5, 12.7, 29.6, 31.5, 1.2, 33.1, 66, 2],
  ]

  it.each(BLUETOOTH_PACES)("reads a Bluetooth reader's uneven pace (%#)", (...gaps: number[]) => {
    const onCode = vi.fn()
    const w = createWedge(onCode)
    let at = 1000
    const ended = [...UPC, 'Enter'].map((k, i) => w.feed(k, (at += i === 0 ? 0 : gaps[i - 1])))
    expect(onCode).toHaveBeenCalledWith('0000001000016')
    expect(ended.at(-1)).toBe(true)
  })

  it("reads a reader's memory sent back to back, each scan timed on its own", () => {
    const onCode = vi.fn()
    const w = createWedge(onCode)
    const gaps = BLUETOOTH_PACES[0]
    let at = 1000
    for (let scan = 0; scan < 4; scan++) {
      ;[...UPC, 'Enter'].forEach((k, i) => w.feed(k, (at += i === 0 ? 30 : gaps[i - 1])))
    }
    expect(onCode).toHaveBeenCalledTimes(4)
  })

  it('times a scan from its own first digit when another key cut the run just before', () => {
    const onCode = vi.fn()
    const w = createWedge(onCode)
    type(w.feed, ['1', '2', '3', 'Shift'], 200)
    // The scan starts 10 ms after the other key, well inside a reader's pause.
    type(w.feed, [...UPC, 'Enter'], 20, 1610)
    expect(onCode).toHaveBeenCalledWith('0000001000016')
  })

  it('leaves a fast typist alone, even one with a few quick pairs of keys', () => {
    const onCode = vi.fn()
    const w = createWedge(onCode)
    const gaps = [100, 40, 110, 95, 45, 120, 100, 50, 105, 90, 60, 100]
    let at = 1000
    const ended = [...UPC, 'Enter'].map((k, i) => w.feed(k, (at += i === 0 ? 0 : gaps[i - 1])))
    expect(onCode).not.toHaveBeenCalled()
    expect(ended.every((e) => !e)).toBe(true)
  })

  it('drops the run on any other key', () => {
    const onCode = vi.fn()
    const w = createWedge(onCode)
    type(w.feed, [...UPC.slice(0, 6), 'a', ...UPC.slice(6), 'Enter'], 10)
    expect(onCode).not.toHaveBeenCalled()
  })
})

/** Sends keys to the page as a reader does, at its measured Bluetooth pace, from `target`. */
function scan(digits: string, target: EventTarget = document.body): KeyboardEvent {
  const gaps = BLUETOOTH_PACES_FOR_HOOK
  let at = 0
  const send = (key: string) => {
    const e = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true })
    Object.defineProperty(e, 'timeStamp', { value: at })
    target.dispatchEvent(e)
    return e
  }
  digits.split('').forEach((d, i) => {
    send(d)
    at += gaps[i % gaps.length]
  })
  return send('Enter')
}
const BLUETOOTH_PACES_FOR_HOOK = [84.6, 2, 29.8, 34.9, 0.7, 30.8, 32.5, 0.7, 33.3, 33.7, 0.1, 34]

describe('useWedge', () => {
  it('reads a Bluetooth scan anywhere on the page, and keeps its Enter from submitting anything', () => {
    const onCode = vi.fn()
    renderHook(() => useWedge(onCode))
    const enter = scan('000001000016')
    expect(onCode).toHaveBeenCalledWith('0000001000016')
    expect(enter.defaultPrevented).toBe(true)
  })

  it('leaves keys aimed at a field, and keys with a modifier, to whatever they were going to', () => {
    const onCode = vi.fn()
    renderHook(() => useWedge(onCode))
    const input = document.body.appendChild(document.createElement('input'))
    const enter = scan('000001000016', input)
    input.remove()
    const paste = new KeyboardEvent('keydown', { key: 'Enter', metaKey: true, bubbles: true })
    document.body.dispatchEvent(paste)
    expect(onCode).not.toHaveBeenCalled()
    expect(enter.defaultPrevented).toBe(false)
  })

  it('stops listening when disabled or gone, and calls the latest handler while on', () => {
    const first = vi.fn()
    const latest = vi.fn()
    const { rerender, unmount } = renderHook(({ fn, on }) => useWedge(fn, on), { initialProps: { fn: first, on: true } })
    rerender({ fn: latest, on: true })
    scan('000001000016')
    expect(first).not.toHaveBeenCalled()
    expect(latest).toHaveBeenCalledTimes(1)
    rerender({ fn: latest, on: false })
    scan('000001000016')
    unmount()
    scan('000001000016')
    expect(latest).toHaveBeenCalledTimes(1)
  })
})

describe('isEditable', () => {
  it('knows the fields a person types in', () => {
    const input = document.createElement('input')
    const area = document.createElement('textarea')
    const div = document.createElement('div')
    expect(isEditable(input)).toBe(true)
    expect(isEditable(area)).toBe(true)
    expect(isEditable(div)).toBe(false)
    expect(isEditable(null)).toBe(false)
  })
})

describe('a barcode reader seen in this browser', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('is unknown until one scans, and known after', () => {
    localStorage.clear()
    expect(readerSeen()).toBe(false)
    rememberReader()
    expect(readerSeen()).toBe(true)
  })

  it('reads as unknown, and does not throw, where storage is refused', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError')
    })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('denied', 'QuotaExceededError')
    })
    expect(() => rememberReader()).not.toThrow()
    expect(readerSeen()).toBe(false)
  })
})
