import { Suspense, lazy, useCallback, useEffect, useState } from 'react'
import { Link, NavLink, Outlet, useLocation, useNavigate } from 'react-router-dom'
import { Bookmark, Crosshair, Disc3, HardDrive, Info, Library, Menu, Monitor, ScanBarcode, TrendingUp } from 'lucide-react'
import { ConsoleIcon } from '@/components/ConsoleIcon'
import { MenuBar } from '@/components/MenuBar'
import { BootScreen } from '@/components/BootScreen'
import { Ticker } from '@/components/Ticker'
import { StatusBar } from '@/components/StatusBar'
import { Spotlight, useSpotlightShortcut } from '@/components/Spotlight'
import { AccountSignIn } from '@/components/SignInDialog'
import { AccountAddToShelf } from '@/components/AddToShelfDialog'
import { AccountCopyInfo } from '@/components/CopyInfoDialog'
import { AccountSharing } from '@/components/SharingDialog'
import { AccountProvider, useAccount } from '@/lib/account'
import { importFresh } from '@/lib/lazy'
import { PLATFORMS, PLATFORM_LABELS, type Meta } from '@/lib/types'
import { setRate, useCurrency } from '@/lib/currency'
import { useJson } from '@/lib/data'
import { relativeDay } from '@/lib/format'
import { gamesOnDisk } from '@/lib/meta'
import { cn } from '@/lib/utils'
import { rememberReader, useWedge } from '@/lib/wedge'

// The scanner and its reader load only when someone opens it; most visits never do.
const ScanDialog = lazy(() => importFresh(() => import('@/components/ScanDialog')).then((m) => ({ default: m.ScanDialog })))

/** Mounts the scanner whenever the provider has it open. */
function AccountScan() {
  const account = useAccount()
  if (!account.scanOpen) return null
  return (
    <Suspense fallback={null}>
      <ScanDialog onClose={account.closeScan} />
    </Suspense>
  )
}

function useTheme() {
  const [dark, setDark] = useState(() => document.documentElement.classList.contains('dark'))

  useEffect(() => {
    document.documentElement.classList.toggle('dark', dark)
    try {
      localStorage.setItem('retroheat-theme', dark ? 'dark' : 'light')
    } catch {
      // Private browsing; the theme resets on the next visit.
    }
  }, [dark])

  return { dark, toggle: () => setDark((v) => !v) }
}

const navLink = ({ isActive }: { isActive: boolean }) =>
  cn(
    'flex items-center gap-2.5 border-2 px-2.5 py-2 text-xs font-medium transition-none',
    isActive
      ? 'bevel-in border-[var(--border)] bg-[var(--sidebar-accent)] text-[var(--sidebar-accent-foreground)]'
      : 'border-transparent text-[var(--sidebar-foreground)] hover:border-[var(--border)] hover:bevel hover:bg-[var(--secondary)]',
  )

