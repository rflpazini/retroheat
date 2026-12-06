/*
  The catalog's covers are files on Wikimedia, linked whole. A row on the
  counter shows one the size of a stamp, so it asks Wikimedia for the scaled
  copy Wikimedia keeps of every file (the /thumb/ path), a few kilobytes
  instead of the original, and keeps the original to fall back on.
*/

const UPLOAD = /^https:\/\/upload\.wikimedia\.org\/wikipedia\/([a-z-]+)\/([0-9a-f])\/([0-9a-f]{2})\/([^/]+)$/

/** Wikimedia's copy of a cover at a width, or null for a picture it does not host or one already scaled. */
export function coverThumb(url: string, width: number): string | null {
  const m = UPLOAD.exec(url)
  if (!m) return null
  const [, project, a, ab, file] = m
  // A drawing is scaled into a PNG of itself.
  const rendered = /\.svg$/i.test(file) ? `${file}.png` : file
  return `https://upload.wikimedia.org/wikipedia/${project}/thumb/${a}/${ab}/${file}/${width}px-${rendered}`
}

/** A row's cover is drawn this wide; twice that for a dense screen. */
const ROW_WIDTH = 120
const DENSE_WIDTH = 250

export interface CoverSources {
  src: string
  srcSet: string | undefined
  /** The original, for when the scaled copy cannot be had; null when src is the original. */
  fallback: string | null
}

/** What a cover thumbnail loads: the scaled copies when Wikimedia hosts the cover, otherwise the picture as it is. */
export function coverSources(url: string): CoverSources {
  const small = coverThumb(url, ROW_WIDTH)
  if (!small) return { src: url, srcSet: undefined, fallback: null }
  return { src: small, srcSet: `${small} 1x, ${coverThumb(url, DENSE_WIDTH)} 2x`, fallback: url }
}
