import { describe, expect, it } from 'vitest'
import { coverSources, coverThumb } from './cover'

const SH2 = 'https://upload.wikimedia.org/wikipedia/en/e/e5/Silent_Hill_2.jpg'

describe('coverThumb', () => {
  it("asks Wikimedia for its own scaled copy of a cover, at the width the row needs", () => {
    expect(coverThumb(SH2, 120)).toBe('https://upload.wikimedia.org/wikipedia/en/thumb/e/e5/Silent_Hill_2.jpg/120px-Silent_Hill_2.jpg')
  })

  it('keeps an escaped file name escaped, and gives a drawing its rendered PNG', () => {
    expect(coverThumb('https://upload.wikimedia.org/wikipedia/en/7/7a/Paper_Mario_%28artwork%29.jpg', 250)).toBe(
      'https://upload.wikimedia.org/wikipedia/en/thumb/7/7a/Paper_Mario_%28artwork%29.jpg/250px-Paper_Mario_%28artwork%29.jpg',
    )
    expect(coverThumb('https://upload.wikimedia.org/wikipedia/commons/a/ab/Logo.svg', 120)).toBe(
      'https://upload.wikimedia.org/wikipedia/commons/thumb/a/ab/Logo.svg/120px-Logo.svg.png',
    )
  })

  it('leaves alone a picture from anywhere else, or one that is a scaled copy already', () => {
    expect(coverThumb('https://example.com/box.jpg', 120)).toBeNull()
    expect(coverThumb('https://upload.wikimedia.org/wikipedia/en/thumb/e/e5/Silent_Hill_2.jpg/120px-Silent_Hill_2.jpg', 120)).toBeNull()
    expect(coverThumb('', 120)).toBeNull()
  })
})

describe('coverSources', () => {
  it('offers the small copy, a sharper one for dense screens, and the original to fall back on', () => {
    expect(coverSources(SH2)).toEqual({
      src: 'https://upload.wikimedia.org/wikipedia/en/thumb/e/e5/Silent_Hill_2.jpg/120px-Silent_Hill_2.jpg',
      srcSet:
        'https://upload.wikimedia.org/wikipedia/en/thumb/e/e5/Silent_Hill_2.jpg/120px-Silent_Hill_2.jpg 1x, https://upload.wikimedia.org/wikipedia/en/thumb/e/e5/Silent_Hill_2.jpg/250px-Silent_Hill_2.jpg 2x',
      fallback: SH2,
    })
  })

  it('uses a picture it cannot scale as it is, with nothing else to fall back on', () => {
    expect(coverSources('https://example.com/box.jpg')).toEqual({ src: 'https://example.com/box.jpg', srcSet: undefined, fallback: null })
  })
})
