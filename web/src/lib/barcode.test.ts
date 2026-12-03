import { describe, expect, it } from 'vitest'
import { expandUPCE, formatBarcode, lookupBarcode, normalizeBarcode, type BarcodeIndexFile } from './barcode'

const index: BarcodeIndexFile = {
  as_of: '2026-10-08T00:00:00Z',
  codes: {
    '0000001000016': { id: 'silent-hill-2-ps2' },
    '0000001000023': { id: 'silent-hill-2-ps2', variant: 'greatest-hits' },
  },
}

describe('reading a barcode off a box', () => {
  it('reads a UPC-A as the 13 digits an EAN-13 scanner sees, so both reads meet in the index', () => {
    // A made-up US box, as printed under the bars and as the index stores it.
    expect(normalizeBarcode('000001000016', 'upc_a')).toBe('0000001000016')
    expect(normalizeBarcode('0000001000016', 'ean_13')).toBe('0000001000016')
    expect(normalizeBarcode('0 00001 00001 6')).toBe('0000001000016')
  })

  it('keeps a European or Japanese EAN-13 as it is', () => {
    expect(normalizeBarcode('4900000000108', 'ean_13')).toBe('4900000000108')
  })

  it('refuses a misread: a wrong check digit, a wrong length, letters', () => {
    expect(normalizeBarcode('000001000017', 'upc_a')).toBeNull()
    expect(normalizeBarcode('00000100001')).toBeNull()
    expect(normalizeBarcode('ABC')).toBeNull()
    expect(normalizeBarcode('')).toBeNull()
  })

  it('expands the short UPC-E printed on small boxes into its UPC-A', () => {
    expect(expandUPCE('01000106')).toBe('010000000016')
    expect(expandUPCE('01000054')).toBe('010000000054')
    expect(normalizeBarcode('01000106', 'upc_e')).toBe('0010000000016')
    // Typed by hand with no format, eight digits are taken as a UPC-E too.
    expect(normalizeBarcode('01000106')).toBe('0010000000016')
    expect(normalizeBarcode('01000107', 'upc_e')).toBeNull()
  })

  it('accepts a GTIN-14 with its padding zero, the way some catalogs write a UPC', () => {
    expect(normalizeBarcode('00000001000016')).toBe('0000001000016')
  })

  it('prints a code the way it sits under the bars', () => {
    expect(formatBarcode('0000001000016')).toBe('0 00001 00001 6')
    expect(formatBarcode('4900000000108')).toBe('4 900000 000108')
  })
})

describe('finding the game a barcode belongs to', () => {
  it('finds the release and its edition in the catalog index', () => {
    expect(lookupBarcode('0000001000016', index, new Map())).toEqual({ id: 'silent-hill-2-ps2', variant: null })
    expect(lookupBarcode('0000001000023', index, new Map())).toEqual({
      id: 'silent-hill-2-ps2',
      variant: 'greatest-hits',
    })
  })

  it("prefers the reader's own pairing, so a correction holds for them before the catalog catches up", () => {
    const pairs = new Map([['0000001000016', 'silent-hill-3-ps2']])
    expect(lookupBarcode('0000001000016', index, pairs)).toEqual({ id: 'silent-hill-3-ps2', variant: null })
  })

  it('knows nothing of a code neither has, and copes with no index at all', () => {
    expect(lookupBarcode('4900000000108', index, new Map())).toBeNull()
    expect(lookupBarcode('0000001000016', null, new Map())).toBeNull()
  })
})
