import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { AccountProvider } from '../lib/account'
import { resetCache } from '../lib/data'
import { GameSourceContext } from '../lib/library'
import type { ShelfBackend } from '../lib/shelf'
import { memoryBackend, testUser } from '../lib/shelf-memory'
import { AppShell } from '../components/AppShell'
import { fakeGames, libraryGame } from '../test/fake-library'
import { listing } from '../test/hunt'
import { Hunt } from './Hunt'

const kart = libraryGame('test-kart-n64', 'Test Kart 64', 'n64')

const original = listing({
  id: 'olx:1000000001',
  title: 'Test Kart 64 original Playtronic',
  price_cents: 15000,
  authenticity: 'original',
  game_ids: [kart.id],
  ref_cents: 24000,
  discount_pct: 38,
  reasons: ['original:playtronic'],
  first_seen_at: '2026-12-16T11:00:00Z',
})
const copy = listing({
  id: 'olx:1000000002',
  title: 'Fita paralela 64',
  price_cents: 3000,
  state: 'RJ',
  city: 'Niterói',
  authenticity: 'copy',
  reasons: ['copy:paralela'],
  first_seen_at: '2026-12-16T10:00:00Z',
})

function renderAt(backend: ShelfBackend, at = '/caca') {
  return render(
    <MemoryRouter initialEntries={[at]}>
      <GameSourceContext.Provider value={fakeGames([kart]).source}>
        <AccountProvider backend={() => Promise.resolve(backend)}>
          <Routes>
            <Route path="/" element={<AppShell />}>
              <Route index element={<p>home page</p>} />
              <Route path="caca" element={<Hunt />} />
            </Route>
          </Routes>
        </AccountProvider>
      </GameSourceContext.Provider>
    </MemoryRouter>,
  )
}

const list = () => screen.findByRole('list', { name: 'Anúncios' })
const rowNames = (ul: HTMLElement) => within(ul).getAllByRole('listitem').map((li) => li.getAttribute('aria-label'))
const huntLinks = () => screen.queryAllByRole('link', { name: /caça/i })

beforeEach(() => {
  resetCache()
  localStorage.clear()
  vi.stubGlobal('fetch', async (input: RequestInfo | URL) =>
    String(input).endsWith('catalog.json')
      ? new Response(JSON.stringify({ as_of: '2026-12-16', games: [] }), { status: 200 })
      : new Response('not found', { status: 404 }),
  )
})

describe('the hunt panel stays shut to anyone not let in', () => {
  it('answers a signed-in outsider like a wrong address, with no way in from the sidebar', async () => {
    const { backend } = memoryBackend({ user: testUser, hunt: [original] })
    renderAt(backend)
    expect(await screen.findByText('Page not found', { selector: 'p' })).toBeDefined()
    expect(huntLinks()).toHaveLength(0)
    expect(document.body.textContent).not.toContain(original.title)
  })

  it('answers a signed-out visitor the same way', async () => {
    const { backend } = memoryBackend({ user: null, hunters: [testUser.id], hunt: [original] })
    renderAt(backend)
    expect(await screen.findByText('Page not found', { selector: 'p' })).toBeDefined()
    expect(huntLinks()).toHaveLength(0)
  })

  it('stays hidden, and says nothing, on a store without migration 0010', async () => {
    const { backend } = memoryBackend({ user: testUser, hunters: [testUser.id], noHunt: true })
    renderAt(backend)
    expect(await screen.findByText('Page not found', { selector: 'p' })).toBeDefined()
    expect(document.body.textContent).not.toMatch(/is_hunter/)
  })
})

