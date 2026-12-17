import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { ExternalLink } from 'lucide-react'
import { useAccount, messageOf } from '@/lib/account'
import { useJson, type Loadable } from '@/lib/data'
import {
  HUNT_PLATFORMS,
  HUNT_PLATFORM_LABELS,
  SOURCE_LABELS,
  ageLabel,
  loadFilters,
  matches,
  mergeListings,
  parseReais,
  reais,
  reasonText,
  saveFilters,
  visibleListings,
  type HuntFilters,
  type HuntListing,
  type ShelfView,
} from '@/lib/hunt'
import { useKnownGames } from '@/lib/library'
import type { CatalogFile } from '@/lib/types'
import { MacCheckbox } from '@/components/MacCheckbox'
import { Message } from '@/components/States'
import { Window } from '@/components/Window'

/*
  The hunt panel. It is in Portuguese because the marketplaces it reads are
  Brazilian and so are the people let in. Anyone else gets the same window a
  wrong address gets, so the page does not announce itself.
*/

export function Hunt() {
  const account = useAccount()
  if (account.status === 'loading' || account.hunter === null) {
    return (
      <Window title="Loading…">
        <p className="pixel text-[0.6rem]">Reading disk…</p>
      </Window>
    )
  }
  if (!account.hunter) {
    return <Message title="Page not found" detail="Use the navigation to pick a board." />
  }
  return <HuntPanel />
}

// The pixel font has no accented capitals ("HÁ", "SÃO PAULO" lose their
// marks), so the panel's small labels use the mono face instead of eyebrow.
const label = 'font-mono text-[0.62rem] font-semibold uppercase tracking-wide text-[var(--muted-foreground)]'
const field =
  'bevel-in h-7 w-full border-2 border-[var(--border)] bg-[var(--card)] px-2 text-xs outline-none placeholder:text-[var(--muted-foreground)]'
const toggle = (active: boolean) =>
  `press border-2 border-[var(--border)] px-2 py-1 text-[0.7rem] font-semibold ${
    active ? 'bevel-in bg-[var(--accent)] text-[var(--accent-foreground)]' : 'bevel bg-[var(--secondary)]'
  }`

