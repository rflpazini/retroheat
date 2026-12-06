import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import fs from 'node:fs'
import path from 'node:path'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { AccountProvider, useAccount } from '../lib/account'
import { GameSourceContext, type GameSource } from '../lib/library'
import { resetCache } from '../lib/data'
import { memoryBackend, testUser } from '../lib/shelf-memory'
import type { CollectionItem } from '../lib/shelf'
import { counterFigures } from '../lib/pricecheck'
import { resetCurrency, setCurrency, setRate } from '../lib/currency'
import { formatBarcode, type BarcodeIndexFile } from '../lib/barcode'
import type { ScanDeps } from '../lib/scanner'
import { fakeScanner } from '../lib/scanner-fake'
import type { CatalogFile, PriceIndexFile } from '../lib/types'
import { AppShell } from '../components/AppShell'
import { PriceCheck } from './PriceCheck'
import { dataDir, repoData } from '../test/repo-data'
import { codeRow, fakeCode, fakeGames, libraryGame } from '../test/fake-library'

// The site's real catalog and prices. The site's barcodes.json names no code:
// the database names a box (the lookup fake below), and one test serves a
// made-up index for the installed old versions that still read the file.
const present = ['catalog.json', 'prices.json'].every((rel) => fs.existsSync(path.join(dataDir, rel)))

const read = <T,>(rel: string): T => JSON.parse(fs.readFileSync(path.join(dataDir, rel), 'utf8')) as T

type Priced = { id: string; title: string; platform: string; region: string; cib: number }
let pricedOnce: Priced | undefined

/** A catalog game with a complete-copy price today: its id and title only, never its barcodes. */
function pricedGame(): Priced {
  if (pricedOnce) return pricedOnce
  const prices = read<PriceIndexFile>('prices.json').games
  const game = read<CatalogFile>('catalog.json').games.find((g) => g.variant === 'none' && prices[g.id]?.prices.cib)
  if (!game) throw new Error('no catalog game has a complete-copy price today')
  pricedOnce = { id: game.id, title: game.title, platform: game.platform, region: game.region, cib: prices[game.id].prices.cib! }
  return pricedOnce
}

type Covered = Priced & { cover: string }
/** A catalog game with a cover on file and a complete-copy price today. */
function coveredGame(): Covered {
  const prices = read<PriceIndexFile>('prices.json').games
  const game = read<CatalogFile>('catalog.json').games.find((g) => g.variant === 'none' && prices[g.id]?.prices.cib && g.info?.cover_url?.startsWith('https://upload.wikimedia.org/'))
  if (!game) throw new Error('no priced catalog game has a Wikimedia cover today')
  return { id: game.id, title: game.title, platform: game.platform, region: game.region, cib: prices[game.id].prices.cib!, cover: game.info!.cover_url! }
}

// A made-up US box of that game.
const PRICED_US = fakeCode('000000000201')

/** The made-up box with the game it names. */
const pricedCode = (): Priced & { code: string } => ({ code: PRICED_US, ...pricedGame() })

/** Signed in, to a database that names the made-up box, with these copies on the shelf. */
function signedInWith(collection: CollectionItem[]) {
  const priced = pricedGame()
  const game = libraryGame(priced.id, priced.title, priced.platform, priced.region, null, true)
  const made = memoryBackend({ user: testUser, codes: [codeRow(PRICED_US, game)], collection })
  return { backend: () => Promise.resolve(made.backend), state: made.state, store: made.backend }
}

/** Signed in, to a database that names the made-up box. */
function signedIn() {
  const priced = pricedGame()
  const game = libraryGame(priced.id, priced.title, priced.platform, priced.region, null, true)
  const { backend } = memoryBackend({ user: testUser, codes: [codeRow(PRICED_US, game)] })
  return () => Promise.resolve(backend)
}

/** The site's data as the repo holds it. */
function serveLocalData(index?: BarcodeIndexFile) {
  vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
    const url = String(input)
    const rel = url.slice(url.indexOf('/data/') + '/data/'.length)
    if (index && rel === 'barcodes.json') return new Response(JSON.stringify(index), { status: 200 })
    return repoData(rel)
  })
}

function renderCheck(route = '/check', backend?: Parameters<typeof AccountProvider>[0]['backend'], scanDeps?: ScanDeps, games?: GameSource) {
  const routes = (
    <Routes>
      <Route
        path="/check"
        element={
          <>
            <PriceCheck scanDeps={scanDeps} />
            <SignInProbe />
          </>
        }
      />
    </Routes>
  )
  const page = backend ? <AccountProvider backend={backend}>{routes}</AccountProvider> : routes
  return render(<MemoryRouter initialEntries={[route]}>{games ? <GameSourceContext.Provider value={games}>{page}</GameSourceContext.Provider> : page}</MemoryRouter>)
}

