import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import fs from 'node:fs'
import path from 'node:path'
import { useState } from 'react'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { AccountProvider, useAccount } from '../lib/account'
import { formatBarcode, type BarcodeIndexFile } from '../lib/barcode'
import { resetCache } from '../lib/data'
import { today } from '../lib/day'
import type { ScanDeps } from '../lib/scanner'
import { fakeScanner } from '../lib/scanner-fake'
import type { CollectionItem, ShelfBackend } from '../lib/shelf'
import { memoryBackend, testUser } from '../lib/shelf-memory'
import { GameSourceContext, type GameSource } from '../lib/library'
import { Collection } from '../pages/Collection'
import { AppShell } from './AppShell'
import { ScanDialog } from './ScanDialog'
import { dataDir, repoData } from '../test/repo-data'
import { codeRow, fakeCode, fakeGames, libraryGame } from '../test/fake-library'

const present = fs.existsSync(path.join(dataDir, 'catalog.json'))

// Made-up codes (valid check digit, US prefix) standing in for Silent Hill 2's black label and its Greatest Hits reprint.
const BLACK_LABEL = '000001000016'
const GREATEST_HITS = '000001000023'
// A made-up code with a valid check digit, standing in for a second game's box.
const BULLY = '0000002000015'
const index: BarcodeIndexFile = {
  as_of: '2026-10-08T00:00:00Z',
  codes: {
    '0000001000016': { id: 'silent-hill-2-ps2' },
    '0000001000023': { id: 'silent-hill-2-ps2', variant: 'greatest-hits' },
    '0000002000015': { id: 'bully-ps2' },
  },
}

/** The repo's data, with a barcode index of its own; a file can fail like a dropped connection. Returns what was fetched. */
function serveData(barcodes: BarcodeIndexFile | null = index, opts: { catalog?: boolean; missing?: string[]; fail?: string[] } = {}) {
  const calls: string[] = []
  vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
    const url = String(input)
    const rel = url.slice(url.indexOf('/data/') + '/data/'.length)
    calls.push(rel)
    if (rel === 'catalog.json' && opts.catalog === false) throw new TypeError('Failed to fetch')
    if (opts.fail?.includes(rel)) throw new TypeError('Failed to fetch')
    if (opts.missing?.includes(rel)) return new Response('{}', { status: 404 })
    if (rel === 'barcodes.json') {
      return barcodes ? new Response(JSON.stringify(barcodes), { status: 200 }) : new Response('{}', { status: 404 })
    }
    return repoData(rel)
  })
  return calls
}

/** The window as the shell opens it: only once the shelf is in, and gone again on Done. */
function Harness({ deps, onCode }: { deps: ScanDeps; onCode?: (code: string) => void }) {
  const account = useAccount()
  const [open, setOpen] = useState(true)
  if (account.status !== 'signed-in' || account.collection.status !== 'ready') return <p>loading</p>
  return open ? <ScanDialog deps={deps} onCode={onCode} onClose={() => setOpen(false)} /> : <p>closed</p>
}

function renderScanner(
  deps: ScanDeps,
  seed: Pick<NonNullable<Parameters<typeof memoryBackend>[0]>, 'collection' | 'codes' | 'lookup'> = {},
  /** Changes the backend before the window opens, e.g. to make a write slow or fail. */
  tweak?: (backend: ShelfBackend) => void,
  onCode?: (code: string) => void,
  games: GameSource = fakeGames([]).source,
) {
  const { backend, state } = memoryBackend({ user: testUser, ...seed })
  tweak?.(backend)
  render(
    <MemoryRouter>
      <GameSourceContext.Provider value={games}>
        <AccountProvider backend={() => Promise.resolve(backend)}>
          <Harness deps={deps} onCode={onCode} />
        </AccountProvider>
      </GameSourceContext.Provider>
    </MemoryRouter>,
  )
  return state
}

const confirmFor = (title: string) => screen.findByRole('form', { name: `Add ${title}` }, { timeout: 3000 })
const takeOutFor = (title: string) => screen.findByRole('form', { name: `Take out ${title}` }, { timeout: 3000 })

/** A Bluetooth or USB reader in keyboard mode: the digits a few milliseconds apart, then Enter, aimed at no field. */
const readerScan = (code: string) => {
  for (const key of [...code, 'Enter']) fireEvent.keyDown(window, { key })
}

/** A copy already on the shelf, as the store keeps it. */
function copyOf(id: string, game_id: string, extra: Partial<CollectionItem> = {}): CollectionItem {
  return {
    id,
    game_id,
    condition: 'cib',
    added_at: '2026-10-01T12:00:00Z',
    paid_cents: null,
    acquired_on: null,
    notes: null,
    sold_cents: null,
    sold_on: null,
    edition: null,
    barcode: null,
    region: null,
    serial: null,
    ...extra,
  }
}