function SidebarContent({ onNavigate }: { onNavigate?: () => void }) {
  const account = useAccount()
  return (
    <div className="flex h-full flex-col">
      <div className="window-title flex items-center gap-2 px-2 py-1">
        <span className="title-box shrink-0" aria-hidden />
        <span className="flex min-w-0 flex-1 justify-center">
          <Link
            to="/"
            onClick={onNavigate}
            className="window-title-text pixel flex items-center gap-1.5 text-[0.5rem] uppercase"
          >
            <Disc3 className="size-3 shrink-0" aria-hidden />
            RetroHeat
          </Link>
        </span>
        <span className="title-box shrink-0" aria-hidden />
      </div>
      <div className="stripe" aria-hidden />

      <nav className="flex flex-col gap-1 p-2">
        <p className="eyebrow px-1 pt-1 pb-1">C:\ Overview</p>
        <NavLink to="/" end className={navLink} onClick={onNavigate}>
          <TrendingUp className="size-4 shrink-0" aria-hidden />
          Trending
        </NavLink>

        <p className="eyebrow px-1 pt-3 pb-1">C:\ Platforms</p>
        {PLATFORMS.map((p) => (
          <NavLink key={p} to={`/p/${p}`} className={navLink} onClick={onNavigate}>
            <ConsoleIcon platform={p} />
            {PLATFORM_LABELS[p]}
          </NavLink>
        ))}

        {account.status !== 'disabled' && (
          <>
            <p className="eyebrow px-1 pt-3 pb-1">C:\ My Shelf</p>
            <NavLink to="/saved" className={navLink} onClick={onNavigate}>
              <Bookmark className="size-4 shrink-0" aria-hidden />
              Saved games
            </NavLink>
            <NavLink to="/collection" className={navLink} onClick={onNavigate}>
              <Library className="size-4 shrink-0" aria-hidden />
              My collection
            </NavLink>
          </>
        )}

        <p className="eyebrow px-1 pt-3 pb-1">C:\ Tools</p>
        <NavLink to="/check" className={navLink} onClick={onNavigate}>
          <ScanBarcode className="size-4 shrink-0" aria-hidden />
          Price check
        </NavLink>
        {account.hunter && (
          <NavLink to="/caca" className={navLink} onClick={onNavigate}>
            <Crosshair className="size-4 shrink-0" aria-hidden />
            Caça
          </NavLink>
        )}

        <p className="eyebrow px-1 pt-3 pb-1">C:\ Help</p>
        <NavLink to="/about" className={navLink} onClick={onNavigate}>
          <Info className="size-4 shrink-0" aria-hidden />
          Methodology
        </NavLink>
      </nav>

      <div className="mt-auto border-t-2 border-[var(--border)] p-3">
        <a
          href="https://github.com/rflpazini/retroheat"
          className="flex items-center gap-2 text-[0.7rem] underline"
        >
          <HardDrive className="size-3.5 shrink-0" aria-hidden />
          Source on GitHub
        </a>
      </div>
    </div>
  )
}

function DataSourceNotice() {
  const meta = useJson<Meta>('meta.json')
  if (meta.status === 'loading') return null
  if (meta.status === 'ready' && meta.data.source !== 'fake') return null

  // Fails closed: if the file naming the source cannot be read, say so rather
  // than presenting invented prices as real ones.
  const unverified = meta.status === 'error'
  return (
    <div className="window bevel mb-4 flex items-start gap-3 p-3">
      <span className="pixel shrink-0 text-[0.6rem] text-[var(--primary)]">!</span>
      <p className="text-xs">
        <strong className="pixel mr-1 text-[0.5rem] uppercase">
          {unverified ? 'Unverified source' : 'Sample data'}
        </strong>
        {unverified
          ? 'These prices could not be traced to a data source. Reload before relying on them.'
          : 'Generated for development, not collected from any marketplace. Run the collector with eBay credentials for real figures.'}
      </p>
    </div>
  )
}

const titles: Record<string, string> = {
  '/': 'Trending',
  '/about': 'Methodology',
  '/saved': 'Saved games',
  '/collection': 'My collection',
  '/check': 'Price check',
}

/**
 * The layout route. The account provider sits inside the router so it can
 * send a signed-in visitor back to the page they left, and wraps everything
 * so the menu bar, the sidebar and the pages all see the same user.
 */
export function AppShell() {
  return (
    <AccountProvider>
      <Shell />
    </AccountProvider>
  )
}