describe('a member hunts', () => {
  it('finds the panel in the sidebar and sees the listings, copies hidden until asked for', async () => {
    const { backend } = memoryBackend({ user: testUser, hunters: [testUser.id], hunt: [original, copy] })
    renderAt(backend, '/')
    const user = userEvent.setup()
    await waitFor(() => expect(huntLinks().length).toBeGreaterThan(0))
    await user.click(huntLinks()[0]!)

    const ul = await list()
    expect(rowNames(ul)).toEqual([original.title])
    const row = within(ul).getByRole('listitem', { name: original.title })
    const out = within(row).getByRole('link', { name: original.title })
    expect(out.getAttribute('href')).toBe(original.url)
    expect(out.getAttribute('target')).toBe('_blank')
    expect(out.getAttribute('rel')).toContain('noopener')
    expect(row.textContent).toContain('R$ 150')
    expect(row.textContent).toContain('−38%')
    expect(row.textContent).toContain('régua R$ 240')
    expect(row.textContent).toContain('original: “playtronic”')

    await user.click(screen.getByRole('button', { name: 'Tudo' }))
    expect(rowNames(await list())).toEqual([original.title, copy.title])
    expect(within(await list()).getByRole('listitem', { name: copy.title }).textContent).toContain('cópia? “paralela”')
  })

  it('links the games a listing names and says which are on the shelf', async () => {
    const { backend } = memoryBackend({
      user: testUser,
      hunters: [testUser.id],
      hunt: [original],
      collection: [{ game_id: kart.id, condition: 'loose', added_at: '2026-09-07T00:00:00Z' }],
    })
    renderAt(backend)
    const row = within(await list()).getByRole('listitem', { name: original.title })
    const game = await within(row).findByRole('link', { name: kart.title })
    expect(game.getAttribute('href')).toBe(`/g/${kart.id}`)
    expect(row.textContent).toContain('na estante')

    // Hiding what is owned hides a listing whose every game is on the shelf.
    await userEvent.setup().click(screen.getByRole('checkbox', { name: 'Esconder o que já tenho' }))
    await waitFor(() => expect(document.body.textContent).toContain('Nenhum anúncio passa nesses filtros.'))
  })

  it('holds a price limit typed in reais', async () => {
    const cheap = listing({ id: 'olx:1000000003', title: 'Test Golf 64', price_cents: 8000, first_seen_at: '2026-12-16T09:00:00Z' })
    const { backend } = memoryBackend({ user: testUser, hunters: [testUser.id], hunt: [original, cheap] })
    renderAt(backend)
    await list()
    await userEvent.setup().type(screen.getByRole('textbox', { name: 'Até R$' }), '100')
    await waitFor(async () => expect(rowNames(await list())).toEqual([cheap.title]))
  })

  it('shows a listing the moment the collector writes it, marked new, and follows it after', async () => {
    const { backend, state } = memoryBackend({ user: testUser, hunters: [testUser.id], hunt: [original] })
    renderAt(backend)
    await list()
    expect(state.huntWatchers).toBe(1)

    const arrived = listing({ id: 'olx:1000000009', title: 'Test Kart 64 CIB', price_cents: 20000, first_seen_at: '2026-12-16T12:00:00Z' })
    act(() => state.pushHunt(arrived))
    const ul = await list()
    await waitFor(() => expect(rowNames(ul)).toEqual([arrived.title, original.title]))
    expect(within(ul).getByRole('listitem', { name: arrived.title }).textContent).toContain('Novo')
    expect(within(ul).getByRole('listitem', { name: original.title }).textContent).not.toContain('Novo')
    expect(document.body.textContent).toContain('1 novos')

    act(() => state.pushHunt({ ...arrived, price_cents: 17000 }))
    await waitFor(() => expect(within(ul).getByRole('listitem', { name: arrived.title }).textContent).toContain('R$ 170'))

    act(() => state.pushHunt({ ...arrived, active: false }))
    await waitFor(() => expect(rowNames(ul)).toEqual([original.title]))
  })

  it('keeps a listing that arrives while the first read is still on its way', async () => {
    let release = () => {}
    const huntHold = new Promise<void>((r) => (release = r))
    const { backend, state } = memoryBackend({ user: testUser, hunters: [testUser.id], hunt: [original], huntHold })
    renderAt(backend)
    await waitFor(() => expect(state.huntWatchers).toBe(1))
    const arrived = listing({ id: 'olx:1000000009', title: 'Test Kart 64 CIB', first_seen_at: '2026-12-16T12:00:00Z' })
    act(() => state.pushHunt(arrived))
    await act(async () => release())
    await waitFor(async () => expect(rowNames(await list())).toEqual([arrived.title, original.title]))
  })

  it('stops listening when the panel closes', async () => {
    const { backend, state } = memoryBackend({ user: testUser, hunters: [testUser.id], hunt: [original] })
    const { unmount } = renderAt(backend)
    await list()
    expect(state.huntWatchers).toBe(1)
    unmount()
    expect(state.huntWatchers).toBe(0)
  })

  it('remembers the filters on this device', async () => {
    const { backend } = memoryBackend({ user: testUser, hunters: [testUser.id], hunt: [original] })
    const first = renderAt(backend)
    await list()
    await userEvent.setup().click(screen.getByRole('button', { name: 'PS2' }))
    await waitFor(() => expect(document.body.textContent).toContain('Nenhum anúncio passa nesses filtros.'))
    first.unmount()

    renderAt(backend)
    await waitFor(() => expect(screen.getByRole('button', { name: 'PS2' }).getAttribute('aria-pressed')).toBe('true'))
    expect(document.body.textContent).toContain('Nenhum anúncio passa nesses filtros.')
  })

  it('says so when there is nothing yet', async () => {
    const { backend } = memoryBackend({ user: testUser, hunters: [testUser.id] })
    renderAt(backend)
    expect(await screen.findByText(/Nenhum anúncio ainda/)).toBeDefined()
  })
})