/** A promise the test settles by hand, for a write that is still on its way. */
function deferred<T>() {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

describe.skipIf(!present)('scanning a box onto the shelf', () => {
  beforeEach(() => {
    resetCache()
    serveData()
    vi.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue(undefined)
  })
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('finds the game and its edition, adds it as complete with what was paid, and waits for the next box', async () => {
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps)
    const user = userEvent.setup()

    await screen.findByText(/point the camera at the barcode/i)
    view.code = GREATEST_HITS
    const form = await confirmFor('Silent Hill 2')
    expect(form.textContent).toContain('Greatest Hits')
    expect(form.textContent).toContain('0 00001 00002 3')
    // Complete is chosen before anything is pressed: the box is in hand.
    expect(within(form).getByRole('button', { name: 'Complete' }).getAttribute('aria-pressed')).toBe('true')
    // Return adds: the default button has the focus once the window settles.
    await waitFor(() => expect(document.activeElement?.textContent).toBe('Add to Shelf'))

    await user.type(within(form).getByLabelText(/paid for silent hill 2/i), '12.50')
    await user.click(within(form).getByRole('button', { name: 'Add to Shelf' }))

    await waitFor(() => expect(state.copyOf('silent-hill-2-ps2')).toBeDefined())
    expect(state.copyOf('silent-hill-2-ps2')).toMatchObject({
      condition: 'cib',
      paid_cents: 1250,
      edition: 'greatest-hits',
      barcode: '0000001000023',
    })
    // The scanner asked for the price itself; no second window comes up between boxes.
    expect(screen.queryByRole('dialog', { name: /on the shelf/i })).toBeNull()
    const session = await screen.findByRole('list', { name: /added this session/i })
    expect(session.textContent).toMatch(/Silent Hill 2.*Complete.*Greatest Hits/)

    // Still in view, the same box is not read twice.
    await screen.findByText(/point the camera at the barcode/i)
    await new Promise((r) => setTimeout(r, 80))
    expect(screen.queryByRole('form', { name: 'Add Silent Hill 2' })).toBeNull()

    // Taken away and shown again, it is: a second copy of the same game.
    view.code = null
    await new Promise((r) => setTimeout(r, 60))
    view.code = BLACK_LABEL
    const again = await confirmFor('Silent Hill 2')
    expect(again.textContent).toMatch(/already on your shelf: 1 copy \(complete\)/i)
    expect(again.textContent).not.toContain('Greatest Hits')
  })

  it('takes a copy back off the shelf with Undo', async () => {
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps)
    const user = userEvent.setup()

    view.code = BLACK_LABEL
    const form = await confirmFor('Silent Hill 2')
    await user.click(within(form).getByRole('button', { name: 'Sealed' }))
    await user.click(within(form).getByRole('button', { name: 'Add to Shelf' }))
    await waitFor(() => expect(state.copyOf('silent-hill-2-ps2')?.condition).toBe('new'))

    await user.click(await screen.findByRole('button', { name: 'Undo Silent Hill 2' }))
    await waitFor(() => expect(state.copyOf('silent-hill-2-ps2')).toBeUndefined())
    expect(screen.queryByRole('list', { name: /added this session/i })).toBeNull()
  })

  it('pairs a barcode it does not know with the game picked by hand, and knows it from then on', async () => {
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps)
    const user = userEvent.setup()

    view.code = '4900000000108'
    expect(await screen.findByText(/which game is this/i, undefined, { timeout: 3000 })).toBeDefined()
    expect(document.body.textContent).toContain('4 900000 000108')
    // The unknown box is queued for the scheduled lookup as well.
    await waitFor(() => expect(state.requests.has('4900000000108')).toBe(true))
    await user.type(screen.getByLabelText(/find the game/i), 'silent hill 2')
    const hits = await screen.findByRole('list', { name: /matching games/i })
    await user.click(within(hits).getAllByRole('button')[0])

    const form = await confirmFor('Silent Hill 2')
    await user.click(within(form).getByRole('button', { name: 'Add to Shelf' }))
    await waitFor(() => expect(state.barcodePairs.get('4900000000108')).toBe('silent-hill-2-ps2'))
    expect(state.copyOf('silent-hill-2-ps2')).toMatchObject({ barcode: '4900000000108', edition: null })

    view.code = null
    await new Promise((r) => setTimeout(r, 60))
    view.code = '4900000000108'
    const again = await confirmFor('Silent Hill 2')
    expect(again.textContent).toMatch(/already on your shelf/i)
  })

  it('says why the camera did not open, and still takes the number typed by hand', async () => {
    const { deps } = fakeScanner({ camera: 'refused' })
    renderScanner(deps)
    const user = userEvent.setup()

    expect(await screen.findByText(/camera access was refused/i)).toBeDefined()
    await user.click(screen.getByRole('button', { name: 'Type Number…' }))
    const field = screen.getByLabelText(/the number under the bars/i)
    await user.type(field, '00000100001{Enter}')
    expect(await screen.findByText(/that is not a whole barcode/i)).toBeDefined()

    await user.clear(field)
    await user.type(field, '0 00001 00001 6{Enter}')
    const form = await confirmFor('Silent Hill 2')
    expect(form.textContent).toContain('0 00001 00001 6')
  })

  it('treats a missing barcode file as knowing no barcodes yet', async () => {
    resetCache()
    serveData(null)
    const { view, deps } = fakeScanner()
    renderScanner(deps)
    view.code = BLACK_LABEL
    expect(await screen.findByText(/which game is this/i, undefined, { timeout: 3000 })).toBeDefined()
  })

  it('steps back with Escape, closes with Escape, and turns the camera off when it closes', async () => {
    const { view, track, deps } = fakeScanner()
    renderScanner(deps)
    const user = userEvent.setup()

    view.code = BLACK_LABEL
    await confirmFor('Silent Hill 2')
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('form', { name: 'Add Silent Hill 2' })).toBeNull())
    expect(screen.getByRole('dialog', { name: /scan barcode/i })).toBeDefined()

    await user.keyboard('{Escape}')
    expect(await screen.findByText('closed')).toBeDefined()
    expect(track.stop).toHaveBeenCalled()
  })
})

