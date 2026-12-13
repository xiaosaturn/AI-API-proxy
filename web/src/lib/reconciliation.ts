// Parse exact USD amounts without floating-point rounding at the ledger boundary.
export function parseReviewUSD(value: string): number | null {
  if (!/^\d+(\.\d{1,6})?$/.test(value.trim())) return null
  const [whole, fraction = ''] = value.trim().split('.')
  const amount = BigInt(whole) * 1_000_000n + BigInt(fraction.padEnd(6, '0'))
  return amount <= BigInt(Number.MAX_SAFE_INTEGER) ? Number(amount) : null
}

export const reviewQueryKeys = ['request-review', 'admin-usage', 'usage', 'dashboard', 'admin-users', 'audit', 'admin-wallet-adjustments', 'wallet-adjustments', 'system-monitoring', 'public-token-stats']
