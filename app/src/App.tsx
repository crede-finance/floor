import { useRef, useState } from 'react'
import { compareSale, defaultBid, forSameCash, outcome, quantity, quote, strikes, unit, type Scenario, type Strike } from './quote'

const currency = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD' })
const cash = (amount: number) => currency.format(amount / unit)

const baseline = quote(90)

const scenarios = [
  ['rebound', 'Rebound'],
  ['sale', 'Thin auction'],
  ['unsold', 'No bids'],
] as const

function PriceChart({ strike, rebound }: { strike: Strike; rebound: boolean }) {
  const prices = [100, 97, 87, 91, 83, 84, 74, 70, 77, 73, 79, 81,
    ...(rebound ? [84, 83, 89, 87, 92, 96, 93, 95] : [75, 74, 68, 72, 66, 65, 61, 60])]
  const y = (price: number) => 24 + (100 - price) * 3.8
  const points = prices.map((price, i) => `${18 + i * 24},${y(price)}`).join(' ')
  const close = rebound ? 95 : 60
  return (
    <svg className="chart" viewBox="0 0 530 222" role="img"
      aria-label={`Sample stock price on Elysium from $100 through a dip to $70 to $${close} at expiry. Put strike $${strike}.`}>
      <defs>
        <pattern id="hatch" width="7" height="7" patternUnits="userSpaceOnUse">
          <path d="M0 7 7 0" stroke="currentColor" opacity=".14" />
        </pattern>
      </defs>
      {[24, 100, 176].map(at => <path key={at} d={`M18 ${at}H474`} className="gridline" />)}
      <rect x="18" y={y(strike)} width="456" height={188-y(strike)} fill="url(#hatch)" />
      <path d={`M18 ${y(strike)}H474`} className="strike" />
      <text x="240" y={y(strike) - 7} textAnchor="middle" className="strike-label">${strike} put</text>
      <polyline points={points} className="price" />
      <circle cx="18" cy="24" r="4" />
      <circle cx="186" cy={y(70)} r="4" />
      <circle cx="474" cy={y(close)} r="5" />
      <text x="18" y="13">$100</text>
      <text x="186" y={y(70)+21} textAnchor="middle">$70</text>
      <text x="486" y={y(close)+5}>${close}</text>
      <g className="dates">
        <text x="18" y="213">Funding</text>
        <text x="474" y="213" textAnchor="end">Expiry · Day 7</text>
      </g>
    </svg>
  )
}

function SameCash({ offer, bid }: { offer: ReturnType<typeof quote>; bid?: number }) {
  const { loan, cap, fits } = forSameCash(offer, baseline)
  return (
    <details className="same-cash">
      <summary>Can I get the same {cash(baseline.net)} as at $90?</summary>
      <p aria-live="polite">
        {fits ? <>Yes. Borrow {cash(loan.principal)} and repay {cash(loan.repayment)}.
          For the same cash, the higher strike costs {cash(loan.cost - baseline.cost)} extra over the week.
          {bid !== undefined && <> At a ${bid} bid, the lender’s shortfall would be{' '}
            {cash(compareSale(loan, bid).difference)} with the ${loan.strike} put and{' '}
            {cash(compareSale(baseline, bid).difference)} with the $90 put.</>}</>
        : <>No. With this premium you’d need {cash(loan.principal)} of principal.
          Repayment would be {cash(loan.repayment)}, above the {cash(cap)} limit.</>}
      </p>
    </details>
  )
}

function Repaid({ lender, loan }: { lender: boolean; loan: ReturnType<typeof quote> }) {
  if (lender) return <>
    <h2>Your vault receives {cash(loan.repayment)}.</h2>
    <p>The borrower repays in full. You recover the principal plus {cash(loan.interest)} in interest.
      The stock closes at $95, so the put pays nothing.</p>
  </>

  return <>
    <h2>The price recovers. You keep the tokens.</h2>
    <p>Repay {cash(loan.repayment)} and claim all {quantity} tokens. The stock closes at $95, so the put pays nothing.
      A drop to $70 during the week cannot trigger a sale.</p>
  </>
}