function HuntPanel() {
  const account = useAccount()
  const { listHunt, watchHunt } = account
  const [listings, setListings] = useState<Loadable<HuntListing[]>>({ status: 'loading' })
  // Listings first seen while the panel is open: the ones worth a look now.
  const [fresh, setFresh] = useState<ReadonlySet<string>>(new Set())
  const known = useRef(new Set<string>())
  const [filters, setFilters] = useState<HuntFilters>(loadFilters)
  const [now, setNow] = useState(() => Date.now())

  useEffect(() => {
    let live = true
    let firstDone = false
    // The first read is what was there when the panel opened. The channel
    // only hears what is written after it joins, so each join (the first one
    // and any after a dropped connection) reads again to fill the gap. Reads
    // and live rows meet in mergeListings, where the newer copy of a listing
    // wins whichever arrived last.
    const read = (first: boolean) =>
      listHunt().then(
        (rows) => {
          if (!live) return
          const unseen = rows.filter((r) => !known.current.has(r.id)).map((r) => r.id)
          for (const r of rows) known.current.add(r.id)
          if (first) {
            firstDone = true
            // A change to an old listing can arrive live before this read
            // does; it is not new, so it loses the badge here.
            const wasThere = new Set(rows.map((r) => r.id))
            setFresh((f) => new Set([...f].filter((id) => !wasThere.has(id))))
          } else if (firstDone && unseen.length > 0) {
            // Written while the channel was away: new to this visit.
            setFresh((f) => new Set([...f, ...unseen]))
          }
          setListings((cur) => ({ status: 'ready', data: mergeListings(rows, cur.status === 'ready' ? cur.data : []) }))
        },
        (e: unknown) => {
          // A failed read never takes away what is on screen. Only the first
          // read reports, and only when there is nothing to show; a re-read
          // that fails leaves the list as it was.
          if (!live || !first) return
          setListings((cur) => (cur.status === 'ready' ? cur : { status: 'error', error: messageOf(e) }))
        },
      )
    const stop = watchHunt(
      (row) => {
        if (!live) return
        if (!known.current.has(row.id)) {
          known.current.add(row.id)
          if (row.active) setFresh((f) => new Set(f).add(row.id))
        }
        setListings((cur) => ({ status: 'ready', data: mergeListings(cur.status === 'ready' ? cur.data : [], [row]) }))
      },
      () => void read(false),
    )
    void read(true)
    return () => {
      live = false
      stop()
    }
  }, [listHunt, watchHunt])

  // "há 5 min" moves on its own; the rules never read the clock themselves.
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 60_000)
    return () => clearInterval(t)
  }, [])

  const set = (patch: Partial<HuntFilters>) =>
    setFilters((f) => {
      const next = { ...f, ...patch }
      saveFilters(next)
      return next
    })

  const shelf: ShelfView = useMemo(
    () => ({ owns: (id) => account.copiesOf(id).length > 0, saved: (id) => account.isSaved(id) }),
    [account],
  )
  // Retired listings stay in the state, so a late copy of them cannot come
  // back; they are only left out here.
  const rows = listings.status === 'ready' ? visibleListings(listings.data) : []
  const shown = rows.filter((l) => matches(l, filters, shelf))
  const freshShown = shown.filter((l) => fresh.has(l.id)).length

  const catalog = useJson<CatalogFile>('catalog.json')
  const ids = useMemo(() => [...new Set(rows.flatMap((l) => l.game_ids))], [rows])
  const games = useKnownGames(ids, catalog)

  if (listings.status === 'loading') {
    return (
      <Window title="Caça">
        <p className="pixel text-[0.6rem]">Lendo os anúncios…</p>
      </Window>
    )
  }
  if (listings.status === 'error') {
    return <Message title="Não deu para ler os anúncios" detail={listings.error} />
  }

  return (
    <div lang="pt-BR" className="space-y-4">
      <Window title="Caça · filtros" order={0}>
        <Filters filters={filters} set={set} />
      </Window>
      <Window
        title={`Caça · ${shown.length} de ${rows.length}${freshShown > 0 ? ` · ${freshShown} novos` : ''}`}
        bodyClassName="p-0"
        stripe
        order={1}
      >
        {shown.length === 0 ? (
          <p className="p-3 text-xs">
            {rows.length === 0
              ? 'Nenhum anúncio ainda. Assim que o robô achar um, ele aparece aqui sozinho.'
              : 'Nenhum anúncio passa nesses filtros.'}
          </p>
        ) : (
          <ul aria-label="Anúncios">
            {shown.map((l) => (
              <Row key={l.id} l={l} isNew={fresh.has(l.id)} now={now} shelf={shelf} titleOf={(id) => games.byId.get(id)?.title ?? id} />
            ))}
          </ul>
        )}
        <p className="border-t border-[var(--input)] p-3 text-[0.65rem] text-[var(--muted-foreground)]">
          A régua é a mediana do eBay convertida e trazida para o Brasil (×1,95). Original, cópia ou dúvida é o que o
          título sugere, não uma verificação: peça foto da etiqueta, do verso e da placa antes de pagar.
        </p>
      </Window>
    </div>
  )
}

function Filters({ filters: f, set }: { filters: HuntFilters; set: (patch: Partial<HuntFilters>) => void }) {
  const [max, setMax] = useState(f.max_cents === null ? '' : String(f.max_cents / 100).replace('.', ','))
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2" role="group" aria-label="Plataforma">
        <button type="button" aria-pressed={f.platform === ''} className={toggle(f.platform === '')} onClick={() => set({ platform: '' })}>
          Todas
        </button>
        {HUNT_PLATFORMS.map((p) => (
          <button key={p} type="button" aria-pressed={f.platform === p} className={toggle(f.platform === p)} onClick={() => set({ platform: p })}>
            {HUNT_PLATFORM_LABELS[p]}
          </button>
        ))}
      </div>
      <div className="flex flex-wrap items-center gap-2" role="group" aria-label="Original ou cópia">
        {(
          [
            ['no-copy', 'Sem cópias'],
            ['original', 'Só originais'],
            ['all', 'Tudo'],
          ] as const
        ).map(([v, label]) => (
          <button key={v} type="button" aria-pressed={f.authenticity === v} className={toggle(f.authenticity === v)} onClick={() => set({ authenticity: v })}>
            {label}
          </button>
        ))}
      </div>
      <div className="flex flex-wrap items-center gap-2" role="group" aria-label="Abaixo da régua">
        {(
          [
            [null, 'Qualquer preço'],
            [20, '20% abaixo'],
            [40, '40% abaixo'],
          ] as const
        ).map(([v, label]) => (
          <button key={label} type="button" aria-pressed={f.min_discount === v} className={toggle(f.min_discount === v)} onClick={() => set({ min_discount: v })}>
            {label}
          </button>
        ))}
      </div>
      <div className="flex flex-wrap items-end gap-3">
        <label className="w-28">
          <span className={label}>Até R$</span>
          <input
            inputMode="decimal"
            value={max}
            onChange={(e) => {
              setMax(e.target.value)
              set({ max_cents: parseReais(e.target.value) })
            }}
            className={field}
            placeholder="sem limite"
          />
        </label>
        <label className="w-16">
          <span className={label}>UF</span>
          <input
            value={f.state}
            maxLength={2}
            onChange={(e) => set({ state: e.target.value.toUpperCase().replace(/[^A-Z]/g, '') })}
            className={field}
            placeholder="BR"
          />
        </label>
        <label className="min-w-0 flex-1 basis-[12rem]">
          <span className={label}>No título</span>
          <input type="search" value={f.text} onChange={(e) => set({ text: e.target.value })} className={field} placeholder="zelda, cib, lacrado…" />
        </label>
      </div>
      <div className="flex flex-wrap gap-4">
        <MacCheckbox checked={f.hide_owned} onChange={(v) => set({ hide_owned: v })}>
          Esconder o que já tenho
        </MacCheckbox>
        <MacCheckbox checked={f.saved_only} onChange={(v) => set({ saved_only: v })}>
          Só jogos salvos
        </MacCheckbox>
      </div>
    </div>
  )
}

