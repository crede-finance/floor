import test from 'node:test'
import assert from 'node:assert/strict'
import { cash, costPercent } from './src/format.ts'
import { compareSale, forSameCash, quote, outcome } from './src/quote.ts'

test('the seven-day quote agrees with the Solidity lightpaper example to one mock USDC base unit', () => {
  const loan = quote(90n)
  assert.equal(loan.strike, 90n * 10n ** 18n)
  assert.equal(loan.net, 8_375_000_000n)
  assert.equal(loan.repayment, 8_516_301_370n)
  assert.equal(loan.cost, 141_301_370n)
  assert.equal(costPercent(loan.cost, loan.net), '1.69')
})

test('interest rounds up exactly once even above the safe integer range', () => {
  const offer = quote(90n)
  const multiple = 10n ** 15n
  const principal = 3650n * multiple
  const target = { ...offer, net: principal - offer.premium }
  const exact = forSameCash(offer, target)
  const next = forSameCash(offer, { ...target, net: target.net + 1n })
  assert.equal(exact.loan.interest, 7n * multiple)
  assert.equal(next.loan.interest, exact.loan.interest + 1n)
  assert.equal(next.loan.repayment, exact.loan.repayment + 2n)
  assert.equal(next.fits, false)
})

test('higher principal can buy less cash and every example fits the buffered repayment limit', () => {
  const base = quote(90n)
  assert.equal(quote(95n).net - base.net, 275_000_000n)
  assert.equal(quote(95n, true).net - base.net, -75_000_000n)
  for (const strike of [85n, 90n, 95n]) {
    const loan = quote(strike)
    assert.ok(loan.repayment <= strike * 100n * 950_000n)
    assert.equal(loan.premium + loan.net, loan.principal)
  }
})

test('the repayment, sale and no-bid paths route different amounts into the vault', () => {
  const loan = quote(90n)
  assert.deepEqual(outcome(loan, 'rebound'), { payoff: 0n, recovered: loan.repayment, principalLoss: 0n })
  assert.deepEqual(outcome(loan, 'sale'), { payoff: 3_000_000_000n, recovered: 7_800_000_000n, principalLoss: 700_000_000n })
  assert.deepEqual(outcome(loan, 'unsold'), { payoff: 3_000_000_000n, recovered: 0n, principalLoss: null })
})

test('the higher strike adds $200 premium and $0.91 interest for $275 of additional cash', () => {
  const lower = quote(90n)
  const higher = quote(95n)
  assert.equal(higher.cost - lower.cost, 200_910_959n)
  assert.equal(higher.net - lower.net, 275_000_000n)
})

test('only two quotes deliver $8,375 within the repayment limit', () => {
  const target = quote(90n)
  for (const [offer, cap, fits] of [
    [quote(85n), 8_075_000_000n, false],
    [target, 8_550_000_000n, true],
    [quote(95n), 9_025_000_000n, true],
    [quote(95n, true), 9_025_000_000n, false],
  ]) {
    const result = forSameCash(offer, target)
    assert.equal(result.cap, cap)
    assert.equal(result.fits, fits)
    assert.equal(result.loan.net, target.net)
  }
  const { loan } = forSameCash(quote(95n), target)
  assert.equal(loan.cost - target.cost, 200_383_562n)
  const sale = compareSale(loan, 48n)
  assert.equal(sale.principalLoss, 400_000_000n)
  assert.equal(sale.difference, 416_684_932n)
})

test('the borrower can reclaim the same tokens at a lower cost in the thin auction', () => {
  const thin = compareSale(quote(90n), 48n)
  assert.equal(thin.repayNet, 5_516_301_370n)
  assert.equal(thin.buyNet, 4_800_000_000n)
  assert.equal(thin.difference, 716_301_370n)
  assert.equal(thin.missedInterest, 16_301_370n)
  assert.equal(thin.surplus, 0n)
  assert.equal(outcome(quote(90n), 'sale', 55n).principalLoss, 0n)
  assert.equal(compareSale(quote(90n), 55n).difference, 16_301_370n)
  assert.equal(compareSale(quote(90n), 56n).surplus, 83_698_630n)
  assert.equal(compareSale(quote(90n), 56n).difference, 0n)
})

test('each whole-dollar bid preserves the waterfall and the borrower comparison', () => {
  for (const loan of [quote(85n), quote(90n), quote(95n), quote(95n, true)]) {
    for (let bid = 30n; bid <= 63n; bid++) {
      const result = outcome(loan, 'sale', bid)
      const sale = compareSale(loan, bid)
      assert.equal(result.recovered + sale.surplus, result.payoff + bid * 100_000_000n)
      assert.equal(sale.repayNet - sale.buyNet, loan.repayment - result.recovered)
      assert.equal(sale.difference, result.principalLoss + sale.missedInterest)
      assert.ok(sale.difference >= 0n)
    }
  }
})

test('display rounds to cents without converting base units to a number', () => {
  assert.equal(cash(8_516_301_370n), '$8,516.30')
  assert.equal(cash(4_999n), '$0.00')
  assert.equal(cash(5_000n), '$0.01')
  assert.equal(cash(-995_000n), '-$1.00')
  assert.equal(cash(9_007_199_254_740_993_004_999n), '$9,007,199,254,740,993.00')
  assert.equal(cash(9_007_199_254_740_993_005_000n), '$9,007,199,254,740,993.01')
})
