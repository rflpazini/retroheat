import type { GameInfo } from '@/lib/types'

/**
 * The short description a contributor took from Wikipedia, with the credit
 * its licence (CC BY-SA) asks for. On the game page it runs in full with the
 * credit at its end. In a card (compact) it stops after three lines and the
 * credit sits on its own line below, where the cut can never hide it.
 */
export function GameAbout({
  info,
  compact = false,
  className,
}: {
  info: Pick<GameInfo, 'about' | 'about_url'> | undefined
  compact?: boolean
  className?: string
}) {
  if (!info?.about) return null
  const credit = info.about_url ? (
    <a href={info.about_url} target="_blank" rel="noreferrer noopener" className="whitespace-nowrap text-[0.65rem] underline opacity-70">
      Wikipedia, CC BY-SA
    </a>
  ) : null
  if (compact) {
    return (
      <div className={className}>
        <p className="line-clamp-3">{info.about}</p>
        {credit}
      </div>
    )
  }
  return (
    <p className={className}>
      {info.about}
      {credit && <> {credit}</>}
    </p>
  )
}
