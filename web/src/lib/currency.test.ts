import { afterEach, describe, expect, it } from 'vitest'
import { activeRate, resetCurrency, setCurrency, setRate, shownCurrency } from './currency'
import { dollarsExact, money, moneyExact, signedMoney } from './format'

const ptax = { usd_brl: 5.3417, date: '2026-11-30', source: 'Banco Central do Brasil, PTAX (selling rate)' }

afterEach(() => {
  resetCurrency()
  localStorage.clear()
})

describe('prices in reais', () => {
  it('stays in dollars until a rate is published, even when reais were chosen', () => {
    setCurrency('BRL')
    expect(shownCurrency()).toBe('USD')
    expect(money(4500)).toBe('$45.00')
    setRate(ptax)
    expect(shownCurrency()).toBe('BRL')
  })

  it('converts at the published rate and writes reais the Brazilian way', () => {
    setRate(ptax)
    setCurrency('BRL')
    expect(money(4500)).toBe('R$ 240,38')
    expect(moneyExact(4500)).toBe('R$ 240,38')
    expect(money(38_500)).toBe('R$ 2.057')
    expect(moneyExact(38_500)).toBe('R$ 2.056,55')
    expect(signedMoney(-1000)).toBe('-R$ 53,42')
    expect(money(null)).toBe('—')
  })

  it('goes back to dollars when chosen, and remembers the choice', () => {
    setRate(ptax)
    setCurrency('BRL')
    expect(localStorage.getItem('retroheat-currency')).toBe('BRL')
    setCurrency('USD')
    expect(activeRate()).toBeNull()
    expect(money(4500)).toBe('$45.00')
  })

  it('ignores a rate that is not one', () => {
    setCurrency('BRL')
    setRate({ usd_brl: 0, date: '2026-11-30', source: 'x' })
    expect(shownCurrency()).toBe('USD')
    setRate(null)
    expect(shownCurrency()).toBe('USD')
  })

  it('keeps fields that store dollars in dollars', () => {
    setRate(ptax)
    setCurrency('BRL')
    expect(dollarsExact(4500)).toBe('$45.00')
  })
})
