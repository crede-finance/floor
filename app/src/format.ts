import { unit } from './quote.ts'

// Round to the nearest hundredth only for display. Keep the integer part exact.
function fixedTwo(numerator: bigint, denominator: bigint) {
  const hundredths = (numerator * 100n + denominator / 2n) / denominator
  const whole = (hundredths / 100n).toLocaleString('en-US')
  return `${whole}.${String(hundredths % 100n).padStart(2, '0')}`
}

export function cash(amount: bigint) {
  return amount < 0n ? `-$${fixedTwo(-amount, unit)}` : `$${fixedTwo(amount, unit)}`
}

export function costPercent(cost: bigint, net: bigint) {
  return fixedTwo(100n * cost, net)
}