function Sold({ lender, sale }: { lender: boolean; sale: ReturnType<typeof compareSale> }) {
  if (!lender) return <>
    <h2>You lose the stock.</h2>
    <p>You miss repayment and a dealer buys all {quantity} tokens for {cash(sale.proceeds)}.
      The put adds {cash(sale.payoff)} after a $60 close.
      {sale.surplus ? <> You can claim {cash(sale.surplus)} after the vault is paid.</> : ' No surplus is left for you.'}</p>
  </>

  const summary = sale.principalLoss
    ? `Your vault loses ${cash(sale.principalLoss)} of principal.`
    : sale.missedInterest ? 'You recover principal and miss interest.' : 'Your vault receives the full repayment.'
  return <>
    <h2>{summary}</h2>
    <p>The borrower misses repayment. At a $60 close, the put pays {cash(sale.payoff)}.
      The lot sells for {cash(sale.proceeds)}. Your vault receives {cash(sale.recovered)}.
      {sale.missedInterest > 0 && <> Unpaid interest is {cash(sale.missedInterest)}.</>}
      {sale.surplus > 0 && <> The borrower can claim the remaining {cash(sale.surplus)}.</>}</p>
  </>
}

function Unsold({ lender, payoff }: { lender: boolean; payoff: number }) {
  return <>
    <h2>{lender ? 'Your vault is still waiting.' : 'Your tokens are still for sale.'}</h2>
    <p>{lender ? 'The borrower missed repayment.' : 'You missed repayment.'} The stock closes at $60.
      Floor holds the {cash(payoff)} put payment until a dealer buys all {quantity} tokens and the loan settles.
      The final loss is unknown.</p>
  </>
}

