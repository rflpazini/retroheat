import { beforeEach, describe, expect, it, vi } from 'vitest'
import fs from 'node:fs'
import path from 'node:path'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { AccountProvider } from '../lib/account'
import { resetCache } from '../lib/data'
import { memoryBackend, testUser } from '../lib/shelf-memory'
import { money } from '../lib/format'
import type { BarcodeIndexFile } from '../lib/barcode'
import type { ScanDeps } from '../lib/scanner'
import { fakeScanner } from '../lib/scanner-fake'
import type { CatalogFile, PriceIndexFile } from '../lib/types'
import { AppShell } from '../components/AppShell'
import { PriceCheck } from './PriceCheck'

const dataDir = path.resolve(__dirname, '../../../data')
const present = fs.existsSync(path.join(dataDir, 'barcodes.json'))

function serveLocalData() {
  vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
    const url = String(input)
    const rel = url.slice(url.indexOf('/data/') + '/data/'.length)
    const file = path.join(dataDir, rel)
    if (!fs.existsSync(file)) return new Response('{}', { status: 404 })
    return new Response(fs.readFileSync(file, 'utf8'), { status: 200 })
  })
}

const read = <T,>(rel: string): T => JSON.parse(fs.readFileSync(path.join(dataDir, rel), 'utf8')) as T

/** A barcode in the real index whose game has a complete-copy price today. */
function pricedCode(): { code: string; title: string; cib: number } | null {
  if (!present) return null
  const codes = read<BarcodeIndexFile>('barcodes.json').codes
  const prices = read<PriceIndexFile>('prices.json').games
  const titles = new Map(read<CatalogFile>('catalog.json').games.map((g) => [g.id, g.title]))
  for (const [code, { id, variant }] of Object.entries(codes)) {
    const cib = prices[id]?.prices.cib
    if (!variant && cib && code.startsWith('0') && titles.has(id)) return { code, title: titles.get(id)!, cib }
  }
  return null
}

function renderCheck(route = '/check', backend?: Parameters<typeof AccountProvider>[0]['backend'], scanDeps?: ScanDeps) {
  const routes = (
    <Routes>
      <Route path="/check" element={<PriceCheck scanDeps={scanDeps} />} />
    </Routes>
  )
  return render(
    <MemoryRouter initialEntries={[route]}>{backend ? <AccountProvider backend={backend}>{routes}</AccountProvider> : routes}</MemoryRouter>,
  )
}