function Shell() {
  const { dark, toggle } = useTheme()
  const currency = useCurrency()
  const account = useAccount()
  const navigate = useNavigate()
  const [menuOpen, setMenuOpen] = useState(false)
  const [searchOpen, setSearchOpen] = useState(false)
  const toggleSearch = useCallback(() => setSearchOpen((v) => !v), [])
  useSpotlightShortcut(toggleSearch)
  const location = useLocation()
  const meta = useJson<Meta>('meta.json')
  const fx = meta.status === 'ready' ? meta.data.fx : undefined
  useEffect(() => setRate(fx), [fx])

  // A barcode reader in keyboard mode, scanned anywhere on the site, opens
  // the counter with that box on it. The counter and the camera scanner
  // listen for themselves.
  // Only a reader sends a box here, so the counter can say one is ready.
  const scanAnywhere = useCallback(
    (code: string) => {
      rememberReader()
      navigate(`/check?code=${code}`)
    },
    [navigate],
  )
  useWedge(scanAnywhere, !account.scanOpen && location.pathname !== '/check')

  // The hunt panel is named only to its members; anyone else gets the
  // header any unknown address gets.
  const title =
    location.pathname === '/caca' && account.hunter
      ? 'Caça'
      : (titles[location.pathname] ??
        (location.pathname.startsWith('/p/')
          ? (PLATFORM_LABELS[location.pathname.slice(3) as keyof typeof PLATFORM_LABELS] ?? 'Board')
          : 'Game'))

  /*
    From the large breakpoint the desktop is one screen, as a desktop is: the
    menu bar and the status strip frame it, the sidebar and the page header
    stay put, and only a window's pane scrolls. Below that a phone gets a
    page that flows, because a scroll region inside a scrolling page is a
    trap for a thumb.
  */
  return (
    <div className="lg:flex lg:h-dvh lg:flex-col">
      <BootScreen />
      <MenuBar dark={dark} onToggleTheme={toggle} onSearch={() => setSearchOpen(true)} />
      <div className="min-h-screen p-3 sm:p-5 lg:grid lg:min-h-0 lg:flex-1 lg:grid-cols-[15rem_1fr] lg:grid-rows-[minmax(0,1fr)] lg:gap-5">
      <aside className="window pane hidden self-start lg:block lg:max-h-full">
        <SidebarContent />
      </aside>

      {menuOpen && (
        <div className="fixed inset-0 z-40 lg:hidden">
          <button
            className="absolute inset-0 bg-black/60"
            aria-label="Close navigation"
            onClick={() => setMenuOpen(false)}
          />
          <div className="window absolute inset-y-2 left-2 w-60 overflow-y-auto">
            <SidebarContent onNavigate={() => setMenuOpen(false)} />
          </div>
        </div>
      )}

      <div className="flex min-w-0 flex-col gap-4 lg:min-h-0">
        <header className="window animate-window">
          <div className="window-title flex items-center gap-2 px-2 py-1">
            <button
              className="press bevel flex size-5 items-center justify-center border border-[var(--border)] bg-[var(--secondary)] text-[var(--secondary-foreground)] lg:hidden"
              onClick={() => setMenuOpen(true)}
              aria-label="Open navigation"
            >
              <Menu className="size-3" aria-hidden />
            </button>
            <span className="title-box hidden shrink-0 lg:block" aria-hidden />
            <span className="flex min-w-0 flex-1 justify-center">
              <h1 className="window-title-text pixel flex items-center gap-1.5 truncate text-[0.5rem] uppercase">
                <Monitor className="size-3 shrink-0" aria-hidden />
                {title}
              </h1>
            </span>
            <span className="title-box shrink-0" aria-hidden />
          </div>
          <div className="stripe" aria-hidden />

          <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
            <p className="eyebrow">
              C:\RETROHEAT\{title.toUpperCase().replace(/ /g, '_')}
            </p>
            {meta.status === 'ready' && (
              <p className="eyebrow">
                {gamesOnDisk(meta.data)} games · updated {relativeDay(meta.data.generated_at)}
              </p>
            )}
          </div>
        </header>

        {/*
          Every price is formatted in the currency in use when it renders; a
          change of currency remounts what shows prices, which the data cache
          makes free. The account state lives above and is not touched.
        */}
        <Ticker key={`ticker-${currency.shown}`} />

        {/* The margin and padding cancel out; they leave room inside the scrollport for the windows' shadows. */}
        <main key={currency.shown} className="pane min-w-0 lg:-m-1 lg:flex lg:min-h-0 lg:flex-1 lg:flex-col lg:p-1">
          <DataSourceNotice />
          <Outlet />
        </main>

      </div>
      </div>
      <StatusBar />
      <Spotlight open={searchOpen} onOpenChange={setSearchOpen} />
      <AccountSignIn />
      <AccountAddToShelf />
      <AccountCopyInfo />
      <AccountSharing />
      <AccountScan />
    </div>
  )
}
