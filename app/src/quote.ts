// Fixed illustrations from the lightpaper. Controls select whole dollars.
// Quotes use 18-decimal USD prices and six-decimal mock USDC cash flows.
export const strikes = [85n, 90n, 95n] as const
export type Strike = (typeof strikes)[number]
export type Scenario = 'rebound' | 'sale' | 'unsold'
export const unit = 1_000_000n
export const priceUnit = 10n ** 18n
export const quantity = 100n // whole collateral tokens
export const defaultBid = 48n

function lotValue(price: bigint) {
  return quantity * price * unit / priceUnit
}

export function quote(strike: Strike, expensive = false) {
  const price = strike * priceUnit
  switch (strike) {
    case 85n: return terms(price, 65n * unit, 8025n * unit)
    case 90n: return terms(price, 125n * unit, 8500n * unit)
    case 95n: return terms(price, (expensive ? 675n : 325n) * unit, 8975n * unit)
  }
}

function terms(strike: bigint, premium: bigint, principal: bigint) {
  // Full seven days at 10% simple annual interest. Round up once, as in FloorMath.
  const denominator = 365n * 10n
  const interest = (principal * 7n + denominator - 1n) / denominator
  const net = principal - premium
  const repayment = principal + interest
  return { strike, principal, premium, interest, net, repayment, cost: repayment - net }
}

// Hold the borrower's proceeds fixed. Changing the debt leaves the same 100 puts.
export function forSameCash(offer: ReturnType<typeof quote>, target: ReturnType<typeof quote>) {
  const loan = terms(offer.strike, offer.premium, target.net + offer.premium)
  const cap = lotValue(offer.strike) * 95n / 100n
  return { loan, cap, fits: loan.repayment <= cap }
}

export function outcome(loan: ReturnType<typeof quote>, scenario: Scenario, bid = defaultBid) {
  if (scenario === 'rebound') return { payoff: 0n, recovered: loan.repayment, principalLoss: 0n }
  const payoff = lotValue(loan.strike - 60n * priceUnit)
  // Settlement cash stays in the market until the entire lot sells and resolves.
  if (scenario === 'unsold') return { payoff, recovered: 0n, principalLoss: null }
  const available = payoff + lotValue(bid * priceUnit)
  const recovered = available < loan.repayment ? available : loan.repayment
  const principalLoss = recovered < loan.principal ? loan.principal - recovered : 0n
  return { payoff, recovered, principalLoss }
}

// Both choices return the same tokens only if the borrower wins the lot.
// On repayment the borrower gets the payoff, even when someone else repays.
// A winning defaulter can claim surplus only.
export function compareSale(loan: ReturnType<typeof quote>, bid: bigint) {
  const result = outcome(loan, 'sale', bid)
  const proceeds = lotValue(bid * priceUnit)
  const surplus = proceeds + result.payoff - result.recovered
  const repayNet = loan.repayment - result.payoff
  const buyNet = proceeds - surplus
  const paidInterest = result.recovered > loan.principal ? result.recovered - loan.principal : 0n
  const missedInterest = loan.interest - paidInterest
  return { ...result, proceeds, surplus, repayNet, buyNet, missedInterest, difference: repayNet - buyNet }
}