/** Says when the page asked for the sign-in window, or the what-did-you-pay window, which the shell draws. */
function SignInProbe() {
  const account = useAccount()
  return (
    <>
      {account.signInOpen && <p>sign-in window open</p>}
      {account.pendingAdd && <p>price window open</p>}
    </>
  )
}

describe.skipIf(!present)('the price check counter', () => {
  let hit!: ReturnType<typeof pricedCode>
  beforeAll(() => {
    hit = pricedCode()
  })

  beforeEach(() => {
    resetCache()
    serveLocalData()
    sessionStorage.clear()
    localStorage.clear()
  })

  it('prices a typed barcode at the condition in hand, and measures without judging a margin', async () => {
    renderCheck('/check', signedIn())
    const user = userEvent.setup()
    // The 12 digits printed on a US box, as a person would type them.
    await user.type(screen.getByRole('textbox', { name: 'Barcode' }), `${hit.code.slice(1)}{Enter}`)

    const item = (await screen.findByRole('link', { name: hit.title })).closest('li')!
    expect(within(item).getByText(counterFigures(hit.cib, null, 'USD').main)).toBeDefined()
    // The meter shows the market; buying and selling arithmetic is the reader's.
    expect(document.body.textContent).not.toMatch(/pay at most|profit|margin/i)
    expect(screen.getByRole('button', { name: 'Download list' })).toBeDefined()
  })

  it('takes a Bluetooth reader in keyboard mode with no field focused', async () => {
    renderCheck('/check', signedIn())
    const user = userEvent.setup()
    // One box typed first, so the lists the reader is matched against have loaded.
    await user.type(screen.getByRole('textbox', { name: 'Barcode' }), `${hit.code}{Enter}`)
    await screen.findByRole('link', { name: hit.title })
    ;(document.activeElement as HTMLElement | null)?.blur()
    // A reader sends its keys a few milliseconds apart and ends with Enter;
    // dispatched in one go, these arrive faster still.
    for (const key of [...hit.code.slice(1), 'Enter']) fireEvent.keyDown(window, { key })
    await waitFor(() => expect(screen.getAllByRole('link', { name: hit.title })).toHaveLength(2))
  })

  it('shows each box on a small CRT with its cover, and in reais first with the dollar under it when the page is in reais', async () => {
    const covered = coveredGame()
    serveLocalData({ as_of: '2026-12-05', codes: { [hit.code]: { id: covered.id } } })
    setRate({ usd_brl: 5.37, date: '2026-12-04', source: 'PTAX' })
    setCurrency('BRL')
    try {
      renderCheck('/check')
      const user = userEvent.setup()
      await user.type(screen.getByRole('textbox', { name: 'Barcode' }), `${hit.code}{Enter}`)
      const item = (await screen.findByRole('link', { name: covered.title })).closest('li')!

      const art = item.querySelector('.crt-thumb img')!
      expect(art.getAttribute('src')).toMatch(/\/thumb\/.*\/120px-/)
      const brl = counterFigures(covered.cib, 5.37, 'BRL')
      expect(within(item).getByText(brl.main)).toBeDefined()
      expect(within(item).getByText(brl.sub!)).toBeDefined()
      expect(within(item).getByText(brl.landed!)).toBeDefined()
      expect(screen.getByText(/PTAX R\$ 5,37/)).toBeDefined()

      // The counter switches currency where it stands; the dollar leads, reais follow.
      await user.click(screen.getByRole('button', { name: 'US$' }))
      const usd = counterFigures(covered.cib, 5.37, 'USD')
      expect(within(item).getByText(usd.main)).toBeDefined()
      expect(within(item).getByText(usd.sub!)).toBeDefined()
      expect(screen.getByRole('button', { name: 'US$' }).getAttribute('aria-pressed')).toBe('true')
    } finally {
      resetCurrency()
    }
  })

  it('offers no currency switch and no reais on a day with no published rate', async () => {
    renderCheck('/check', signedIn())
    const user = userEvent.setup()
    await user.type(screen.getByRole('textbox', { name: 'Barcode' }), `${hit.code}{Enter}`)
    await screen.findByRole('link', { name: hit.title })
    expect(screen.queryByRole('button', { name: 'R$' })).toBeNull()
    expect(document.body.textContent).not.toMatch(/R\$|landed/)
  })

  it('opens with the box a scan elsewhere on the site sent it', async () => {
    renderCheck(`/check?code=${hit.code}`, signedIn())
    expect(await screen.findByRole('link', { name: hit.title })).toBeDefined()
  })

  it("signed out, names a box from the site's own barcode index, which installed old versions read", async () => {
    serveLocalData({ as_of: '2026-12-03', codes: { [hit.code]: { id: hit.id } } })
    renderCheck('/check')
    const user = userEvent.setup()
    await user.type(screen.getByRole('textbox', { name: 'Barcode' }), `${hit.code}{Enter}`)
    const item = (await screen.findByRole('link', { name: hit.title })).closest('li')!
    expect(within(item).getByText(counterFigures(hit.cib, null, 'USD').main)).toBeDefined()
  })

  it('asks which game an unknown box is, and prices it once picked', async () => {
    renderCheck()
    const user = userEvent.setup()
    // A valid UPC no box in the catalog carries.
    await user.type(screen.getByRole('textbox', { name: 'Barcode' }), '000009000018{Enter}')
    expect(await screen.findByText(/not in the catalog yet/i, { selector: 'p[role="status"]' })).toBeDefined()
    await user.type(screen.getByRole('textbox', { name: /which game is it/i }), hit.title)
    const picks = await screen.findAllByRole('button', { name: new RegExp(`^${hit.title.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')} ·`) })
    await user.click(picks[0])
    expect(await screen.findByRole('link', { name: hit.title })).toBeDefined()
  })

  it('refuses what is not a product barcode', async () => {
    renderCheck()
    const user = userEvent.setup()
    await user.type(screen.getByRole('textbox', { name: 'Barcode' }), '12345{Enter}')
    expect(await screen.findByText(/not a product barcode/i)).toBeDefined()
  })

  it('queues an unknown box for the lookup when signed in', async () => {
    const { backend, state } = memoryBackend({ user: testUser })
    renderCheck('/check', () => Promise.resolve(backend))
    const user = userEvent.setup()
    await user.type(screen.getByRole('textbox', { name: 'Barcode' }), '000009000018{Enter}')
    await waitFor(() => expect(state.requests.has('0000009000018')).toBe(true))
    expect(await screen.findByText(/queued to be looked up on eBay/i)).toBeDefined()
  })
})

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

