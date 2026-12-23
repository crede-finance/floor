import test from 'node:test'
import assert from 'node:assert/strict'
import { compareSale, forSameCash, quote, outcome } from './src/quote.ts'

test('the seven-day quote agrees with the Solidity lightpaper example to one mock USDC base unit', () => {
  const loan = quote(90)
  assert.equal(loan.net, 8_375_000_000)
  assert.equal(loan.repayment, 8_516_301_370)
  assert.equal(loan.cost, 141_301_370)
  assert.equal((100 * loan.cost / loan.net).toFixed(2), '1.69')
})

test('higher principal can buy less cash and every example fits the buffered repayment limit', () => {
  const base = quote(90)
  assert.equal(quote(95).net - base.net, 275_000_000)
  assert.equal(quote(95, true).net - base.net, -75_000_000)
  for (const strike of [85, 90, 95]) {
    const loan = quote(strike)
    assert.ok(loan.repayment <= strike * 100 * 950_000)
    assert.equal(loan.premium + loan.net, loan.principal)
  }
})

test('the repayment, sale and no-bid paths route different amounts into the vault', () => {
  const loan = quote(90)
  assert.deepEqual(outcome(loan, 'rebound'), { payoff: 0, recovered: loan.repayment, principalLoss: 0 })
  assert.deepEqual(outcome(loan, 'sale'), { payoff: 3_000_000_000, recovered: 7_800_000_000, principalLoss: 700_000_000 })
  assert.deepEqual(outcome(loan, 'unsold'), { payoff: 3_000_000_000, recovered: 0, principalLoss: null })
})

test('the higher strike adds $200 premium and $0.91 interest for $275 of additional cash', () => {
  const lower = quote(90)
  const higher = quote(95)
  assert.equal(higher.cost - lower.cost, 200_910_959)
  assert.equal(higher.net - lower.net, 275_000_000)
})

test('only two quotes deliver $8,375 within the repayment limit', () => {
  const target = quote(90)
  for (const [offer, cap, fits] of [
    [quote(85), 8_075_000_000, false],
    [target, 8_550_000_000, true],
    [quote(95), 9_025_000_000, true],
    [quote(95, true), 9_025_000_000, false],
  ]) {
    const result = forSameCash(offer, target)
    assert.equal(result.cap, cap)
    assert.equal(result.fits, fits)
    assert.equal(result.loan.net, target.net)
  }
  const { loan } = forSameCash(quote(95), target)
  assert.equal(loan.cost - target.cost, 200_383_562)
  const sale = compareSale(loan, 48)
  assert.equal(sale.principalLoss, 400_000_000)
  assert.equal(sale.difference, 416_684_932)
})

test('the borrower can reclaim the same tokens at a lower cost in the thin auction', () => {
  const thin = compareSale(quote(90), 48)
  assert.equal(thin.repayNet, 5_516_301_370)
  assert.equal(thin.buyNet, 4_800_000_000)
  assert.equal(thin.difference, 716_301_370)
  assert.equal(thin.missedInterest, 16_301_370)
  assert.equal(thin.surplus, 0)
  assert.equal(outcome(quote(90), 'sale', 55).principalLoss, 0)
  assert.equal(compareSale(quote(90), 55).difference, 16_301_370)
  assert.equal(compareSale(quote(90), 56).surplus, 83_698_630)
  assert.equal(compareSale(quote(90), 56).difference, 0)
})

test('each whole-dollar bid preserves the waterfall and the borrower comparison', () => {
  for (const loan of [quote(85), quote(90), quote(95), quote(95, true)]) {
    for (let bid = 30; bid <= 63; bid++) {
      const result = outcome(loan, 'sale', bid)
      const sale = compareSale(loan, bid)
      assert.equal(result.recovered + sale.surplus, result.payoff + bid * 100_000_000)
      assert.equal(sale.repayNet - sale.buyNet, loan.repayment - result.recovered)
      assert.equal(sale.difference, result.principalLoss + sale.missedInterest)
      assert.ok(sale.difference >= 0)
    }
  }
})
