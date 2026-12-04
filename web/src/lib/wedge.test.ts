import { afterEach, describe, expect, it, vi } from 'vitest'
import { createWedge, isEditable, readerSeen, rememberReader } from './wedge'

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

  it('drops the run on any other key', () => {
    const onCode = vi.fn()
    const w = createWedge(onCode)
    type(w.feed, [...UPC.slice(0, 6), 'a', ...UPC.slice(6), 'Enter'], 10)
    expect(onCode).not.toHaveBeenCalled()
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