describe.skipIf(!present)('the scanner under a slow or failing store', () => {
  beforeEach(() => {
    resetCache()
    serveData()
    vi.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue(undefined)
  })
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('writes one copy however many times Add to Shelf is pressed while the first write is on its way', async () => {
    const { view, deps } = fakeScanner()
    const slow = deferred<void>()
    let calls = 0
    const state = renderScanner(deps, {}, (backend) => {
      const add = backend.addCopy
      backend.addCopy = async (copy) => {
        calls++
        await slow.promise
        return add(copy)
      }
    })
    const user = userEvent.setup()

    view.code = BLACK_LABEL
    const form = await confirmFor('Silent Hill 2')
    await waitFor(() => expect(document.activeElement?.textContent).toBe('Add to Shelf'))
    const button = within(form).getByRole('button', { name: 'Add to Shelf' })
    await user.keyboard('{Enter}')
    await user.keyboard('{Enter}')
    await user.click(button)
    await user.dblClick(button)
    slow.resolve()
    await waitFor(() => expect(state.copiesOf('silent-hill-2-ps2')).toHaveLength(1))
    await sleep(50)
    expect(calls).toBe(1)
    expect(state.copiesOf('silent-hill-2-ps2')).toHaveLength(1)
  })

  it('keeps the next box on screen when an earlier add finishes late', async () => {
    const { view, deps } = fakeScanner()
    const slow = deferred<void>()
    const state = renderScanner(deps, {}, (backend) => {
      const add = backend.addCopy
      backend.addCopy = async (copy) => {
        await slow.promise
        return add(copy)
      }
    })
    const user = userEvent.setup()

    view.code = BLACK_LABEL
    const first = await confirmFor('Silent Hill 2')
    await user.click(within(first).getByRole('button', { name: 'Add to Shelf' }))
    // Gave up waiting, went back to the camera, and held up the next box.
    await user.keyboard('{Escape}')
    view.code = BULLY
    await confirmFor('Bully')

    slow.resolve()
    await waitFor(() => expect(state.copyOf('silent-hill-2-ps2')).toBeDefined())
    await sleep(50)
    expect(screen.getByRole('form', { name: 'Add Bully' })).toBeDefined()
    expect(document.activeElement?.closest('form')?.getAttribute('aria-label')).toBe('Add Bully')
  })

  it('puts focus on the window after an add, so a second Return cannot close it', async () => {
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps)
    const user = userEvent.setup()

    view.code = BLACK_LABEL
    await confirmFor('Silent Hill 2')
    await waitFor(() => expect(document.activeElement?.textContent).toBe('Add to Shelf'))
    await user.keyboard('{Enter}')
    await waitFor(() => expect(state.copyOf('silent-hill-2-ps2')).toBeDefined())
    const dialog = screen.getByRole('dialog', { name: /scan barcode/i })
    await waitFor(() => expect(document.activeElement).toBe(dialog))
    await user.keyboard('{Enter}')
    expect(screen.queryByText('closed')).toBeNull()
    expect(screen.getByRole('dialog', { name: /scan barcode/i })).toBeDefined()
  })

  // A store from before 0004 names no copy, so an empty shelf there takes the
  // write: the copy is on the shelf, and saying otherwise invites a duplicate.
  it('lists a copy the store added without naming it, with no Undo to offer', async () => {
    const { view, deps } = fakeScanner()
    renderScanner(deps, {}, (backend) => {
      const add = backend.addCopy
      backend.addCopy = async (copy) => {
        const { id: _id, ...unnamed } = await add(copy)
        return unnamed
      }
    })
    const user = userEvent.setup()

    view.code = BLACK_LABEL
    const form = await confirmFor('Silent Hill 2')
    await user.click(within(form).getByRole('button', { name: 'Add to Shelf' }))
    const list = await screen.findByRole('list', { name: /added this session/i })
    expect(list.textContent).toContain('Silent Hill 2')
    expect(screen.queryByText(/was not added/i)).toBeNull()
    expect(screen.queryByRole('button', { name: 'Undo Silent Hill 2' })).toBeNull()
  })

  it('keeps the session row when Undo could not take the copy off the shelf', async () => {
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, {}, (backend) => {
      backend.removeCopy = async () => {
        throw new Error('offline')
      }
    })
    const user = userEvent.setup()

    view.code = BLACK_LABEL
    const form = await confirmFor('Silent Hill 2')
    await user.click(within(form).getByRole('button', { name: 'Add to Shelf' }))
    await user.click(await screen.findByRole('button', { name: 'Undo Silent Hill 2' }))
    expect(await screen.findByText(/was not taken off/i)).toBeDefined()
    expect(screen.getByRole('list', { name: /added this session/i }).textContent).toContain('Silent Hill 2')
    expect(state.copyOf('silent-hill-2-ps2')).toBeDefined()
  })

  it('lets the camera go while the page is hidden and opens it again on return', async () => {
    const { track, deps } = fakeScanner()
    renderScanner(deps)
    await screen.findByText(/point the camera at the barcode/i)
    expect(deps.openCamera).toHaveBeenCalledTimes(1)

    let visibility: DocumentVisibilityState = 'hidden'
    const spy = vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => visibility)
    document.dispatchEvent(new Event('visibilitychange'))
    await waitFor(() => expect(track.stop).toHaveBeenCalled())

    visibility = 'visible'
    document.dispatchEvent(new Event('visibilitychange'))
    await waitFor(() => expect(deps.openCamera).toHaveBeenCalledTimes(2))
    await screen.findByText(/point the camera at the barcode/i)
    spy.mockRestore()
  })

  it('never sends a known box to be paired by hand when the game list did not load', async () => {
    resetCache()
    serveData(index, { catalog: false })
    const { view, deps } = fakeScanner()
    renderScanner(deps)
    const user = userEvent.setup()

    view.code = BLACK_LABEL
    expect(await screen.findByText(/game list did not load/i, undefined, { timeout: 3000 })).toBeDefined()
    expect(screen.queryByText(/which game is this/i)).toBeNull()
    // Typed by hand, the same refusal, and still no pairing step.
    await user.click(screen.getByRole('button', { name: 'Type Number…' }))
    await user.type(screen.getByLabelText(/the number under the bars/i), `${BLACK_LABEL}{Enter}`)
    expect(screen.queryByText(/which game is this/i)).toBeNull()
  })

  it('offers no typed number or photo until it knows the catalog, the barcodes and your pairings', async () => {
    const { deps } = fakeScanner()
    const never = deferred<never>()
    renderScanner({ ...deps, pairsTimeout: 60_000 }, {}, (backend) => {
      backend.listBarcodePairs = () => never.promise
    })
    const dialog = await screen.findByRole('dialog', { name: /scan barcode/i })
    expect(within(dialog).getByRole('button', { name: 'Type Number…' }).hasAttribute('disabled')).toBe(true)
    expect(within(dialog).getByRole('button', { name: 'Choose Photo…' }).hasAttribute('disabled')).toBe(true)
    expect(within(dialog).getByRole('status').textContent).toMatch(/starting/i)
  })

  it('starts scanning without your pairings when they are slow, and merges them when they come', async () => {
    const { view, deps } = fakeScanner()
    const late = deferred<{ code: string; game_id: string }[]>()
    renderScanner({ ...deps, pairsTimeout: 50 }, {}, (backend) => {
      backend.listBarcodePairs = () => late.promise
    })
    const user = userEvent.setup()

    // Scanning starts on the catalog alone.
    view.code = GREATEST_HITS
    await confirmFor('Silent Hill 2')
    await user.keyboard('{Escape}')

    // The pairings arrive late, and a box paired on another device now scans.
    late.resolve([{ code: '4900000000108', game_id: 'bully-ps2' }])
    await sleep(20)
    view.code = '4900000000108'
    expect(await confirmFor('Bully')).toBeDefined()
  })
})

