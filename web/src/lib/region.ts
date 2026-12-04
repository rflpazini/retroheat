/*
  A catalog entry names one release, and its prices are that release's
  market: an entry without a region is the NTSC-U one, the copies eBay US
  sells. A shelf holds what its owner actually has, which is often a PAL box
  bought in Europe or a Japanese disc from an auction. So a copy can say its
  own region, and its serial: the code on the spine and the disc (SLUS-20946,
  SLES-52541, DOL-GM4J-JPN), which names the release more exactly than the
  title does and is what a collector reads to tell two pressings apart.
*/

export type Region = 'NTSC-U' | 'NTSC-J' | 'PAL'

export const REGIONS: Region[] = ['NTSC-U', 'NTSC-J', 'PAL']

/** What the catalog means by an entry with no region. */
export const DEFAULT_REGION: Region = 'NTSC-U'

export function isRegion(v: unknown): v is Region {
  return typeof v === 'string' && (REGIONS as string[]).includes(v)
}

/** The longest serial a copy can carry, matching the database check. */
export const MAX_SERIAL = 20

const SERIAL_RE = /^[A-Z0-9][A-Z0-9-]{3,19}$/

/**
 * A typed or pasted serial in the form the spine prints it, or null when it
 * cannot be one. Case and spacing are forgiven, and the form a PS2 disc's
 * file system uses (SLUS_209.46) becomes the spine's (SLUS-20946).
 */
export function normalizeSerial(raw: string): string | null {
  let s = raw.trim().toUpperCase()
  if (!s) return null
  // SLUS_209.46, the boot file name, is the same code as SLUS-20946.
  const boot = /^([A-Z]{4})[_-](\d{3})\.(\d{2})$/.exec(s)
  if (boot) s = `${boot[1]}-${boot[2]}${boot[3]}`
  s = s
    .replace(/[\s_.]+/g, '-')
    .replace(/-{2,}/g, '-')
    .replace(/^-|-$/g, '')
  // SLUS20946 and SLUS 20946 are SLUS-20946.
  const bare = /^([A-Z]{4})(\d{5})$/.exec(s)
  if (bare) s = `${bare[1]}-${bare[2]}`
  return SERIAL_RE.test(s) ? s : null
}

/*
  Sony's serials put the market in the prefix: the third letter of a PS1,
  PS2, PSP or PS3 code (SLUS, SCES, ULJM, BLES) and the fourth of a Vita one
  (PCSA, PCSB, PCSG). Nintendo's end in the market (DOL-GALE-USA, NUS-NSME-USA)
  and carry it as the fourth letter of the game code (GALE, GALP, GALJ).
  Asian releases (SLKA, BLAS, PCSH) are their own markets and get no guess.
*/
const SONY = /^([SU][CL]|B[CL]|N[PU])([UEJP])[A-Z]-?\d/
const VITA: Record<string, Region> = { PCSA: 'NTSC-U', PCSE: 'NTSC-U', PCSB: 'PAL', PCSF: 'PAL', PCSG: 'NTSC-J', PCSC: 'NTSC-J' }
// The Super Nintendo's prefix is the market (SNS-MW-USA, SNSP-MW-EUR,
// SHVC-MW): its early codes have two letters and the early Super Famicom
// ones no market suffix, so the prefix decides rather than the suffix.
const SNES: Record<string, Region> = { 'SNS-': 'NTSC-U', SNSP: 'PAL', SHVC: 'NTSC-J' }
const NINTENDO_SUFFIX: Record<string, Region> = { USA: 'NTSC-U', CAN: 'NTSC-U', JPN: 'NTSC-J', EUR: 'PAL', UKV: 'PAL', NOE: 'PAL', FRA: 'PAL', ESP: 'PAL', ITA: 'PAL', AUS: 'PAL', HOL: 'PAL', SCN: 'PAL' }
const NINTENDO_CODE = /^(?:DL-)?(?:DOL|NUS)-[A-Z0-9]{3}([EJPDFSIUX])\b/

/** The region a serial's own letters name, or null when they do not name one this site tracks. */
export function regionFromSerial(serial: string | null | undefined): Region | null {
  if (!serial) return null
  const s = serial.toUpperCase()
  const vita = VITA[s.slice(0, 4)] ?? SNES[s.slice(0, 4)]
  if (vita) return vita
  const sony = SONY.exec(s)
  if (sony) {
    const market = sony[2]
    if (market === 'U') return 'NTSC-U'
    if (market === 'E') return 'PAL'
    // P (SLPM, SCPS, ULJM's J) is Japan for every Sony line.
    return 'NTSC-J'
  }
  const suffix = /-([A-Z]{3})$/.exec(s)?.[1]
  if (suffix && (s.startsWith('DOL-') || s.startsWith('DL-DOL-') || s.startsWith('NUS-'))) {
    const r = NINTENDO_SUFFIX[suffix]
    if (r) return r
  }
  const code = NINTENDO_CODE.exec(s)?.[1]
  if (code === 'E') return 'NTSC-U'
  if (code === 'J') return 'NTSC-J'
  if (code && 'PDFSIUX'.includes(code)) return 'PAL'
  return null
}

/**
 * The region a barcode settles: only Japan's. A JAN starts 45 or 49 and is
 * printed for the Japanese market alone. A UPC proves nothing, since Sony's
 * European first-party boxes carry the same US company prefix, and a
 * European EAN's country prefix is where the code was registered, not where
 * the box was sold.
 */
export function regionFromBarcode(code13: string | null | undefined): Region | null {
  if (!code13 || code13.length !== 13) return null
  return code13.startsWith('45') || code13.startsWith('49') ? 'NTSC-J' : null
}

/** The region a copy is: its own when it says one, otherwise its catalog entry's. */
export function copyRegion(copy: { region?: Region | null }, entryRegion: string | undefined): Region {
  if (copy.region) return copy.region
  return isRegion(entryRegion) ? entryRegion : DEFAULT_REGION
}

/**
 * Whether a copy is a different release from the one its entry prices. Its
 * entry's asking price is then another market's, so the shelf shows it for
 * reference and leaves it out of the total rather than mislabel a PAL box
 * with a US price.
 */
export function regionMismatch(copy: { region?: Region | null }, entryRegion: string | undefined): boolean {
  if (!copy.region) return false
  return copy.region !== (isRegion(entryRegion) ? entryRegion : DEFAULT_REGION)
}
