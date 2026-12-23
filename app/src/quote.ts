// Fixed illustrations from the lightpaper. All amounts use six-decimal mock USDC.
// The small, integral inputs below keep every product within Number.MAX_SAFE_INTEGER.
export const strikes = [85, 90, 95] as const
export type Strike = (typeof strikes)[number]
export type Scenario = 'rebound' | 'sale' | 'unsold'
export const unit = 1_000_000
export const quantity = 100
export const defaultBid = 48

export function quote(strike: Strike, expensive = false) {
  const principal = ({ 85: 8025, 90: 8500, 95: 8975 })[strike] * unit
  const premium = ({ 85: 65, 90: 125, 95: expensive ? 675 : 325 })[strike] * unit
  return terms(strike, premium, principal)
}

function terms(strike: Strike, premium: number, principal: number) {
  // Full seven days at 10% simple annual interest. Round up once, as in FloorMath.
  const interest = Math.ceil((principal * 7) / (365 * 10))
  const net = principal - premium
  const repayment = principal + interest
  return { strike, principal, premium, interest, net, repayment, cost: repayment - net }
}

// Hold the borrower's proceeds fixed. Changing the debt leaves the same 100 puts.
export function forSameCash(offer: ReturnType<typeof quote>, target: ReturnType<typeof quote>) {
  const loan = terms(offer.strike, offer.premium, target.net + offer.premium)
  const cap = offer.strike * quantity * unit * 95 / 100
  return { loan, cap, fits: loan.repayment <= cap }
}

export function outcome(loan: ReturnType<typeof quote>, scenario: Scenario, bid = defaultBid) {
  if (scenario === 'rebound') return { payoff: 0, recovered: loan.repayment, principalLoss: 0 }
  const payoff = quantity * (loan.strike - 60) * unit
  // Settlement cash stays in the market until the entire lot sells and resolves.
  if (scenario === 'unsold') return { payoff, recovered: 0, principalLoss: null }
  const recovered = Math.min(loan.repayment, payoff + quantity * bid * unit)
  return { payoff, recovered, principalLoss: Math.max(0, loan.principal - recovered) }
}

// Both choices return the same tokens only if the borrower wins the lot.
// On repayment the borrower gets the payoff, even when someone else repays.
// A winning defaulter can claim surplus only.
export function compareSale(loan: ReturnType<typeof quote>, bid: number) {
  const result = outcome(loan, 'sale', bid)
  const proceeds = quantity * bid * unit
  const surplus = proceeds + result.payoff - result.recovered
  const repayNet = loan.repayment - result.payoff
  const buyNet = proceeds - surplus
  const missedInterest = loan.interest - Math.max(0, result.recovered - loan.principal)
  return { ...result, proceeds, surplus, repayNet, buyNet, missedInterest, difference: repayNet - buyNet }
}