describe.skipIf(!present)('opening the scanner', () => {
  // A browser with its own reader, as Android's Chrome is, so the window
  // never fetches the bundled one here.
  class NativeDetector {
    static getSupportedFormats = async () => ['upc_a', 'ean_13', 'upc_e']
    detect = async () => []
  }
  beforeEach(() => {
    resetCache()
    serveData()
    vi.stubGlobal('BarcodeDetector', NativeDetector)
  })
  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  function renderShell(route: string) {
    const { backend } = memoryBackend({ user: testUser })
    return render(
      <MemoryRouter initialEntries={[route]}>
        <AccountProvider backend={() => Promise.resolve(backend)}>
          <Routes>
            <Route path="/" element={<AppShell />}>
              <Route index element={<p>home page</p>} />
              <Route path="collection" element={<Collection />} />
            </Route>
          </Routes>
        </AccountProvider>
      </MemoryRouter>,
    )
  }

  it('opens from the Scan button beside the add field, and says plainly when there is no camera', async () => {
    renderShell('/collection')
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Scan' }, { timeout: 3000 }))
    const dialog = await screen.findByRole('dialog', { name: /scan barcode/i }, { timeout: 5000 })
    // jsdom has no camera; the window says so and offers the typed number.
    expect(await within(dialog).findByText(/cannot open a camera|secure \(https\)/i, undefined, { timeout: 5000 })).toBeDefined()
    expect(within(dialog).getByRole('button', { name: 'Type Number…' })).toBeDefined()
  })

  it('opens straight away from the home-screen shortcut', async () => {
    renderShell('/collection?scan=1')
    expect(await screen.findByRole('dialog', { name: /scan barcode/i }, { timeout: 5000 })).toBeDefined()
  })
})

describe.skipIf(!present)('the confirm card tells you about the game', () => {
  beforeEach(() => {
    resetCache()
    vi.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue(undefined)
  })
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('shows the cover, the year, publisher and genre, and the short about with its Wikipedia credit', async () => {
    serveData()
    const { view, deps } = fakeScanner()
    renderScanner(deps)

    view.code = BLACK_LABEL
    const form = await confirmFor('Silent Hill 2')
    expect(form.querySelector('img')?.getAttribute('src')).toBe('https://upload.wikimedia.org/wikipedia/en/9/95/Silent_Hill_2.jpg')
    expect(within(form).getByText('2001 · Konami · Survival horror')).toBeDefined()

    const about = await within(form).findByText(/^Silent Hill 2 is a 2001 survival horror video game/)
    // Clamped to a few lines, so the camera's next box is never far away;
    // the credit sits outside the clamp, where it can always be seen.
    expect(about.className).toContain('line-clamp-3')
    const credit = within(form).getByRole('link', { name: 'Wikipedia, CC BY-SA' })
    expect(credit.getAttribute('href')).toBe('https://en.wikipedia.org/wiki/Silent_Hill_2')
    expect(about.contains(credit)).toBe(false)
    // The facts arriving take nothing from the add: Return still adds.
    await waitFor(() => expect(document.activeElement?.textContent).toBe('Add to Shelf'))
  })

  it('shows the facts it has when the game has no page of its own to read the about from', async () => {
    serveData(index, { missing: ['games/silent-hill-2-ps2.json'] })
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps)
    const user = userEvent.setup()

    view.code = BLACK_LABEL
    const form = await confirmFor('Silent Hill 2')
    expect(within(form).getByText('2001 · Konami · Survival horror')).toBeDefined()
    await sleep(30)
    expect(within(form).queryByRole('link', { name: 'Wikipedia, CC BY-SA' })).toBeNull()
    await user.click(within(form).getByRole('button', { name: 'Add to Shelf' }))
    await waitFor(() => expect(state.copyOf('silent-hill-2-ps2')).toBeDefined())
  })
})

