# Floor on Elysium

**The stock bounced on Friday. Your collateral sold on Tuesday.**

You needed cash for a week. You expected another trade to settle by Friday and wanted to keep your stock. Then the price fell from \$100 to \$70, through your lender’s \$75 liquidation line. By Friday it was back at \$95. Someone else got the rebound.

What would you have paid for the right to wait?

Try the same week in [Floor Arcade](https://github.com/crede-finance/floor-arcade). Move the dip to another day and see which loan changes.

Floor is a prototype for borrowing USDC against tokenized stock until a fixed expiry. A price move alone can’t force a sale during the term. In return, you pay for a put out of the loan proceeds. That gives the lender a way to recover some of the loss if the stock stays down and you don’t repay.

All prices below are invented. The [local demo](README.md#try-the-same-loan-three-ways) uses mock assets and simulated puts. One signer reports the trade and its settlement.

## What the premium buys

A \$90 put pays the difference between \$90 and the stock’s settlement price when that price is lower. At \$95 it pays nothing. At \$70 it pays \$20 per covered unit. The Tuesday low doesn’t enter the calculation.

The loan contract gives you time to repay. The put helps the lender afford that promise. They work together, but they can fail separately. A falsely reported trade or an unpaid treasury claim can leave the lender exposed. Neither gives the contract permission to sell early.

If you repay, you can claim your tokens and any put payoff the treasury delivers. In the rebound example, the put expires worthless. You still kept the rebound and avoided whatever liquidation costs the alternative loan would have charged. In a quiet week, you paid for protection you didn’t use.

A fair option price doesn’t tell you how much you’ll collect on average. Prices reflect what people will pay to transfer risk. [The BIS explains why option prices and real-world probabilities differ.](https://www.bis.org/publications/volatility-concepts-and-risk-premium)

## How much hits your wallet?

Pledge 100 tokens worth \$100 each. Assume seven full days from funding to expiry at 10% simple annual interest.

| Put strike | Principal | Premium | Cash at funding | Repayment |
| --- | ---: | ---: | ---: | ---: |
| \$85 | \$8,025 | \$65 | \$7,960 | \$8,040.39 |
| \$90 | \$8,500 | \$125 | **\$8,375** | **\$8,516.30** |
| \$95 | \$8,975 | \$325 | \$8,650 | \$8,992.21 |
| \$95, expensive quote | \$8,975 | \$675 | \$8,300 | \$8,992.21 |

At \$90 the principal is 85% of the collateral’s market value. You receive **83.75%** after the premium. The week costs **\$141.30, or 1.69% of cash received**, before any payoff or fees. Only \$16.30 of that is interest. The other \$125 pays for the put.

Now look at the last \$275 of cash. Moving from \$90 to the cheaper \$95 offer raises principal by \$475. The extra \$200 premium and \$0.91 interest add **\$200.91 to the week’s cost**. At the expensive quote, the larger loan delivers \$75 less cash than the \$90 offer.

A higher strike also buys more protection. At a \$60 settlement the \$95 put pays \$500 more across the same 100 tokens. The payoff depends on the strike, settlement price and quantity. Borrowing less against the same position leaves that payoff unchanged. If you already have enough cash, compare the cost of the extra protection separately.

## When the clock starts

You choose the minimum cash you need, the most you’ll repay and the latest time funding would help. The [request](DESIGN.md#what-the-borrower-approves) locks collateral and reserves principal. The keeper waits for finality, then checks the price for the whole hedge.

**Expiry stays fixed while you wait.** A delay shortens the funded term. Interest runs from funding to expiry. Repaying early still costs the full amount fixed at funding. The put stays open.

If the quote exceeds your limit, the keeper can reject the request. Strictly after timeout, anyone can cancel a pending request. Either action releases the reservation and lets you claim your tokens. You pay no premium on an unfunded request.

During the loan, a weekend gap can’t trigger a sale. Timing still matters when you need a repayment included before grace ends. A network delay can also hold up funding, settlement or the auction. The [testnet measurements](keeper/FINALITY.md) show why those deadlines need testing.

## Where the lender gets paid

The \$90 strike on 100 tokens gives a \$9,000 reference value. With the example’s 5% buffer, Floor rejects a loan if principal plus interest could exceed **\$8,550**. A lower strike can mean you have to borrow less. Whether this beats another lender’s offer depends on how much cash each delivers, when it arrives and what it costs.

Suppose the stock settles at \$60. You miss repayment, including the six-hour grace period. The put pays the full \$3,000. The market can now auction all 100 tokens together.

| Winning bid per token | Sale plus put | What the vault receives |
| --- | ---: | --- |
| \$60 | \$9,000 | Full repayment. You can claim \$483.70 in surplus. |
| \$55 | \$8,500 | All principal, no interest. |
| \$48 | \$7,800 | A **\$700 principal loss** and \$16.30 of missed interest. |
| No bid | \$3,000 held in the market | Nothing yet. The loss is still unknown. |

The put pays on the stock. The auction sells a token, possibly hours later. A transfer restriction, a frozen redemption or a thin market can separate those prices. At \$48, the \$1,200 gap uses up the \$500 between reference value and principal and costs the vault the other \$700.

## What if you buy your own tokens back?

Compare two ways to finish with the same 100 tokens. If you repay, you need \$8,516.30 up front. Claiming the \$3,000 payoff brings your net outlay to **\$5,516.30**. If you default and win the auction at \$48, you spend **\$4,800**. The payoff goes toward the loan.

The difference is **\$716.30**, exactly what the lender missed. Someone else can buy first, and fees and delays matter. Still, the incentive exists even when the hedge works perfectly. [The contract test](contracts/test/unit/FloorMarket.t.sol) follows both choices from the same loan.

## What would make this work?

A lender earns \$16.30 on a successful week. One \$700 loss consumes about 43 such interest payments. The example tells us how large a loss can be. It tells us nothing about how often it happens.

A real loan needs an option at the right size and expiry, evidence that the keeper bought and held it, a treasury that can deliver the payoff, and a buyer for the tokens. A signature alone can’t supply those things. Without timely settlement, an unpaid loan can go to auction after the settlement deadline. A later payment can reach the vault after the original lender has exited.

The [next test](DESIGN.md#compare-offers-for-the-same-cash) starts with one borrower who needs \$8,375 by a particular time. Which strike gets them that cash at an acceptable cost? At that same price, how much would a lender advance after seeing a real bid for all 100 tokens?
