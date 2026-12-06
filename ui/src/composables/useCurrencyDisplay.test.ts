import { beforeEach, describe, expect, it } from 'vitest'
import { useCurrencyDisplay, USD_TO_CNY_RATE } from './useCurrencyDisplay'

describe('useCurrencyDisplay', () => {
  beforeEach(() => {
    localStorage.clear()
    const { setCurrency } = useCurrencyDisplay()
    setCurrency('CNY')
  })

  it('defaults to CNY and formats estimated RMB spend accurately', () => {
    const { currency, formatEstimatedCost } = useCurrencyDisplay()
    expect(currency.value).toBe('CNY')
    expect(formatEstimatedCost(1, 2)).toBe(`¥${USD_TO_CNY_RATE.toFixed(2)}`)
    expect(formatEstimatedCost(0, 4)).toBe('¥0.0000')
  })

  it('toggles between CNY and USD and persists selection', () => {
    const { currency, toggleCurrency, formatEstimatedCost } = useCurrencyDisplay()
    toggleCurrency()
    expect(currency.value).toBe('USD')
    expect(localStorage.getItem('zyhive_currency_display')).toBe('USD')
    expect(formatEstimatedCost(1.5, 2)).toBe('$1.50')

    toggleCurrency()
    expect(currency.value).toBe('CNY')
    expect(localStorage.getItem('zyhive_currency_display')).toBe('CNY')
  })
})
