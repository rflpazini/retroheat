import { useState } from 'react'
import { PlatformMark } from '@/components/PlatformMark'
import { coverSources } from '@/lib/cover'
import { PLATFORMS, platformShort, type Platform } from '@/lib/types'

interface Props {
  coverURL?: string
  platform?: string
  /** A box still being looked up, or one nobody could name. */
  state?: 'looking' | 'unknown'
}

const isPlatform = (p: string): p is Platform => (PLATFORMS as readonly string[]).includes(p)

/**
 * A row's cover on a small portrait tube: the box art behind scanlines and
 * curved glass, light enough for a list of dozens. Every row has the tube,
 * lit or not, so nothing shifts when a lookup answers. With no cover, or one
 * that will not load, the tube glows with the console's mark instead.
 */
export function CoverThumb({ coverURL, platform, state }: Props) {
  // Which of the cover's sources failed, by the cover they belong to, so a new cover starts over.
  const [failed, setFailed] = useState<{ url: string; step: number }>({ url: '', step: 0 })
  const step = failed.url === coverURL ? failed.step : 0
  const sources = coverURL ? coverSources(coverURL) : null
  const src = sources ? (step === 0 ? sources.src : step === 1 ? sources.fallback : null) : null

  let screen: React.ReactNode
  if (state === 'looking') screen = <span className="blink">_</span>
  else if (state === 'unknown') screen = '?'
  else if (src) {
    screen = (
      <img
        className="crt-thumb-art"
        src={src}
        srcSet={step === 0 ? sources!.srcSet : undefined}
        alt=""
        loading="lazy"
        decoding="async"
        referrerPolicy="no-referrer"
        onError={() => setFailed({ url: coverURL!, step: step === 0 && sources!.fallback ? 1 : 2 })}
      />
    )
  } else if (platform && isPlatform(platform)) {
    screen = (
      <span className="flex flex-col items-center gap-1.5 px-1">
        <PlatformMark platform={platform} decorative className="h-2.5 max-w-full sm:h-3" />
        <span className="pixel text-[0.4rem]">{platformShort(platform)}</span>
      </span>
    )
  } else screen = <span className="pixel text-[0.45rem]">{platform ? platformShort(platform) : '?'}</span>

  return (
    <div className="bevel shrink-0 self-start border-2 border-[var(--border)] bg-[var(--secondary)] p-1" aria-hidden="true">
      <div className="crt-thumb aspect-[3/4] w-14 sm:w-20">{screen}</div>
    </div>
  )
}