describe.skipIf(!present)('scanning a box off the shelf', () => {
  beforeEach(() => {
    resetCache()
    serveData()
    vi.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue(undefined)
  })
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('records a sale by default, with what it sold for and today, then waits for the next box', async () => {
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, {
      collection: [copyOf('sh2', 'silent-hill-2-ps2', { paid_cents: 1250 }), copyOf('bully', 'bully-ps2', { condition: 'loose' })],
    })
    const user = userEvent.setup()

    const add = await screen.findByRole('button', { name: 'Add' })
    // A box scanned is a box added until told otherwise.
    expect(add.getAttribute('aria-pressed')).toBe('true')
    await user.click(screen.getByRole('button', { name: 'Take Out' }))
    expect(screen.getByRole('button', { name: 'Take Out' }).getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByRole('status').textContent).toMatch(/box leaving the shelf/i)

    view.code = BLACK_LABEL
    const form = await takeOutFor('Silent Hill 2')
    expect(within(form).getByRole('radio', { name: /Complete · NTSC-U · paid \$12\.50/ })).toHaveProperty('checked', true)
    // The price is what a sale needs, so the field has the focus, and Return records the sale.
    const soldFor = within(form).getByLabelText('Sold for, in dollars')
    await waitFor(() => expect(document.activeElement).toBe(soldFor))
    expect(within(form).getByRole('button', { name: 'Record Sale' }).getAttribute('type')).toBe('submit')
    await user.type(soldFor, '40{Enter}')

    await waitFor(() => expect(state.collection.get('sh2')?.sold_cents).toBe(4000))
    expect(state.collection.get('sh2')).toMatchObject({ sold_on: today(), paid_cents: 1250 })
    const session = await screen.findByRole('list', { name: /taken out this session/i })
    expect(session.textContent).toMatch(/Silent Hill 2.*Complete.*sold for \$40\.00/)
    // Back on the camera, with the window holding focus so a reader's next scan is caught.
    const dialog = screen.getByRole('dialog', { name: /scan barcode/i })
    await waitFor(() => expect(document.activeElement).toBe(dialog))

    readerScan('0000002000015')
    const next = await takeOutFor('Bully')
    expect(within(next).getByRole('radio', { name: /Loose/ })).toBeDefined()
  })

  it('takes a copy off the shelf without a sale only once that is confirmed', async () => {
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, { collection: [copyOf('sh2', 'silent-hill-2-ps2', { paid_cents: 1250 })] })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: 'Take Out' }))
    view.code = BLACK_LABEL
    const form = await takeOutFor('Silent Hill 2')
    await user.click(within(form).getByRole('button', { name: 'Remove from Shelf…' }))
    // Asked first: a removal keeps no record, unlike a sale.
    expect(within(form).getByText(/without recording a sale/i)).toBeDefined()
    await user.click(within(form).getByRole('button', { name: 'Cancel' }))
    expect(state.collection.get('sh2')).toBeDefined()

    await user.click(within(form).getByRole('button', { name: 'Remove from Shelf…' }))
    await user.click(within(form).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(state.collection.get('sh2')).toBeUndefined())
    const session = await screen.findByRole('list', { name: /taken out this session/i })
    expect(session.textContent).toMatch(/Silent Hill 2.*removed/)
    expect(within(session).queryByRole('button', { name: /undo/i })).toBeNull()
  })

  it('says plainly when no copy of the game is on the shelf, sold ones not counting', async () => {
    const { view, deps } = fakeScanner()
    renderScanner(deps, {
      collection: [copyOf('old', 'silent-hill-2-ps2', { sold_cents: 3000, sold_on: '2026-11-01' })],
    })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: 'Take Out' }))
    view.code = BLACK_LABEL
    const form = await takeOutFor('Silent Hill 2')
    expect(form.textContent).toContain('No copy of Silent Hill 2 is on your shelf.')
    expect(within(form).queryByRole('button', { name: 'Record Sale' })).toBeNull()
    expect(within(form).queryByRole('button', { name: 'Remove from Shelf…' })).toBeNull()
    await waitFor(() => expect(document.activeElement?.textContent).toBe('OK'))
    await user.keyboard('{Enter}')
    await screen.findByText(/box leaving the shelf/i)
  })

  it('lists every copy with its condition, edition, region and paid, and starts on the one with this barcode', async () => {
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, {
      collection: [
        copyOf('first', 'silent-hill-2-ps2', { paid_cents: 1000 }),
        copyOf('reprint', 'silent-hill-2-ps2', {
          condition: 'loose',
          edition: 'greatest-hits',
          region: 'PAL',
          barcode: '0000001000023',
          paid_cents: 500,
        }),
      ],
    })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: 'Take Out' }))
    view.code = GREATEST_HITS
    const form = await takeOutFor('Silent Hill 2')
    const copies = within(form).getByRole('radiogroup', { name: /copies on your shelf/i })
    const [first, reprint] = within(copies).getAllByRole('radio')
    expect(first.closest('label')?.textContent).toMatch(/Complete · NTSC-U · paid \$10\.00/)
    expect(reprint.closest('label')?.textContent).toMatch(/Loose · Greatest Hits · PAL · paid \$5\.00/)
    expect(reprint).toHaveProperty('checked', true)

    // The other copy is the one that sold.
    await user.click(first)
    await user.type(within(form).getByLabelText('Sold for, in dollars'), '25')
    await user.click(within(form).getByRole('button', { name: 'Record Sale' }))
    await waitFor(() => expect(state.collection.get('first')?.sold_cents).toBe(2500))
    expect(state.collection.get('reprint')?.sold_on).toBeNull()
  })

  it('takes a reader scan that lands in the price field for the next box, not a price', async () => {
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, {
      collection: [copyOf('sh2', 'silent-hill-2-ps2'), copyOf('bully', 'bully-ps2', { condition: 'loose' })],
    })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: 'Take Out' }))
    view.code = BLACK_LABEL
    const form = await takeOutFor('Silent Hill 2')
    const field = within(form).getByLabelText('Sold for, in dollars')
    await waitFor(() => expect(document.activeElement).toBe(field))
    // A reader types into whatever has the focus; with the field focused, the next box arrives there.
    await user.type(field, `${BULLY}{Enter}`)
    const next = await takeOutFor('Bully')
    expect(within(next).getByLabelText('Sold for, in dollars')).toHaveProperty('value', '')
    expect(state.collection.get('sh2')?.sold_on).toBeNull()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('starts on a copy of the printing scanned when none was scanned from this barcode', async () => {
    const { view, deps } = fakeScanner()
    renderScanner(deps, {
      collection: [
        copyOf('first', 'silent-hill-2-ps2'),
        copyOf('reprint', 'silent-hill-2-ps2', { condition: 'loose', edition: 'greatest-hits' }),
      ],
    })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: 'Take Out' }))
    view.code = GREATEST_HITS
    const form = await takeOutFor('Silent Hill 2')
    expect(within(form).getByRole('radio', { name: /Loose · Greatest Hits/ })).toHaveProperty('checked', true)
    expect(within(form).getByRole('radio', { name: /Complete/ })).toHaveProperty('checked', false)
  })

  it('refuses a price it cannot read, and records a sale with no price when the field is left empty', async () => {
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, { collection: [copyOf('sh2', 'silent-hill-2-ps2')] })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: 'Take Out' }))
    view.code = BLACK_LABEL
    const form = await takeOutFor('Silent Hill 2')
    const field = within(form).getByLabelText('Sold for, in dollars')
    await user.type(field, 'forty{Enter}')
    expect(within(form).getByRole('alert').textContent).toMatch(/like 12\.50/)
    await user.clear(field)
    await user.type(field, '99999999{Enter}')
    expect(within(form).getByRole('alert').textContent).toMatch(/more than the shelf can record/)
    expect(state.collection.get('sh2')?.sold_on).toBeNull()

    await user.clear(field)
    await user.click(within(form).getByRole('button', { name: 'Record Sale' }))
    await waitFor(() => expect(state.collection.get('sh2')?.sold_on).toBe(today()))
    expect(state.collection.get('sh2')?.sold_cents).toBeNull()
    expect((await screen.findByRole('list', { name: /taken out this session/i })).textContent).toMatch(/Silent Hill 2.*sold/)
  })

  it('puts a sale back with Undo', async () => {
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, { collection: [copyOf('sh2', 'silent-hill-2-ps2')] })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: 'Take Out' }))
    view.code = BLACK_LABEL
    const form = await takeOutFor('Silent Hill 2')
    await user.type(within(form).getByLabelText('Sold for, in dollars'), '40{Enter}')
    await waitFor(() => expect(state.collection.get('sh2')?.sold_cents).toBe(4000))

    await user.click(await screen.findByRole('button', { name: 'Undo sale of Silent Hill 2' }))
    await waitFor(() => expect(state.collection.get('sh2')).toMatchObject({ sold_cents: null, sold_on: null }))
    expect(screen.queryByRole('list', { name: /taken out this session/i })).toBeNull()
  })

  it('keeps the copy on the shelf and says so when the sale did not save', async () => {
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, { collection: [copyOf('sh2', 'silent-hill-2-ps2')] }, (backend) => {
      backend.updateCopy = async () => {
        throw new Error('offline')
      }
    })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: 'Take Out' }))
    view.code = BLACK_LABEL
    const form = await takeOutFor('Silent Hill 2')
    await user.type(within(form).getByLabelText('Sold for, in dollars'), '40{Enter}')
    expect(await screen.findByText(/was not marked sold/i)).toBeDefined()
    expect(state.collection.get('sh2')?.sold_on).toBeNull()
    expect(screen.queryByRole('list', { name: /taken out this session/i })).toBeNull()
  })

  it('keeps the copy listed and says so when the removal did not go through', async () => {
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, { collection: [copyOf('sh2', 'silent-hill-2-ps2')] }, (backend) => {
      backend.removeCopy = async () => {
        throw new Error('offline')
      }
    })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: 'Take Out' }))
    view.code = BLACK_LABEL
    const form = await takeOutFor('Silent Hill 2')
    await user.click(within(form).getByRole('button', { name: 'Remove from Shelf…' }))
    await user.click(within(form).getByRole('button', { name: 'Remove' }))
    expect(await screen.findByText(/was not taken off the shelf/i)).toBeDefined()
    expect(state.collection.get('sh2')).toBeDefined()
    expect(screen.queryByRole('list', { name: /taken out this session/i })).toBeNull()
  })

  it('keeps the session row and says so when Undo could not put the sale back', async () => {
    const { view, deps } = fakeScanner()
    let failing = false
    const state = renderScanner(deps, { collection: [copyOf('sh2', 'silent-hill-2-ps2')] }, (backend) => {
      const update = backend.updateCopy
      backend.updateCopy = async (id, patch) => {
        if (failing) throw new Error('offline')
        return update(id, patch)
      }
    })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: 'Take Out' }))
    view.code = BLACK_LABEL
    const form = await takeOutFor('Silent Hill 2')
    await user.type(within(form).getByLabelText('Sold for, in dollars'), '40{Enter}')
    await waitFor(() => expect(state.collection.get('sh2')?.sold_cents).toBe(4000))
    failing = true
    await user.click(await screen.findByRole('button', { name: 'Undo sale of Silent Hill 2' }))
    expect(await screen.findByText(/sale of Silent Hill 2 was not undone/i)).toBeDefined()
    expect(screen.getByRole('list', { name: /taken out this session/i }).textContent).toContain('Silent Hill 2')
  })

  it('reaches Take Out from a typed number, a photo and a barcode reader, with no camera at all', async () => {
    const { view, deps } = fakeScanner({ camera: 'refused' })
    renderScanner(deps, { collection: [copyOf('sh2', 'silent-hill-2-ps2')] })
    const user = userEvent.setup()

    await screen.findByText(/camera access was refused/i)
    await user.click(screen.getByRole('button', { name: 'Take Out' }))

    await user.click(screen.getByRole('button', { name: 'Type Number…' }))
    await user.type(screen.getByLabelText(/the number under the bars/i), `${BLACK_LABEL}{Enter}`)
    await takeOutFor('Silent Hill 2')
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('form', { name: 'Take out Silent Hill 2' })).toBeNull())

    view.code = BLACK_LABEL
    await user.upload(screen.getByLabelText('Photo of a barcode'), new File(['x'], 'box.jpg', { type: 'image/jpeg' }))
    await takeOutFor('Silent Hill 2')
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('form', { name: 'Take out Silent Hill 2' })).toBeNull())

    readerScan(BLACK_LABEL)
    await takeOutFor('Silent Hill 2')
  })

  it('asks which game an unknown box is, and remembers the pairing once the copy is out', async () => {
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, { collection: [copyOf('sh2', 'silent-hill-2-ps2')] })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: 'Take Out' }))
    view.code = '4900000000108'
    expect(await screen.findByText(/which game is this/i, undefined, { timeout: 3000 })).toBeDefined()
    await user.type(screen.getByLabelText(/find the game/i), 'silent hill 2')
    await user.click(within(await screen.findByRole('list', { name: /matching games/i })).getAllByRole('button')[0])

    const form = await takeOutFor('Silent Hill 2')
    await user.click(within(form).getByRole('button', { name: 'Record Sale' }))
    await waitFor(() => expect(state.collection.get('sh2')?.sold_on).toBe(today()))
    await waitFor(() => expect(state.barcodePairs.get('4900000000108')).toBe('silent-hill-2-ps2'))
  })

  it('offers no way to take out on the price check counter, which never writes to the shelf', async () => {
    const { deps } = fakeScanner()
    renderScanner(deps, {}, undefined, () => {})
    await screen.findByRole('dialog', { name: /scan to the counter/i })
    expect(screen.queryByRole('button', { name: 'Take Out' })).toBeNull()
  })
})