function App() {
  const [lender, setLender] = useState(false)
  const [switched, setSwitched] = useState(false)
  const heading = useRef<HTMLHeadingElement>(null)
  const [strike, setStrike] = useState<Strike>(90)
  const [expensive, setExpensive] = useState(false)
  const [scenario, setScenario] = useState<Scenario>('rebound')
  const [bid, setBid] = useState(defaultBid)
  const loan = quote(strike, expensive)
  const extraCash = loan.net - baseline.net
  const sale = scenario === 'sale' ? compareSale(loan, bid) : null
  const result = sale ?? outcome(loan, scenario)
  const rebound = scenario === 'rebound'

  function switchRole() {
    setLender(!lender)
    setSwitched(true)
    requestAnimationFrame(() => {
      heading.current?.focus({ preventScroll: true })
      window.scrollTo({ top: 0, behavior: 'instant' })
    })
  }

  return (
    <main data-role={lender ? 'lender' : 'borrower'}>
      <header>
        <span className="role" aria-live="polite">You are the <strong>{lender ? 'lender' : 'borrower'}</strong></span>
        <div className="wordmark"><img src="/favicon.svg" width="32" height="32" alt="" />Floor</div>
        <span className="mode">Local example · No wallet</span>
      </header>
      <div className="spread">
        <section>
          <div className="eyebrow">{switched && 'Now switch sides. '}Sample Elysium loan</div>
          <h1 ref={heading} tabIndex={-1}>{lender ? 'How much comes back?' : 'What does a week of borrowing cost?'}</h1>
          {lender
            ? <p>You supplied USDC through Floor’s lending vault. Check how much the vault gets back when the borrower repays or misses the deadline.</p>
            : <p>You pledge {quantity} stock tokens worth $100 each for a seven-day USDC loan. Choose an outcome to see what you owe and whether you keep the stock.</p>}
          <p className="definition">A put pays if the stock ends below a protected price, the strike. The premium is the price of this protection.</p>
          <div className="switch" role="group" aria-label="Loan outcome">
            {scenarios.map(([key, title]) =>
              <button key={key} aria-pressed={scenario === key} onClick={() => setScenario(key)}>{title}</button>
            )}
          </div>
          <figure>
            <figcaption>Elysium · Sample stock prices in USD</figcaption>
            <PriceChart strike={strike} rebound={rebound} />
          </figure>
          {sale && <div className="bid">
            <label htmlFor="bid">Sample Elysium sale price per token<strong>${bid}</strong></label>
            <input id="bid" type="range" min={30} max={63} step={1} value={bid}
              aria-valuetext={`$${bid} per token`} onChange={event => setBid(event.currentTarget.valueAsNumber)} />
            <div className="scale"><span>$30 minimum</span><span>$63 opening</span></div>
          </div>}
          <div className="result" aria-live="polite">
            <div className="eyebrow">For the {lender ? 'lender' : 'borrower'}</div>
            {rebound ? <Repaid lender={lender} loan={loan} />
              : sale ? <Sold lender={lender} sale={sale} />
              : <Unsold lender={lender} payoff={result.payoff} />}
          </div>
          <button className="primary" onClick={switchRole}>{lender ? 'Switch back to the borrower' : 'See the lender’s result'}</button>
        </section>

        {sale && !lender && <section className="choice" aria-live="polite">
          <div>
            <h2>What if you buy the tokens back?</h2>
            <p>Both paths return all {quantity} tokens. Repayment requires {cash(loan.repayment)} up front.
              Winning the auction takes {cash(sale.proceeds)}, if nobody buys first. Compare the net
              cost after claims, excluding fees and timing costs.</p>
          </div>
          <dl>
            <div><dt>Repay, then claim payoff</dt><dd>{cash(sale.repayNet)}</dd></div>
            <div><dt>Buy back, less any surplus</dt><dd>{cash(sale.buyNet)}</dd></div>
            <div><dt>Difference</dt><dd>{cash(sale.difference)}</dd></div>
          </dl>
        </section>}

        {lender ? <section className="ticket" aria-label="For the lender">
          <div className="eyebrow">For the lender · Sample USDC</div>
          <h2>Follow the payment</h2>
          <div aria-live="polite">
            <dl>
              <div><dt>Principal supplied</dt><dd>{cash(loan.principal)}</dd></div>
              <div><dt>Interest due</dt><dd>{cash(loan.interest)}</dd></div>
              <div><dt>Total due</dt><dd>{cash(loan.repayment)}</dd></div>
            </dl>
            <div className="net">Your vault receives<strong>{cash(result.recovered)}</strong></div>
            <dl>
              {rebound ? <div><dt>Borrower repayment</dt><dd>{cash(loan.repayment)}</dd></div>
                : <>
                  <div><dt>Put payment</dt><dd>{cash(result.payoff)}</dd></div>
                  <div><dt>Elysium sale</dt><dd>{sale ? cash(sale.proceeds) : 'Pending'}</dd></div>
                  <div><dt>Borrower surplus</dt><dd>{sale ? cash(sale.surplus) : 'Pending'}</dd></div>
                </>}
              <div className="total"><dt>Shortfall including interest</dt><dd>{result.principalLoss === null ? 'Unknown' : cash(loan.repayment - result.recovered)}</dd></div>
            </dl>
          </div>
          <p>Keep this ${strike} strike or switch back to the borrower to change the loan terms.</p>
        </section> : <section className="ticket" aria-label="Example loan terms">
          <div className="eyebrow">For the borrower · Sample USDC</div>
          <h2>Choose a put strike</h2>
          <div className="strikes" role="group" aria-label="Put strike">
            {strikes.map(value =>
              <button key={value} aria-pressed={strike === value} onClick={() => setStrike(value)}>${value}</button>
            )}
          </div>
          {strike === 95 &&
            <label><input type="checkbox" checked={expensive} onChange={e => setExpensive(e.target.checked)} />
              Try a $675 premium instead of $325</label>}
          <div aria-live="polite">
            <dl>
              <div><dt>Principal</dt><dd>{cash(loan.principal)}</dd></div>
              <div><dt>Put premium</dt><dd>−{cash(loan.premium)}</dd></div>
            </dl>
            <div className="net">Cash at funding<strong>{cash(loan.net)}</strong></div>
            <dl>
              <div><dt>Interest at 10% per year</dt><dd>{cash(loan.interest)}</dd></div>
              <div><dt>Repayment</dt><dd>{cash(loan.repayment)}</dd></div>
              <div className="total"><dt>Seven-day cost</dt><dd>{cash(loan.cost)}</dd></div>
            </dl>
            <p className="ratio">{(100 * loan.cost / loan.net).toFixed(2)}% of cash received, before any put payoff.</p>
          </div>
          {strike === 95 && <p className="marginal">Compared with the $90 put, you get{' '}
            {cash(Math.abs(extraCash))} {extraCash < 0 ? 'less' : 'more'} cash and pay{' '}
            {cash(loan.cost - baseline.cost)} more in premium and interest.</p>}
          {strike !== 90 && <SameCash offer={loan} bid={sale ? bid : undefined} />}
          <p className="terms">Early repayment costs the full amount. Repay through six hours after expiry
            to reclaim the tokens. A repaid borrower can still claim any put payoff.</p>
        </section>}
      </div>
      <footer>Sample Elysium prices · Mock tokens, USDC and put payments
        <a href="https://floor.crede.finance/">Switch to the dealer simulator ↗</a></footer>
    </main>
  )
}

export default App