describe.skipIf(!present)('the price check counter', () => {
  const hit = pricedCode()

  beforeEach(() => {
    resetCache()
    serveLocalData()
    sessionStorage.clear()
    localStorage.clear()
  })

  it('prices a typed barcode at the condition in hand, and measures without judging a margin', async () => {
    if (!hit) return
    renderCheck()
    const user = userEvent.setup()
    // The 12 digits printed on a US box, as a person would type them.
    await user.type(screen.getByRole('textbox', { name: 'Barcode' }), `${hit.code.slice(1)}{Enter}`)

    const item = (await screen.findByRole('link', { name: hit.title })).closest('li')!
    expect(within(item).getByText(money(hit.cib))).toBeDefined()
    // The meter shows the market; buying and selling arithmetic is the reader's.
    expect(document.body.textContent).not.toMatch(/pay at most|profit|margin/i)
    expect(screen.getByRole('button', { name: 'Download list' })).toBeDefined()
  })

  it('takes a Bluetooth reader in keyboard mode with no field focused', async () => {
    if (!hit) return
    renderCheck()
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

  it('opens with the box a scan elsewhere on the site sent it', async () => {
    if (!hit) return
    renderCheck(`/check?code=${hit.code}`)
    expect(await screen.findByRole('link', { name: hit.title })).toBeDefined()
  })

  it('asks which game an unknown box is, and prices it once picked', async () => {
    if (!hit) return
    renderCheck()
    const user = userEvent.setup()
    // A valid UPC no box in the catalog carries.
    await user.type(screen.getByRole('textbox', { name: 'Barcode' }), '012345678905{Enter}')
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
    await user.type(screen.getByRole('textbox', { name: 'Barcode' }), '012345678905{Enter}')
    await waitFor(() => expect(state.requests.has('0012345678905')).toBe(true))
    expect(await screen.findByText(/queued to be looked up on eBay/i)).toBeDefined()
  })

  it('says why the lookup could not place a code it already tried', async () => {
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
      const url = String(input)
      const rel = url.slice(url.indexOf('/data/') + '/data/'.length)
      if (rel === 'scanned.json') {
        return new Response(
          JSON.stringify({ as_of: '2026-12-02', codes: { '0045496830236': { status: 'unresolved', reason: 'platform not tracked yet: Super Nintendo', product: 'Super Metroid (Super Nintendo, 1994)', checked: '2026-12-02' } } }),
          { status: 200 },
        )
      }
      const file = path.join(dataDir, rel)
      if (!fs.existsSync(file)) return new Response('{}', { status: 404 })
      return new Response(fs.readFileSync(file, 'utf8'), { status: 200 })
    })
    renderCheck()
    const user = userEvent.setup()
    await user.type(screen.getByRole('textbox', { name: 'Barcode' }), '045496830236{Enter}')
    expect(await screen.findByText(/platform not tracked yet: Super Nintendo/)).toBeDefined()
    expect(document.body.textContent).toContain('Super Metroid (Super Nintendo, 1994)')
  })
})

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

describe.skipIf(!present)('getting a box onto the counter without typing it', () => {
  const hit = pricedCode()

  beforeEach(() => {
    resetCache()
    serveLocalData()
    sessionStorage.clear()
    localStorage.clear()
  })

  it('has a camera beside Add, and each box the camera reads joins the counter once', async () => {
    if (!hit) return
    const { view, track, deps } = fakeScanner()
    renderCheck('/check', undefined, deps)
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
    view.code = '012345678905'
    const row = await within(dialog).findByText('0 12345 67890 5', {}, { timeout: 3000 })
    expect(row.closest('li')?.textContent).toMatch(/pick the game on the counter/i)
    await user.click(within(dialog).getByRole('button', { name: 'Done' }))
    expect(await screen.findByRole('textbox', { name: /which game is it/i })).toBeDefined()
  })

  it('puts one line on the counter, not two, for a reader scan while the camera is open', async () => {
    if (!hit) return
    const { deps } = fakeScanner()
    renderCheck('/check', undefined, deps)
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
    if (!hit) return
    const first = renderCheck()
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
    if (!hit) return
    renderCheck()
    ;(document.activeElement as HTMLElement | null)?.blur()
    await waitFor(() => expect(screen.getByRole('textbox', { name: 'Barcode' })).toBeDefined())
    // Once the lists are in, so the page's reader is listening.
    await sleep(50)
    for (const key of [...hit.code.slice(1), 'Enter']) fireEvent.keyDown(window, { key })
    expect(await screen.findByText(/barcode reader ready/i)).toBeDefined()
  })

  it('counts a reader that scanned on another page and sent the box here', async () => {
    if (!hit) return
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
    expect(await screen.findByRole('link', { name: hit.title })).toBeDefined()
    expect(screen.getByText(/barcode reader ready/i)).toBeDefined()
  })

  it('does not take a person typing for a reader', async () => {
    renderCheck()
    const user = userEvent.setup({ delay: 80 })
    await user.type(screen.getByRole('textbox', { name: 'Barcode' }), '012345678905{Enter}')
    expect(await screen.findByText(/not in the catalog yet/i, { selector: 'p[role="status"]' })).toBeDefined()
    expect(screen.getByText(/no barcode reader detected/i)).toBeDefined()
  }, 10_000)
})
