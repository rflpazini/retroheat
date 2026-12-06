import { describe, expect, it } from 'vitest'
import { fireEvent, render } from '@testing-library/react'
import { CoverThumb } from './CoverThumb'

const SH2 = 'https://upload.wikimedia.org/wikipedia/en/e/e5/Silent_Hill_2.jpg'
const SMALL = 'https://upload.wikimedia.org/wikipedia/en/thumb/e/e5/Silent_Hill_2.jpg/120px-Silent_Hill_2.jpg'

const img = (c: HTMLElement) => c.querySelector('img')

describe('CoverThumb', () => {
  it('shows the scaled cover behind the glass, lazily, without telling Wikimedia which page asked', () => {
    const { container } = render(<CoverThumb coverURL={SH2} platform="ps2" />)
    const pic = img(container)!
    expect(pic.getAttribute('src')).toBe(SMALL)
    expect(pic.getAttribute('srcset')).toContain('250px-Silent_Hill_2.jpg 2x')
    expect(pic.getAttribute('loading')).toBe('lazy')
    expect(pic.getAttribute('referrerpolicy')).toBe('no-referrer')
    expect(container.querySelector('.crt-thumb')).not.toBeNull()
    // The title is in the row beside it, so the tube says nothing to a screen reader.
    expect(container.firstElementChild!.getAttribute('aria-hidden')).toBe('true')
  })

  it('falls back to the original when the scaled copy fails, and to the bare tube when that fails too', () => {
    const { container } = render(<CoverThumb coverURL={SH2} platform="ps2" />)
    fireEvent.error(img(container)!)
    expect(img(container)!.getAttribute('src')).toBe(SH2)
    expect(img(container)!.getAttribute('srcset')).toBeNull()
    fireEvent.error(img(container)!)
    expect(img(container)).toBeNull()
    expect(container.querySelector('svg')).not.toBeNull()
  })

  it("lights an empty tube with the console's mark when there is no cover, and its short name when there is no mark", () => {
    const { container } = render(<CoverThumb platform="gamecube" />)
    expect(img(container)).toBeNull()
    expect(container.querySelector('svg')).not.toBeNull()
    expect(container.textContent).toContain('GCN')

    const odd = render(<CoverThumb platform="3do" />)
    expect(odd.container.querySelector('svg')).toBeNull()
    expect(odd.container.textContent).toContain('3DO')
  })

  it('keeps its place while a box is looked up, and asks when nobody knows it', () => {
    const looking = render(<CoverThumb state="looking" />)
    expect(looking.container.querySelector('.blink')).not.toBeNull()
    const unknown = render(<CoverThumb state="unknown" />)
    expect(unknown.container.textContent).toBe('?')
  })

  it('starts over with a new cover', () => {
    const { container, rerender } = render(<CoverThumb coverURL="https://example.com/a.jpg" platform="ps2" />)
    fireEvent.error(img(container)!)
    expect(img(container)).toBeNull()
    rerender(<CoverThumb coverURL={SH2} platform="ps2" />)
    expect(img(container)!.getAttribute('src')).toBe(SMALL)
  })
})
