import { useMemo, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { ArrowLeft, ExternalLink } from 'lucide-react'
import {
  CartesianGrid,
  Line,
  LineChart,
  ReferenceLine,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'
import { useJson } from '@/lib/data'
import { useLibraryGame } from '@/lib/library'
import { conditionColor, formatDate, middleHalf, money } from '@/lib/format'
import { LANDED_FACTOR, useCurrency } from '@/lib/currency'
import {
  CONDITIONS,
  CONDITION_LABELS,
  PLATFORMS,
  PLATFORM_LABELS,
  type Condition,
  type GameDetail,
  type HistoryFile,
  type LatestFile,
  type Price,
} from '@/lib/types'
import { TrendPill } from '@/components/TrendPill'
import { Window } from '@/components/Window'
import { CRTScreen } from '@/components/CRTScreen'
import { GameAbout } from '@/components/GameAbout'
import { OwnControl, SaveButton, ShelfInvite } from '@/components/ShelfControls'
import { LoadError, Message } from '@/components/States'

const chip = 'bevel border-2 border-[var(--border)] bg-[var(--secondary)] px-2 py-1 text-[0.6rem]'
const btn = 'press bevel border-2 border-[var(--border)] bg-[var(--secondary)] px-3 py-1.5 text-xs font-semibold inline-flex items-center gap-1.5'

/**
 * What stands behind a median: how many sellers, where they cluster, and how
 * wide the middle half is. A single figure cannot say whether a $279 listing
 * is a fantasy or the top of a real range; the middle half can.
 */
function PriceFootnotes({ price }: { price: Price | undefined }) {
  if (!price) return null
  const half = middleHalf(price)
  return (
    <div className="tabular text-[0.65rem] text-[var(--muted-foreground)]">
      {price.mode_cents ? <p>mode {money(price.mode_cents)}</p> : null}
      {half && <p>middle half {half}</p>}
      <p>{price.n} asking prices</p>
    </div>
  )
}

/** In reais, what the copy costs brought in from the US: the asking median times the landing factor. */
function LandedNote({ cents }: { cents: number | null }) {
  const currency = useCurrency()
  if (currency.shown !== 'BRL' || cents == null) return null
  return (
    <p className="tabular text-[0.65rem] text-[var(--muted-foreground)]" title="×1.95: US shipping and forwarder, freight, 60% import duty, ICMS. An estimate.">
      landed ≈ {money(Math.round(cents * LANDED_FACTOR))}
    </p>
  )
}

export function Game() {
  const { id } = useParams()
  const [condition, setCondition] = useState<Condition>('cib')

  // Every id ends in its platform (the catalog loader enforces it), so the
  // three files a page needs are fetched at once instead of one after another.
  const platform = PLATFORMS.find((p) => id?.endsWith(`-${p}`))
  const history = useJson<HistoryFile>(id ? `history/${id}.json` : null)
  const detail = useJson<GameDetail>(id ? `games/${id}.json` : null)
  const board = useJson<LatestFile>(platform ? `latest/${platform}.json` : null)

  // A game with neither a history nor a page of its own may be one the
  // library names and the catalog does not price yet: the library is asked
  // then, and only then.
  const missing = history.status === 'error' && history.error === '404' && detail.status === 'error'
  const library = useLibraryGame(missing && id ? id : null)
  const libraryGame = missing ? library.game : null

  const game: GameDetail | undefined =
    detail.status === 'ready'
      ? detail.data
      : libraryGame
        ? { id: libraryGame.id, title: libraryGame.title, platform: libraryGame.platform, region: libraryGame.region, variant: 'none', info: libraryGame.info }
        : undefined
  const boardEntry = board.status === 'ready' ? board.data.games.find((g) => g.id === id) : undefined

  const series = useMemo(() => {
    if (history.status !== 'ready') return []
    const points = history.data.points
    // Points written by an older classifier are a different series. They stay
    // on the chart as a dashed tail so the change is visible, but they are
    // never joined to the current line as if the market had moved.
    const currentV = points.at(-1)?.v ?? 0
    return points
      .filter((p) => p[condition] != null)
      .map((p) => {
        const cents = p[condition] as number
        const current = (p.v ?? 0) === currentV
        return { date: p.d, current: current ? cents : null, older: current ? null : cents }
      })
  }, [history, condition])

  if (!id) return <Message title="No game selected" detail="Pick a game from any board." />
  if (history.status === 'loading') {
    return (
      <Window title="Loading…">
        <p className="pixel text-[0.6rem]">Reading disk…</p>
      </Window>
    )
  }
  // A game the collector has never priced has a detail file but no history
  // yet: it is new to the catalog, or too thinly listed to clear the
  // four-listing minimum. That is a state to show, not a failure to report.
  const unpriced = history.status === 'error' && history.error === '404'
  if (history.status === 'error' && !unpriced) return <LoadError what="this game's history" />
  if ((unpriced && detail.status === 'loading') || library.loading) {
    return (
      <Window title="Loading…">
        <p className="pixel text-[0.6rem]">Reading disk…</p>
      </Window>
    )
  }
  if (unpriced && detail.status === 'error' && !libraryGame) {
    return <Message title="No such game" detail="Nothing in the catalog has this id. Pick a game from any board." />
  }
  const points = history.status === 'ready' ? history.data.points : []

  const annotation = game?.annotation
  const info = game?.info
  const specs: [string, string][] = [
    ['Developer', info?.developer ?? ''],
    ['Publisher', info?.publisher ?? ''],
    ['Released', info?.year ? String(info.year) : ''],
    ['Genre', info?.genre ?? ''],
  ].filter((row): row is [string, string] => row[1] !== '')

  // The demand signal the collector publishes from the accounts: how many
  // people keep the game and how many want it, each only from three people up.
  const shelfLine = [
    game?.shelf?.owned ? `On ${game.shelf.owned} shelves` : null,
    game?.shelf?.saved ? `wanted by ${game.shelf.saved}` : null,
  ]
    .filter(Boolean)
    .join(' · ')

  const latest = points.at(-1)
  const available = CONDITIONS.filter((c) => points.some((p) => p[c] != null))
  const color = conditionColor(condition)
  const hasOlder = series.some((p) => p.older != null)
  const boundary = series.find((p) => p.current != null)?.date

  return (
    <div className="space-y-4">
      <Window title={`${game?.title ?? id} — details`} stripe order={0}>
        <div className="grid gap-5 sm:grid-cols-[13rem_1fr]">
          <CRTScreen
            title={game?.title ?? String(id)}
            coverURL={info?.cover_url}
            platform={game ? PLATFORM_LABELS[game.platform] : ''}
            year={info?.year}
          />

          <div className="flex min-w-0 flex-col">
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div className="min-w-0">
                <h2 className="pixel text-base leading-snug sm:text-xl">{game?.title ?? id}</h2>
                <div className="mt-3 flex flex-wrap items-center gap-1.5">
                  {game && <span className={chip}>{PLATFORM_LABELS[game.platform]}</span>}
                  {game && game.variant !== 'none' && <span className={chip}>{game.variant}</span>}
                  {game && <span className={chip}>{game.region}</span>}
                  {boardEntry?.stale && <span className={chip}>stale</span>}
                </div>
              </div>

              <div className="flex flex-wrap gap-2">
                <SaveButton gameId={id} />
                {game?.ebay_url && (
                  <a href={game.ebay_url} target="_blank" rel="noreferrer noopener" className={btn}>
                    Listings on eBay
                    <ExternalLink className="size-3.5" aria-hidden />
                  </a>
                )}
                <Link to={game ? `/p/${game.platform}` : '/'} className={btn}>
                  <ArrowLeft className="size-3.5" aria-hidden />
                  Back to board
                </Link>
              </div>
            </div>

            <OwnControl gameId={id} />

            {specs.length > 0 && (
              <dl className="mt-4 grid grid-cols-1 gap-x-6 sm:grid-cols-2">
                {specs.map(([label, value]) => (
                  <div
                    key={label}
                    className="flex justify-between gap-3 border-b border-dotted border-[var(--input)] py-1 text-[0.75rem]"
                  >
                    <dt className="opacity-70">{label}</dt>
                    <dd className="truncate font-semibold">{value}</dd>
                  </div>
                ))}
              </dl>
            )}

            {shelfLine && (
              <p className="eyebrow mt-3" title="Counted from RetroHeat accounts, private shelves included; a figure is shown from three people up">
                {shelfLine} · on RetroHeat
              </p>
            )}

            <GameAbout info={info} className="mt-4 text-[0.8rem] leading-relaxed" />

            {info?.trivia && (
              <p className="bevel-in mt-4 border-2 border-[var(--border)] p-2.5 text-[0.75rem]">
                <span className="eyebrow mr-1.5">Did you know</span>
                {info.trivia}
              </p>
            )}
          </div>
        </div>
      </Window>

      <ShelfInvite />

      {info?.why && (
        <Window title="Why it costs what it costs" order={1}>
          <p className="text-[0.8rem] leading-relaxed">{info.why}</p>
          <p className="eyebrow mt-3">
            Written by a contributor · edit it in catalog/{game?.platform}.yaml
          </p>
        </Window>
      )}

      {libraryGame && (
        <div className="window bevel flex items-start gap-3 p-3">
          <span className="pixel shrink-0 text-[0.5rem] uppercase text-[var(--primary)]">No price yet</span>
          <p className="text-xs">
            RetroHeat knows this game from the release lists but does not price it yet: pricing starts with the next weekly check
            once it is on a shelf, and from then on it is priced every week, never ranked on the trending boards.
          </p>
        </div>
      )}

      {!libraryGame && (
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {CONDITIONS.map((c) => (
          <div key={c} className="window p-3">
            <div className="mb-1.5 flex items-center gap-2">
              <span className="h-1 w-4" style={{ background: conditionColor(c) }} aria-hidden />
              <span className="eyebrow">{CONDITION_LABELS[c]}</span>
            </div>
            <p className="tabular text-lg font-bold">{money(latest?.[c] ?? null)}</p>
            <LandedNote cents={latest?.[c] ?? null} />
            <PriceFootnotes price={boardEntry?.prices[c]} />
          </div>
        ))}
        <div className="window p-3">
          <p className="eyebrow mb-2">1 day move</p>
          <TrendPill value={boardEntry?.pct_1d ?? null} />
          <p className="eyebrow mt-3 mb-2">7 day move</p>
          <TrendPill value={boardEntry?.pct_7d ?? null} />
        </div>
      </div>
      )}
      {boardEntry && CONDITIONS.some((c) => middleHalf(boardEntry.prices[c])) && (
        <p className="eyebrow">
          Asking prices from live eBay listings, not sales. Middle half: a quarter of sellers ask
          less, a quarter ask more.
        </p>
      )}
      {(game?.shelf_only || boardEntry?.shelf_only) && (
        // Inside a window, like the site's other notices: loose text on the desktop pattern does not read.
        <div className="window bevel flex items-start gap-3 p-3">
          <span className="pixel shrink-0 text-[0.5rem] uppercase text-[var(--primary)]">Weekly</span>
          <p className="text-xs">
            On the catalog for the shelves that hold it: priced once a week
            {boardEntry && ` (last on ${formatDate(boardEntry.as_of)})`}, and never ranked on the trending boards.
          </p>
        </div>
      )}

      {annotation && (
        <Window title="Why it is moving — recent event" order={2}>
          <p className="eyebrow mb-2">{formatDate(annotation.date)}</p>
          <p className="text-xs">{annotation.note}</p>
          {annotation.source_url && (
            <a
              href={annotation.source_url}
              target="_blank"
              rel="noreferrer noopener"
              className="mt-2 inline-flex items-center gap-1 text-[0.7rem] underline"
            >
              Source
              <ExternalLink className="size-3" aria-hidden />
            </a>
          )}
        </Window>
      )}

      {!libraryGame && (
      <Window title="Price history" bodyClassName="p-4" order={3}>
          <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
            <p className="eyebrow">Condition</p>
            <div className="flex">
              {available.map((c) => (
                <button
                  key={c}
                  onClick={() => setCondition(c)}
                  aria-pressed={condition === c}
                  className={`press border-2 border-[var(--border)] px-3 py-1.5 text-xs font-semibold ${
                    condition === c
                      ? 'bevel-in bg-[var(--accent)] text-[var(--accent-foreground)]'
                      : 'bevel bg-[var(--secondary)] text-[var(--secondary-foreground)]'
                  }`}
                >
                  {CONDITION_LABELS[c]}
                </button>
              ))}
            </div>
          </div>

          {points.length === 0 ? (
            <Message
              title="No prices yet"
              detail="The collector has not priced this game yet. It runs twice a day, and a condition needs four listings before its price is published."
            />
          ) : series.length < 2 ? (
            <Message
              title="Not enough history yet"
              detail="This game needs a few more daily snapshots before a chart is meaningful."
            />
          ) : (
            <>
              <div className="h-72">
                <ResponsiveContainer width="100%" height="100%">
                  <LineChart data={series} margin={{ top: 4, right: 24, bottom: 0, left: 4 }}>
                    <CartesianGrid stroke="var(--border)" vertical={false} />
                    <XAxis
                      dataKey="date"
                      tick={{ fill: 'var(--muted-foreground)', fontSize: 11 }}
                      tickLine={false}
                      axisLine={{ stroke: 'var(--border)' }}
                      minTickGap={44}
                    />
                    <YAxis
                      tick={{ fill: 'var(--muted-foreground)', fontSize: 11 }}
                      tickLine={false}
                      axisLine={false}
                      width={62}
                      tickFormatter={(v: number) => money(v)}
                      domain={['auto', 'auto']}
                    />
                    <Tooltip
                      contentStyle={{
                        background: 'var(--popover)',
                        border: '1px solid var(--border)',
                        borderRadius: 'var(--radius)',
                        fontSize: 12,
                        color: 'var(--popover-foreground)',
                      }}
                      labelStyle={{ color: 'var(--muted-foreground)' }}
                      formatter={(v) => [money(Number(v)), CONDITION_LABELS[condition]]}
                    />
                    {hasOlder && (
                      <Line
                        type="monotone"
                        dataKey="older"
                        stroke={color}
                        strokeWidth={2}
                        strokeDasharray="4 4"
                        strokeOpacity={0.45}
                        dot={false}
                        activeDot={{ r: 3, fill: color }}
                        isAnimationActive={false}
                      />
                    )}
                    {hasOlder && boundary && (
                      <ReferenceLine x={boundary} stroke="var(--muted-foreground)" strokeDasharray="3 3" />
                    )}
                    <Line
                      type="monotone"
                      dataKey="current"
                      stroke={color}
                      strokeWidth={2}
                      dot={false}
                      activeDot={{ r: 3, fill: color }}
                      isAnimationActive={false}
                    />
                  </LineChart>
                </ResponsiveContainer>
              </div>
              {hasOlder && boundary && (
                <p className="mt-2 text-[0.65rem] text-[var(--muted-foreground)]">
                  Dashed points before {formatDate(boundary)} were produced by an older classifier. Moves
                  are not measured across the change.
                </p>
              )}
            </>
          )}
      </Window>
      )}
    </div>
  )
}