// Made-up games and codes: nothing here is a real box. Made-Up Quest is a US
// PS2 game the catalog does not price, with a US box and a PAL box; Pretend
// Robo is a PAL game nobody has a code for; Nowhere Racer was released in
// none of the three regions.
const quest = libraryGame('made-up-quest-ps2', 'Made-Up Quest', 'ps2', 'NTSC-U', 2004)
const robo = libraryGame('pretend-robo-ps2', 'Pretend Robo', 'ps2', 'PAL', 2003)
const nowhere = libraryGame('nowhere-racer-ps2', 'Nowhere Racer', 'ps2', null)
const QUEST = fakeCode('200000000001')
const QUEST_PAL = fakeCode('200000000002')
const NOWHERE = fakeCode('200000000005')
const JAPANESE = fakeCode('490000000001')
// A made-up code the catalog's own barcodes give to Silent Hill 2.
const PRICED = fakeCode('200000000003')
const withPriced: BarcodeIndexFile = { ...index, codes: { ...index.codes, [PRICED]: { id: 'silent-hill-2-ps2' } } }
const codes = [
  codeRow(QUEST, quest, { serial: 'SLUS-00001' }),
  codeRow(QUEST_PAL, quest, { region: 'PAL', serial: 'SLES-00001' }),
  codeRow(NOWHERE, nowhere, { region: 'NTSC-J' }),
]

