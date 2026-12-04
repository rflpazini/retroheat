import { describe, expect, it } from 'vitest'
import { copyRegion, normalizeSerial, regionFromBarcode, regionFromSerial, regionMismatch } from './region'

describe('normalizeSerial', () => {
  it('writes a serial the way the spine prints it', () => {
    expect(normalizeSerial('slus-20946')).toBe('SLUS-20946')
    expect(normalizeSerial(' SLES 52541 ')).toBe('SLES-52541')
    expect(normalizeSerial('SLUS20946')).toBe('SLUS-20946')
    expect(normalizeSerial('dol-gm4j-jpn')).toBe('DOL-GM4J-JPN')
    expect(normalizeSerial('BLUS-30443')).toBe('BLUS-30443')
  })

  it('reads the boot file name a PS2 disc lists as the same code', () => {
    expect(normalizeSerial('SLUS_209.46')).toBe('SLUS-20946')
    expect(normalizeSerial('SCES_531.33')).toBe('SCES-53133')
  })

  it('refuses what cannot be a serial', () => {
    expect(normalizeSerial('')).toBeNull()
    expect(normalizeSerial('ab')).toBeNull()
    expect(normalizeSerial('SLUS/20946')).toBeNull()
    expect(normalizeSerial('X'.repeat(21))).toBeNull()
  })
})

describe('regionFromSerial', () => {
  it.each([
    ['SLUS-20946', 'NTSC-U'],
    ['SCUS-97328', 'NTSC-U'],
    ['SLES-52541', 'PAL'],
    ['SCES-53133', 'PAL'],
    ['SLPM-65051', 'NTSC-J'],
    ['SCPS-15009', 'NTSC-J'],
    ['BLUS-30443', 'NTSC-U'],
    ['BCES-00065', 'PAL'],
    ['BLJM-60055', 'NTSC-J'],
    ['ULUS-10041', 'NTSC-U'],
    ['ULES-00151', 'PAL'],
    ['ULJM-05001', 'NTSC-J'],
    ['NPUB-30001', 'NTSC-U'],
    ['PCSA-00001', 'NTSC-U'],
    ['PCSB-00001', 'PAL'],
    ['PCSG-00001', 'NTSC-J'],
    ['DOL-GALE-USA', 'NTSC-U'],
    ['DOL-GM4J-JPN', 'NTSC-J'],
    ['DOL-GZLP-EUR', 'PAL'],
    ['DL-DOL-GM4E-USA', 'NTSC-U'],
    ['NUS-NSME-USA', 'NTSC-U'],
    ['NUS-NZSJ-JPN', 'NTSC-J'],
    // The Super Nintendo's prefix is its market. Early codes have two
    // letters, and early Super Famicom ones no market suffix at all.
    ['SNS-MW-USA', 'NTSC-U'],
    ['SNS-AYLE-USA', 'NTSC-U'],
    ['SNSP-MW-EUR', 'PAL'],
    ['SNSP-RI-NOE', 'PAL'],
    ['SHVC-MW', 'NTSC-J'],
    ['SHVC-AYLJ-JPN', 'NTSC-J'],
  ])('%s is %s', (serial, region) => {
    expect(regionFromSerial(serial)).toBe(region)
  })

  it('makes no guess for markets the site does not track or codes it cannot read', () => {
    expect(regionFromSerial('SLKA-25001')).toBeNull()
    expect(regionFromSerial('BLAS-50001')).toBeNull()
    expect(regionFromSerial('ABCD-1234')).toBeNull()
    expect(regionFromSerial(null)).toBeNull()
  })
})

describe('regionFromBarcode', () => {
  it('settles Japan from a JAN and nothing else', () => {
    // Made-up codes with real prefixes: 49 and 45 are Japan's.
    expect(regionFromBarcode('4900000000306')).toBe('NTSC-J')
    expect(regionFromBarcode('4500000000018')).toBe('NTSC-J')
    // A UPC as 13 digits: Sony Europe prints these too, so no guess.
    expect(regionFromBarcode('0000004000013')).toBeNull()
    expect(regionFromBarcode('5000000000012')).toBeNull()
    expect(regionFromBarcode('49')).toBeNull()
  })
})

describe('a copy against its entry', () => {
  it('is its entry region unless it says its own', () => {
    expect(copyRegion({}, 'NTSC-U')).toBe('NTSC-U')
    expect(copyRegion({ region: null }, undefined)).toBe('NTSC-U')
    expect(copyRegion({ region: 'PAL' }, 'NTSC-U')).toBe('PAL')
  })

  it('is another release only when it says a region its entry is not', () => {
    expect(regionMismatch({ region: 'PAL' }, 'NTSC-U')).toBe(true)
    expect(regionMismatch({ region: 'NTSC-U' }, 'NTSC-U')).toBe(false)
    expect(regionMismatch({ region: 'NTSC-U' }, undefined)).toBe(false)
    expect(regionMismatch({ region: null }, 'PAL')).toBe(false)
  })
})
