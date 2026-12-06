// Shared RMB (¥) / USD ($) estimated cost display composable for Chinese enterprise context.
// Defaults to CNY (¥, reference rate 1 USD = 7.25 CNY) so finance & management
// teams can read AI spend intuitively, with a one-click toggle to USD ($).
import { ref } from 'vue'

export type CurrencyCode = 'CNY' | 'USD'

export const USD_TO_CNY_RATE = 7.25
const STORAGE_KEY = 'zyhive_currency_display'

function loadInitialCurrency(): CurrencyCode {
  try {
    const saved = localStorage.getItem(STORAGE_KEY)
    if (saved === 'USD' || saved === 'CNY') return saved
  } catch {
    // ignore storage errors in restricted contexts
  }
  return 'CNY'
}

const currency = ref<CurrencyCode>(loadInitialCurrency())

export function setCurrency(next: CurrencyCode) {
  currency.value = next
  try {
    localStorage.setItem(STORAGE_KEY, next)
  } catch {
    // ignore
  }
}

export function toggleCurrency() {
  setCurrency(currency.value === 'CNY' ? 'USD' : 'CNY')
}

export function formatEstimatedCost(usd: number | null | undefined, decimals = 4): string {
  const safeUsd = typeof usd === 'number' && Number.isFinite(usd) ? usd : 0
  if (currency.value === 'CNY') {
    return `¥${(safeUsd * USD_TO_CNY_RATE).toFixed(decimals)}`
  }
  return `$${safeUsd.toFixed(decimals)}`
}

export function useCurrencyDisplay() {
  return {
    currency,
    setCurrency,
    toggleCurrency,
    formatEstimatedCost,
    rate: USD_TO_CNY_RATE,
  }
}