const AUTH_LABEL: Record<HuntListing['authenticity'], string> = {
  original: 'Original',
  copy: 'Cópia?',
  unknown: 'Sem sinal',
}

function Row({
  l,
  isNew,
  now,
  shelf,
  titleOf,
}: {
  l: HuntListing
  isNew: boolean
  now: number
  shelf: ShelfView
  titleOf: (id: string) => string
}) {
  const where = [l.city, l.state].filter(Boolean).join('/')
  const meta = [l.platform ? (HUNT_PLATFORM_LABELS[l.platform] ?? l.platform.toUpperCase()) : null, SOURCE_LABELS[l.source], where, ageLabel(l.first_seen_at, now)]
    .filter(Boolean)
    .join(' · ')
  const off = l.discount_pct
  return (
    <li className="flex gap-3 border-b border-[var(--input)] p-3 last:border-0 hover:bg-[var(--secondary)]" aria-label={l.title}>
      {l.thumb_url ? (
        // The marketplace's own picture, linked: the panel keeps no copy.
        <img src={l.thumb_url} alt="" loading="lazy" referrerPolicy="no-referrer" className="size-12 shrink-0 border-2 border-[var(--border)] object-cover sm:size-16" />
      ) : (
        <span className="size-12 shrink-0 border-2 border-dashed border-[var(--input)] sm:size-16" aria-hidden />
      )}
      <div className="min-w-0 flex-1">
        <div className="flex items-start justify-between gap-3">
          <a href={l.url} target="_blank" rel="noopener noreferrer" className="inline-flex min-w-0 items-start gap-1 text-xs font-semibold hover:text-[var(--primary)]">
            <span className="break-words">{l.title}</span>
            <ExternalLink className="mt-0.5 size-3 shrink-0" aria-hidden />
          </a>
          <div className="flex shrink-0 flex-col items-end text-right">
            <span className="tabular text-sm font-bold">{reais(l.price_cents)}</span>
            {off !== null && (
              <span
                className={`tabular mt-0.5 border px-1 text-[0.7rem] font-bold ${
                  off >= 20 ? 'border-[var(--border)] bg-[var(--accent)] text-[var(--accent-foreground)]' : 'border-transparent text-[var(--muted-foreground)]'
                }`}
              >
                {off >= 0 ? `−${off}%` : `+${-off}%`}
              </span>
            )}
          </div>
        </div>
        <p className="mt-0.5 text-[0.68rem] text-[var(--muted-foreground)]">
          {meta}
          {isNew && <span className={`${label} ml-1.5 border border-[var(--border)] bg-[var(--accent)] px-1 text-[var(--accent-foreground)]`}>Novo</span>}
        </p>
        <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-[0.65rem]">
          <span className={`border px-1 ${l.authenticity === 'copy' ? 'border-[var(--destructive)] font-semibold text-[var(--destructive)]' : 'border-[var(--border)] bg-[var(--card)]'}`}>
            {AUTH_LABEL[l.authenticity]}
          </span>
          {l.ref_cents !== null && <span>régua {reais(l.ref_cents)}</span>}
          {l.reasons.map((r) => (
            <span key={r} className="text-[var(--muted-foreground)]">
              {reasonText(r)}
            </span>
          ))}
        </div>
        {l.game_ids.length > 0 && (
          <p className="mt-1 flex flex-wrap gap-x-3 gap-y-0.5 text-[0.7rem]">
            {l.game_ids.map((id) => (
              <span key={id}>
                <Link to={`/g/${id}`} className="underline">
                  {titleOf(id)}
                </Link>
                {shelf.owns(id) && <span className={`${label} ml-1`}>na estante</span>}
                {shelf.saved(id) && <span className={`${label} ml-1`}>salvo</span>}
              </span>
            ))}
          </p>
        )}
      </div>
    </li>
  )
}
