import { afterEach, describe, expect, it } from 'vitest'
import { DEFAULT_SETTINGS, lineFor, loadSettings, margin, saveSettings, totals } from './pricecheck'

afterEach(() => localStorage.clear())

describe('margin', () => {
  it('with no fees, the most to pay is the sale over one plus the margin', () => {
    const m = margin(6500, DEFAULT_SETTINGS, null)
    expect(m.net).toBe(6500)
    expect(m.maxBuy).toBe(5000)
    expect(m.profit).toBeNull()
  })

  it('takes fees as a share of the sale and costs per item off before the margin', () => {
    const s = { feePct: 15, fixedCents: 500, marginPct: 25 }
    const m = margin(10000, s, 4000)
    expect(m.net).toBe(8000)
    expect(m.maxBuy).toBe(6400)
    expect(m.profit).toBe(4000)
    expect(m.marginPct).toBe(100)
  })

  it('never says to pay a negative price, and has nothing to say without a price', () => {
    expect(margin(300, { feePct: 20, fixedCents: 500, marginPct: 30 }, null).maxBuy).toBe(0)
    expect(margin(null, DEFAULT_SETTINGS, 1000)).toEqual({ sale: null, net: null, maxBuy: null, profit: null, marginPct: null })
  })
})

describe('lineFor', () => {
  it('opens a known box as complete, with its printing', () => {
    const line = lineFor('0083717200505', { id: 'silent-hill-2-ps2', variant: 'greatest-hits' }, 'NTSC-U', 'k1')
    expect(line).toMatchObject({ gameId: 'silent-hill-2-ps2', edition: 'greatest-hits', condition: 'cib', region: null, buy: null })
  })

  it('marks a Japanese box of an entry that prices another release', () => {
    expect(lineFor('4902370504729', { id: 'f-zero-gx-gamecube', variant: null }, undefined, 'k2').region).toBe('NTSC-J')
    expect(lineFor('4902370504729', null, 'NTSC-J', 'k3').region).toBeNull()
  })

  it('keeps an unknown code with no game', () => {
    expect(lineFor('0012345678905', null, undefined, 'k4').gameId).toBeNull()
  })
})

describe('totals', () => {
  it('adds what is priced, and compares only lines with a purchase price', () => {
    const s = DEFAULT_SETTINGS
    const t = totals([
      { margin: margin(6500, s, 3000), buy: 3000 },
      { margin: margin(1300, s, null), buy: null },
      { margin: margin(null, s, 500), buy: 500 },
    ])
    expect(t).toEqual({ priced: 2, sale: 7800, maxBuy: 6000, compared: 1, buy: 3000, profit: 3500 })
  })
})

describe('settings', () => {
  it('remembers what was set and refuses nonsense', () => {
    saveSettings({ feePct: 12, fixedCents: 400, marginPct: 40 })
    expect(loadSettings()).toEqual({ feePct: 12, fixedCents: 400, marginPct: 40 })
    localStorage.setItem('retroheat-check-settings', JSON.stringify({ feePct: 500, fixedCents: -3, marginPct: 'x' }))
    expect(loadSettings()).toEqual(DEFAULT_SETTINGS)
  })
})