describe.skipIf(!present)('getting a box onto the counter without typing it', () => {
  let hit!: ReturnType<typeof pricedCode>
  beforeAll(() => {
    hit = pricedCode()
  })

  beforeEach(() => {
    resetCache()
    serveLocalData()
    sessionStorage.clear()
    localStorage.clear()
  })

  it('has a camera beside Add, and each box the camera reads joins the counter once', async () => {
    const { view, track, deps } = fakeScanner()
    renderCheck('/check', signedIn(), deps)
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Camera' }))
    const dialog = await screen.findByRole('dialog', { name: /scan to the counter/i })
    // Typing a number is the field the window covers; the camera only reads.
    expect(within(dialog).queryByRole('button', { name: /type number/i })).toBeNull()
    await within(dialog).findByText(/point the camera/i, {}, { timeout: 3000 })

    view.code = hit.code
    expect(await within(dialog).findByText(hit.title, {}, { timeout: 3000 })).toBeDefined()
    // Held in the frame, the same box is not counted again.
    await sleep(80)
    expect(within(dialog).getByText(/scanned this session · 1/i)).toBeDefined()

    await user.click(within(dialog).getByRole('button', { name: 'Done' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(screen.getAllByRole('link', { name: hit.title })).toHaveLength(1)
    expect(track.stop).toHaveBeenCalled()
  })

  it('shows a box the catalog does not know by its number, and leaves the picking to the counter', async () => {
    const { view, deps } = fakeScanner()
    renderCheck('/check', undefined, deps)
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Camera' }))
    const dialog = await screen.findByRole('dialog', { name: /scan to the counter/i })
    await within(dialog).findByText(/point the camera/i, {}, { timeout: 3000 })
    // A valid UPC no box in the catalog carries.
    view.code = '000009000018'
    const row = await within(dialog).findByText('0 00009 00001 8', {}, { timeout: 3000 })
    expect(row.closest('li')?.textContent).toMatch(/pick the game on the counter/i)
    await user.click(within(dialog).getByRole('button', { name: 'Done' }))
    expect(await screen.findByRole('textbox', { name: /which game is it/i })).toBeDefined()
  })

  it('puts one line on the counter, not two, for a reader scan while the camera is open', async () => {
    const { deps } = fakeScanner()
    renderCheck('/check', signedIn(), deps)
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Camera' }))
    const dialog = await screen.findByRole('dialog', { name: /scan to the counter/i })
    await within(dialog).findByText(/point the camera/i, {}, { timeout: 3000 })

    for (const key of [...hit.code.slice(1), 'Enter']) fireEvent.keyDown(window, { key })
    expect(await within(dialog).findByText(hit.title)).toBeDefined()
    await user.click(within(dialog).getByRole('button', { name: 'Done' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(screen.getAllByRole('link', { name: hit.title })).toHaveLength(1)
    // The scan came from a reader, camera window or not.
    expect(screen.getByText(/barcode reader ready/i)).toBeDefined()
  })

  it('says no barcode reader is detected until one scans, and remembers the one that did', async () => {
    const first = renderCheck('/check', signedIn())
    const missing = screen.getByText(/no barcode reader detected/i)
    // It points at the way in that needs no reader.
    expect(missing.closest('div')?.textContent).toMatch(/camera/i)

    // A reader types into the focused field faster than any hand, then Enter.
    const user = userEvent.setup()
    await user.type(screen.getByRole('textbox', { name: 'Barcode' }), `${hit.code}{Enter}`)
    expect(await screen.findByText(/barcode reader ready/i)).toBeDefined()
    expect(screen.queryByText(/no barcode reader detected/i)).toBeNull()
    expect(await screen.findAllByRole('link', { name: hit.title })).toHaveLength(1)

    first.unmount()
    renderCheck()
    expect(screen.getByText(/barcode reader ready/i)).toBeDefined()
  })

  it('counts a reader that scans with no field focused', async () => {
    renderCheck('/check', signedIn())
    ;(document.activeElement as HTMLElement | null)?.blur()
    await waitFor(() => expect(screen.getByRole('textbox', { name: 'Barcode' })).toBeDefined())
    // Once the lists are in, so the page's reader is listening.
    await sleep(50)
    for (const key of [...hit.code.slice(1), 'Enter']) fireEvent.keyDown(window, { key })
    expect(await screen.findByText(/barcode reader ready/i)).toBeDefined()
  })

  it('counts a reader that scanned on another page and sent the box here', async () => {
    render(
      <MemoryRouter initialEntries={['/']}>
        <Routes>
          <Route path="/" element={<AppShell />}>
            <Route index element={<p>trending page</p>} />
            <Route path="check" element={<PriceCheck />} />
          </Route>
        </Routes>
      </MemoryRouter>,
    )
    await screen.findByText('trending page')
    for (const key of [...hit.code.slice(1), 'Enter']) fireEvent.keyDown(window, { key })
    // The shell brings its own account, with no database here, so the box
    // arrives by its number.
    await waitFor(() => expect(counterLines()[0].textContent).toContain(formatBarcode(hit.code)))
    expect(screen.getByText(/barcode reader ready/i)).toBeDefined()
  })

  it('does not take a person typing for a reader', async () => {
    renderCheck()
    const user = userEvent.setup({ delay: 80 })
    await user.type(screen.getByRole('textbox', { name: 'Barcode' }), '000009000018{Enter}')
    expect(await screen.findByText(/not in the catalog yet/i, { selector: 'p[role="status"]' })).toBeDefined()
    expect(screen.getByText(/no barcode reader detected/i)).toBeDefined()
  }, 10_000)
})

// Made-up games and codes: nothing here is a real box. Made-Up Quest is a US
// game the catalog does not price; its PAL box is another release of it.
const quest = libraryGame('made-up-quest-ps2', 'Made-Up Quest', 'ps2', 'NTSC-U', 2004)
const QUEST = fakeCode('200000000001')
const QUEST_PAL = fakeCode('200000000002')
const PRICED = fakeCode('200000000003')
const NOBODY = fakeCode('200000000004')
const questRows = [codeRow(QUEST, quest, { serial: 'SLUS-00001' }), codeRow(QUEST_PAL, quest, { region: 'PAL', serial: 'SLES-00001' })]

function gate() {
  let open!: () => void
  const promise = new Promise<void>((r) => (open = r))
  return { promise, open }
}

const counterLines = () => within(screen.getByRole('list', { name: 'On the counter' })).getAllByRole('listitem')
const type = async (code: string) => {
  const field = screen.getByRole('textbox', { name: 'Barcode' })
  fireEvent.change(field, { target: { value: code } })
  fireEvent.submit(field.closest('form')!)
}

describe.skipIf(!present)('the counter knows every released game, priced or not', () => {
  let priced!: Priced
  beforeAll(() => {
    priced = pricedGame()
  })

  beforeEach(() => {
    resetCache()
    serveLocalData()
    sessionStorage.clear()
    localStorage.clear()
  })

  it('names a box the catalog does not price, with its region and serial, and says when pricing starts', async () => {
    const { backend, state } = memoryBackend({ user: testUser, codes: questRows })
    renderCheck('/check', () => Promise.resolve(backend))
    await type(QUEST_PAL)

    const item = (await screen.findByRole('link', { name: 'Made-Up Quest' })).closest('li')!
    expect(item.textContent).toContain('PS2 · PAL box')
    expect(item.textContent).toContain('SLES-00001')
    // A named box keeps its barcode off the screen, which may be recorded.
    expect(item.textContent).not.toContain(formatBarcode(QUEST_PAL))
    expect(within(item).getByText('No price yet')).toBeDefined()
    expect(item.textContent).toMatch(/pricing starts with the next weekly check once it is on a shelf/i)
    // Not counted as a zero, and not sent to be looked up: the database already knows it.
    expect(screen.getByText(/0 of 1 priced/)).toBeDefined()
    expect(document.body.textContent).not.toMatch(/not in the catalog yet/i)
    expect(state.requests.size).toBe(0)
  })

  it('says only that a box nobody knows was queued for a lookup, and reads no file about it', async () => {
    const fetched: string[] = []
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
      const url = String(input)
      const rel = url.slice(url.indexOf('/data/') + '/data/'.length)
      fetched.push(rel)
      return repoData(rel)
    })
    const { backend, state } = memoryBackend({ user: testUser, codes: questRows })
    renderCheck('/check', () => Promise.resolve(backend))
    await type(NOBODY)

    await waitFor(() => expect(state.requests.has(NOBODY)).toBe(true))
    const line = await screen.findByText(new RegExp(`${formatBarcode(NOBODY)} · queued for a lookup`))
    expect(line).toBeDefined()
    expect(await screen.findByText(/queued to be looked up on eBay/i)).toBeDefined()
    // What the scheduled lookup made of anybody's code is never published, so nothing asks.
    expect(fetched).not.toContain('scanned.json')
    expect(fetched.some((rel) => rel.startsWith('codes/') || rel.startsWith('library/'))).toBe(false)
  })

  it('keeps every box of a reader burst in the order scanned while a lookup is slow, asking once per code', async () => {
    const rows = [...questRows, codeRow(PRICED, libraryGame(priced.id, priced.title, 'ps2', 'NTSC-U', null, true))]
    const { backend, state } = memoryBackend({ user: testUser, codes: rows })
    const slow = gate()
    const ask = backend.lookupBarcode.bind(backend)
    backend.lookupBarcode = async (code) => {
      if (code !== PRICED) await slow.promise
      return ask(code)
    }
    renderCheck('/check', () => Promise.resolve(backend))
    await screen.findByText(/no barcode reader detected/i)
    ;(document.activeElement as HTMLElement | null)?.blur()
    for (const code of [QUEST, PRICED, QUEST_PAL, QUEST]) for (const key of [...code, 'Enter']) fireEvent.keyDown(window, { key })

    // The priced box behind the slow ones is named at once, and the slow ones wait in their places.
    await screen.findByRole('link', { name: priced.title })
    let lines = counterLines()
    expect(lines).toHaveLength(4)
    expect(lines[0].textContent).toMatch(/looking up/i)
    expect(lines[1].textContent).toMatch(/looking up/i)
    expect(lines[3].textContent).toMatch(/looking up/i)

    slow.open()
    await waitFor(() => expect(screen.getAllByRole('link', { name: 'Made-Up Quest' })).toHaveLength(3))
    lines = counterLines()
    expect(lines.map((l) => l.querySelector('a')?.textContent)).toEqual(['Made-Up Quest', 'Made-Up Quest', priced.title, 'Made-Up Quest'])
    expect(lines[1].textContent).toContain('PAL box')
    // The repeated box cost no second lookup.
    expect(state.lookups.filter((c) => c === QUEST)).toHaveLength(1)
  })

  it('says the lookup could not be reached, rather than calling a box unknown or queuing it', async () => {
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
      if (String(input).includes('/data/barcodes.json')) throw new TypeError('Failed to fetch')
      return repoData(String(input).slice(String(input).indexOf('/data/') + 6))
    })
    const { backend, state } = memoryBackend({ user: testUser, lookup: 'fail' })
    renderCheck('/check', () => Promise.resolve(backend))
    await type(QUEST)
    expect(await screen.findByText(/could not be reached/i, { selector: 'p[role="status"]' })).toBeDefined()
    expect(screen.queryByText(/not in the catalog yet/i)).toBeNull()
    // The line says the same, and the game can still be picked by name to price it.
    expect(counterLines()[0].textContent).toContain(`${formatBarcode(QUEST)} · could not be looked up without a signal`)
    expect(screen.getByRole('textbox', { name: /which game is it/i })).toBeDefined()
    expect(state.requests.size).toBe(0)
  })

  it('signed out, asks for a sign-in to identify a box the catalog barcodes do not have', async () => {
    const { backend, state } = memoryBackend({ codes: questRows })
    renderCheck('/check', () => Promise.resolve(backend))
    await screen.findByText(/no barcode reader detected/i)
    await type(QUEST)
    expect(await screen.findByText(/sign in to identify/i, { selector: 'p[role="status"]' })).toBeDefined()
    expect(counterLines()[0].textContent).toContain('sign in to identify this box')
    expect(state.lookups).toEqual([])
    fireEvent.click(within(counterLines()[0]).getByRole('button', { name: 'Sign in' }))
    expect(await screen.findByText('sign-in window open')).toBeDefined()
  })

  it("says plainly when the day's lookups are used up", async () => {
    const { backend, state } = memoryBackend({ user: testUser, lookup: 'limit' })
    renderCheck('/check', () => Promise.resolve(backend))
    await type(QUEST)
    expect(await screen.findByText(/as many barcodes as a day allows/i, { selector: 'p[role="status"]' })).toBeDefined()
    expect(counterLines()[0].textContent).toMatch(/lookups are used up for today/i)
    expect(state.requests.size).toBe(0)
  })

  it('finds any released game by hand for a box nobody knows, and the box is still queued', async () => {
    const { source, calls } = fakeGames([quest])
    const { backend, state } = memoryBackend({ user: testUser })
    renderCheck('/check', () => Promise.resolve(backend), undefined, source)
    await type(NOBODY)
    expect(await screen.findByText(/not in the catalog yet/i, { selector: 'p[role="status"]' })).toBeDefined()
    await waitFor(() => expect(state.requests.has(NOBODY)).toBe(true))
    expect(calls.search).toEqual([])

    fireEvent.change(screen.getByRole('textbox', { name: /which game is it/i }), { target: { value: 'made-up' } })
    fireEvent.click(await screen.findByRole('button', { name: /^Made-Up Quest · PS2 · no price yet/ }))
    const item = (await screen.findByRole('link', { name: 'Made-Up Quest' })).closest('li')!
    expect(within(item).getByText('No price yet')).toBeDefined()
    expect(calls.search).toEqual(['made-up'])
  })

  it('puts a library game on the shelf under its id, with the serial, and the region only when it is not the game’s', async () => {
    const { backend, state } = memoryBackend({ user: testUser, codes: questRows })
    renderCheck('/check', () => Promise.resolve(backend))
    await type(QUEST)
    await type(QUEST_PAL)
    await waitFor(() => expect(screen.getAllByRole('link', { name: 'Made-Up Quest' })).toHaveLength(2))

    for (const button of await screen.findAllByRole('button', { name: 'Add to my shelf' })) fireEvent.click(button)
    await waitFor(() => expect(state.copiesOf(quest.id)).toHaveLength(2))
    const [pal, us] = state.copiesOf(quest.id)
    expect(pal).toMatchObject({ barcode: QUEST_PAL, region: 'PAL', serial: 'SLES-00001', condition: 'cib' })
    expect(us).toMatchObject({ barcode: QUEST, region: null, serial: 'SLUS-00001' })
  })
})

describe.skipIf(!present)('a box sent to the counter before the account has loaded', () => {
  let priced!: Priced
  beforeAll(() => {
    priced = pricedGame()
  })

  beforeEach(() => {
    resetCache()
    serveLocalData()
    sessionStorage.clear()
    localStorage.clear()
  })

  it("names it from the reader's own pairing, and asks and queues nothing, however early it arrives", async () => {
    // A code nobody knows, which this person paired by hand on another device.
    const { backend, state } = memoryBackend({ user: testUser, barcodePairs: [{ code: NOBODY, game_id: priced.id }] })
    renderCheck(`/check?code=${NOBODY}`, () => Promise.resolve(backend))
    expect(await screen.findByRole('link', { name: priced.title })).toBeDefined()
    expect(screen.queryByText(/not in the catalog yet/i)).toBeNull()
    expect(state.lookups).toEqual([])
    expect(state.requests.size).toBe(0)
  })

  it('looks the box up without them when the pairings never come, and the next box waits for nothing', async () => {
    const { backend } = memoryBackend({ user: testUser, codes: questRows })
    backend.listBarcodePairs = () => new Promise(() => {})
    renderCheck(`/check?code=${QUEST}`, () => Promise.resolve(backend))
    expect(await screen.findByRole('link', { name: 'Made-Up Quest' }, { timeout: 5000 })).toBeDefined()
    await type(QUEST_PAL)
    await waitFor(() => expect(screen.getAllByRole('link', { name: 'Made-Up Quest' })).toHaveLength(2), { timeout: 1000 })
  }, 8000)
})

describe.skipIf(!present)('putting boxes on the shelf from the counter', () => {
  let hit!: ReturnType<typeof pricedCode>
  beforeAll(() => {
    hit = pricedCode()
  })

  beforeEach(() => {
    resetCache()
    serveLocalData()
    sessionStorage.clear()
    localStorage.clear()
  })

  const copy = (id: string, extra: Partial<CollectionItem> = {}): CollectionItem => ({
    id,
    game_id: hit.id,
    condition: 'cib',
    added_at: '2026-12-05T00:00:00Z',
    barcode: null,
    region: null,
    ...extra,
  })
  const line = async () => (await screen.findByRole('link', { name: hit.title })).closest('li')!

  it('says a game is on the shelf already, and offers another copy rather than the first', async () => {
    const { backend } = signedInWith([copy('a'), copy('b', { condition: 'loose' })])
    renderCheck('/check', backend)
    await type(hit.code)
    const item = await line()
    await waitFor(() => expect(item.textContent).toMatch(/On your shelf · Complete ×1, Loose ×1/))
    expect(within(item).getByRole('button', { name: 'Add another copy' })).toBeDefined()
  })

  it('adds a copy without stopping to ask what it cost, and a second press adds nothing', async () => {
    const { backend, state } = signedInWith([])
    renderCheck('/check', backend)
    await type(hit.code)
    const item = await line()
    fireEvent.click(await within(item).findByRole('button', { name: 'Add to my shelf' }))
    await waitFor(() => expect(within(item).getByText('Added to your shelf')).toBeDefined())
    expect(state.copiesOf(hit.id)).toHaveLength(1)
    expect(state.copiesOf(hit.id)[0]).toMatchObject({ barcode: hit.code, condition: 'cib' })
    expect(within(item).queryByRole('button', { name: /Add/ })).toBeNull()
    expect(screen.queryByText('price window open')).toBeNull()
  })

  it('in shelf mode, gives a scanned box to the copy of it that has no barcode yet', async () => {
    const { backend, state } = signedInWith([copy('a')])
    renderCheck('/check', backend)
    fireEvent.click(await screen.findByRole('button', { name: 'Shelf mode' }))
    await type(hit.code)
    const item = await line()
    await waitFor(() => expect(within(item).getByText('Matched your copy')).toBeDefined())
    expect(state.copiesOf(hit.id)).toHaveLength(1)
    expect(state.copiesOf(hit.id)[0]).toMatchObject({ barcode: hit.code })
  })

  it('in shelf mode, adds a box the shelf does not have, and knows it when it comes round again', async () => {
    const { backend, state } = signedInWith([])
    renderCheck('/check', backend)
    fireEvent.click(await screen.findByRole('button', { name: 'Shelf mode' }))
    await type(hit.code)
    await waitFor(() => expect(screen.getByText('Added to your shelf')).toBeDefined())
    await type(hit.code)
    await waitFor(() => expect(screen.getByText('This box is on your shelf')).toBeDefined())
    expect(state.copiesOf(hit.id)).toHaveLength(1)
    expect(state.copiesOf(hit.id)[0]).toMatchObject({ barcode: hit.code })
  })

  it('in shelf mode, writes a burst one box at a time, so the same box scanned twice is added once', async () => {
    const { backend, state } = signedInWith([])
    renderCheck('/check', backend)
    fireEvent.click(await screen.findByRole('button', { name: 'Shelf mode' }))
    await type(hit.code)
    await type(hit.code)
    await waitFor(() => expect(screen.getByText('This box is on your shelf')).toBeDefined())
    expect(screen.getByText('Added to your shelf')).toBeDefined()
    expect(state.copiesOf(hit.id)).toHaveLength(1)
  })

  it('in shelf mode, leaves it to the person when two copies could be the box', async () => {
    const { backend, state } = signedInWith([copy('a'), copy('b')])
    renderCheck('/check', backend)
    fireEvent.click(await screen.findByRole('button', { name: 'Shelf mode' }))
    await type(hit.code)
    const item = await line()
    await waitFor(() => expect(item.textContent).toMatch(/2 copies without a barcode could be this box/))
    expect(state.copiesOf(hit.id).every((c) => !c.barcode)).toBe(true)
    expect(within(item).getByRole('button', { name: 'Add another copy' })).toBeDefined()
  })

  it('undoes the last thing shelf mode wrote, a match or a new copy', async () => {
    const { backend, state } = signedInWith([copy('a', { serial: null })])
    renderCheck('/check', backend)
    fireEvent.click(await screen.findByRole('button', { name: 'Shelf mode' }))
    await type(hit.code)
    await waitFor(() => expect(screen.getByText('Matched your copy')).toBeDefined())
    fireEvent.click(screen.getByRole('button', { name: 'Undo last' }))
    await waitFor(() => expect(state.copiesOf(hit.id)[0].barcode).toBeNull())
    expect(screen.queryByText('Matched your copy')).toBeNull()
  })

  it('removes a copy shelf mode added when that is undone', async () => {
    const { backend, state } = signedInWith([])
    renderCheck('/check', backend)
    fireEvent.click(await screen.findByRole('button', { name: 'Shelf mode' }))
    await type(hit.code)
    await waitFor(() => expect(state.copiesOf(hit.id)).toHaveLength(1))
    fireEvent.click(screen.getByRole('button', { name: 'Undo last' }))
    await waitFor(() => expect(state.copiesOf(hit.id)).toHaveLength(0))
    expect(screen.queryByRole('button', { name: 'Undo last' })).toBeNull()
  })

  it('in shelf mode, says on the line when a new copy could not be written, and keeps the box to add by hand', async () => {
    const { backend, state, store } = signedInWith([])
    store.addCopy = async () => {
      throw new Error('network down')
    }
    renderCheck('/check', backend)
    fireEvent.click(await screen.findByRole('button', { name: 'Shelf mode' }))
    await type(hit.code)
    const item = await line()
    await waitFor(() => expect(item.textContent).toMatch(/Not saved to your shelf/))
    expect(within(item).getByRole('button', { name: 'Add to my shelf' })).toBeDefined()
    expect(state.copiesOf(hit.id)).toHaveLength(0)
    expect(screen.queryByRole('button', { name: 'Undo last' })).toBeNull()
  })

  it('in shelf mode, says on the line when a match could not be written, and leaves the copy as it was', async () => {
    const { backend, state, store } = signedInWith([copy('a')])
    store.updateCopy = async () => {
      throw new Error('network down')
    }
    renderCheck('/check', backend)
    fireEvent.click(await screen.findByRole('button', { name: 'Shelf mode' }))
    await type(hit.code)
    const item = await line()
    await waitFor(() => expect(item.textContent).toMatch(/Not saved to your shelf/))
    expect(state.copiesOf(hit.id)[0].barcode ?? null).toBeNull()
  })

  it('says on the line when a copy added by hand could not be written', async () => {
    const { backend, store } = signedInWith([])
    store.addCopy = async () => {
      throw new Error('network down')
    }
    renderCheck('/check', backend)
    await type(hit.code)
    const item = await line()
    fireEvent.click(await within(item).findByRole('button', { name: 'Add to my shelf' }))
    await waitFor(() => expect(item.textContent).toMatch(/Not saved to your shelf/))
    expect(within(item).getByRole('button', { name: 'Add to my shelf' })).toBeDefined()
  })

  it('keeps the undo when taking it back fails, so it can be tried again', async () => {
    const { backend, state, store } = signedInWith([])
    renderCheck('/check', backend)
    fireEvent.click(await screen.findByRole('button', { name: 'Shelf mode' }))
    await type(hit.code)
    await waitFor(() => expect(state.copiesOf(hit.id)).toHaveLength(1))
    store.removeCopy = async () => {
      throw new Error('network down')
    }
    fireEvent.click(screen.getByRole('button', { name: 'Undo last' }))
    expect(await screen.findByText(/The undo was not saved to your shelf/)).toBeDefined()
    expect(screen.getByRole('button', { name: 'Undo last' })).toBeDefined()
    expect(screen.getByText('Added to your shelf')).toBeDefined()
    expect(state.copiesOf(hit.id)).toHaveLength(1)
  })

  it('offers no shelf mode to someone signed out', async () => {
    renderCheck('/check')
    await screen.findByRole('textbox', { name: 'Barcode' })
    expect(screen.queryByRole('button', { name: 'Shelf mode' })).toBeNull()
  })
})