function gate() {
  let open!: () => void
  const promise = new Promise<void>((r) => (open = r))
  return { promise, open }
}

describe.skipIf(!present)('scanning a game the catalog does not price', () => {
  beforeEach(() => {
    resetCache()
    vi.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue(undefined)
  })
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it("finds it, shows the box's region and serial, says there is no price yet, and puts it on the shelf", async () => {
    const calls = serveData(index)
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, { codes })
    const user = userEvent.setup()

    view.code = QUEST
    const form = await confirmFor('Made-Up Quest')
    expect(form.textContent).toContain(`PS2 · NTSC-U · SLUS-00001 · ${formatBarcode(QUEST)}`)
    expect(form.textContent).toMatch(/no price yet: pricing starts with the next weekly check once it is on a shelf/i)
    expect(form.textContent).not.toMatch(/asking \$|no price at this condition/i)
    await waitFor(() => expect(document.activeElement?.textContent).toBe('Add to Shelf'))

    await user.click(within(form).getByRole('button', { name: 'Add to Shelf' }))
    await waitFor(() => expect(state.copyOf(quest.id)).toBeDefined())
    // The game is NTSC-U, like this box, so the copy names no region of its own.
    expect(state.copyOf(quest.id)).toMatchObject({ condition: 'cib', barcode: QUEST, serial: 'SLUS-00001', region: null, edition: null })
    // Known to the database: nothing to look up, and no game page to read an about from.
    expect(state.requests.size).toBe(0)
    expect(state.lookups).toEqual([QUEST])
    expect(calls).not.toContain(`games/${quest.id}.json`)
    expect((await screen.findByRole('list', { name: /added this session/i })).textContent).toContain('Made-Up Quest')
  })

  it("records a box of another release with that release's region", async () => {
    serveData(index)
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, { codes })
    const user = userEvent.setup()

    view.code = QUEST_PAL
    const form = await confirmFor('Made-Up Quest')
    expect(form.textContent).toContain('PS2 · PAL · SLES-00001')
    await user.click(within(form).getByRole('button', { name: 'Add to Shelf' }))
    await waitFor(() => expect(state.copyOf(quest.id)).toMatchObject({ region: 'PAL', serial: 'SLES-00001' }))
  })

  it('keeps the region printed on the box of a game released in none of the three', async () => {
    serveData(index)
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, { codes })
    const user = userEvent.setup()

    view.code = NOWHERE
    const form = await confirmFor('Nowhere Racer')
    await user.click(within(form).getByRole('button', { name: 'Add to Shelf' }))
    await waitFor(() => expect(state.copyOf(nowhere.id)).toMatchObject({ region: 'NTSC-J', serial: null }))
  })

  it('takes a copy of it out like any other', async () => {
    serveData(index)
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, { codes, collection: [copyOf('quest', quest.id, { barcode: QUEST })] })
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: 'Take Out' }))
    view.code = QUEST
    const form = await takeOutFor('Made-Up Quest')
    await user.type(within(form).getByLabelText(/sold for/i), '20')
    await user.click(within(form).getByRole('button', { name: 'Record Sale' }))
    await waitFor(() => expect(state.collection.get('quest')).toMatchObject({ sold_cents: 2000, sold_on: today() }))
  })

  it('pairs an unknown box with any released game, searching only once something is typed', async () => {
    serveData(index)
    const games = fakeGames([quest, robo])
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, { codes }, undefined, undefined, games.source)
    const user = userEvent.setup()

    view.code = JAPANESE
    expect(await screen.findByText(/which game is this/i, undefined, { timeout: 3000 })).toBeDefined()
    await waitFor(() => expect(state.requests.has(JAPANESE)).toBe(true))
    expect(games.calls.search).toEqual([])

    await user.type(screen.getByLabelText(/find the game/i), 'pretend')
    const hits = await screen.findByRole('list', { name: /matching games/i })
    const pick = await within(hits).findByRole('button', { name: /Pretend Robo/ })
    expect(pick.textContent).toMatch(/PS2.*no price yet/)
    expect(games.calls.search).toEqual(['pretend'])
    await user.click(pick)

    const form = await confirmFor('Pretend Robo')
    await user.click(within(form).getByRole('button', { name: 'Add to Shelf' }))
    await waitFor(() => expect(state.barcodePairs.get(JAPANESE)).toBe(robo.id))
    // A Japanese barcode on a PAL game: the copy says so.
    expect(state.copyOf(robo.id)).toMatchObject({ barcode: JAPANESE, region: 'NTSC-J' })

    // From then on the box scans as that game, by the pairing, without asking the database again.
    view.code = null
    await sleep(60)
    view.code = JAPANESE
    expect((await confirmFor('Pretend Robo')).textContent).toMatch(/already on your shelf/i)
    expect(state.lookups).toEqual([JAPANESE])
    expect(games.calls.byIds).toEqual([])
  })

  it('never offers a box for pairing when neither the database nor the catalog barcodes could be reached', async () => {
    serveData(index, { fail: ['barcodes.json'] })
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, { lookup: 'fail' })

    view.code = QUEST
    expect(await screen.findByText(/could not be reached/i, undefined, { timeout: 3000 })).toBeDefined()
    expect(screen.queryByText(/which game is this/i)).toBeNull()
    expect(state.requests.size).toBe(0)
  })

  it("says plainly when the day's lookups are used up, and still lets the person pair the box by hand", async () => {
    serveData(withPriced)
    const games = fakeGames([quest, robo])
    const { view, deps } = fakeScanner()
    const state = renderScanner(deps, { lookup: 'limit' }, undefined, undefined, games.source)
    const user = userEvent.setup()

    view.code = QUEST
    expect(await screen.findByText(/which game is this/i, undefined, { timeout: 3000 })).toBeDefined()
    expect(screen.getByText(/as many barcodes as a day allows/i)).toBeDefined()
    // Nobody could say whether the database knows it, so it is not queued as unknown.
    expect(state.requests.size).toBe(0)

    // Pairing is the person's own record, not a lookup: it works at the limit.
    await user.type(screen.getByLabelText(/find the game/i), 'pretend')
    await user.click(await within(await screen.findByRole('list', { name: /matching games/i })).findByRole('button', { name: /Pretend Robo/ }))
    const form = await confirmFor('Pretend Robo')
    await user.click(within(form).getByRole('button', { name: 'Add to Shelf' }))
    await waitFor(() => expect(state.barcodePairs.get(QUEST)).toBe(robo.id))
    expect(state.lookups).toEqual([QUEST])

    // A box the catalog barcodes have still scans.
    view.code = null
    await sleep(60)
    view.code = PRICED
    expect(await confirmFor('Silent Hill 2')).toBeDefined()
  })

  it('asks for a sign-in again when the session has run out', async () => {
    serveData(index)
    const { view, deps } = fakeScanner()
    renderScanner(deps, { lookup: 'signed-out' })
    view.code = QUEST
    expect(await screen.findByText(/sign in again/i, undefined, { timeout: 3000 })).toBeDefined()
    expect(screen.queryByText(/which game is this/i)).toBeNull()
  })

  it('drops an answer that comes back after the person has moved on', async () => {
    const slow = gate()
    serveData(index)
    const { view, deps } = fakeScanner()
    renderScanner(deps, { codes }, (backend) => {
      const ask = backend.lookupBarcode.bind(backend)
      backend.lookupBarcode = async (code) => {
        await slow.promise
        return ask(code)
      }
    })
    const user = userEvent.setup()

    view.code = QUEST
    await waitFor(() => expect(screen.getAllByRole('status').map((p) => p.textContent).join('\n')).toContain(`Looking up ${formatBarcode(QUEST)}…`), {
      timeout: 3000,
    })
    await user.keyboard('{Escape}')
    await screen.findByText(/point the camera at the barcode/i)
    view.code = null
    slow.open()
    await sleep(60)
    expect(screen.queryByRole('form', { name: 'Add Made-Up Quest' })).toBeNull()
    expect(screen.getByRole('dialog', { name: /scan barcode/i })).toBeDefined()
  })

  it('names it on the counter with no price, and keeps the camera on for the next box', async () => {
    serveData(withPriced)
    const { view, deps } = fakeScanner()
    const seen: string[] = []
    renderScanner(deps, { codes }, undefined, (code) => seen.push(code))

    view.code = QUEST
    const row = (await screen.findByText('Made-Up Quest', undefined, { timeout: 3000 })).closest('li')!
    expect(row.textContent).toMatch(/no price yet/i)
    view.code = null
    await sleep(60)
    view.code = PRICED
    expect(await screen.findByText('Silent Hill 2', undefined, { timeout: 3000 })).toBeDefined()
    expect(seen).toEqual([QUEST, PRICED])
  })
})
