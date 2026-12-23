# What Floor can promise

A price move cannot start a sale during the loan term. [FloorMarket](contracts/src/FloorMarket.sol) has no price-triggered liquidation path. The market can enforce time, signatures, token transfers and accounting. It cannot verify that an operator bought or kept a real option, that a treasury will pay, or that someone will buy the collateral.

Today the [app](app/) illustrates the numbers locally. The [Anvil integration tests](keeper/internal/command/integration_test.go) exercise the contracts and keepers separately. The [testnet measurements](keeper/FINALITY.md) cover RPC timing. All three are useful, and each answers a different question.

## Follow one request

| Step | What must happen | What can still go wrong |
| --- | --- | --- |
| Request | A fresh mark bounds the strike. The borrower locks one fixed-balance token type. The vault reserves principal. | The premium may move while the request waits for finality. A reservation reduces withdrawable cash. |
| Buy | After the exact request event finalizes, the keeper checks eligibility, price, time remaining and sender availability. It saves the purchase intent before submission. | An order can fill even if the keeper loses the response. A paused or expired request can leave the treasury holding the purchase. |
| Fund | A signed fill must match the request, cover at least its quantity and cost less than principal and at most the approved premium. The market consumes the digest and venue execution once. | One authorized signer can attest a false fill. An execution ID is only as reliable as its issuer. Reuse protection is per market. |
| Repay | Anyone can repay the fixed amount on the borrower’s behalf through expiry plus grace. The borrower claims collateral separately. | Repaying early gives no interest rebate. The hedge still needs settlement. Token restrictions may prevent a claim. |
| Settle | At or after expiry, the market verifies a signed price and pulls the entire computed payoff from the current treasury in one transaction. | A missing signature, allowance or payment leaves settlement open. The venue price can differ from a token’s sale price. |
| Default | An unpaid loan can enter auction strictly after grace, with settlement or strictly after the settlement deadline. A buyer takes the entire lot. | The reference is fixed at auction start. It uses the settlement price if available, otherwise the strike. The auction minimum cannot guarantee a bid. |
| Resolve | Once sold, the market pays principal, then interest, then credits borrower surplus. Only a principal shortfall creates bad debt. | A late payoff tops up the vault to the repayment amount before any borrower surplus. Share ownership can change between loss and recovery. |

The request ID becomes the loan ID. Funding is inclusive at the request cutoff. Cancellation is permissionless strictly after it, and rejection is available to a current signer while pending. Both release the reservation and create a collateral credit. A timeout alone moves nothing. The guardian can pause requests and funding. Repayment, cancellation, claims and available vault withdrawals remain open.

## What the borrower approves

The only entry point is [`requestLoan(collateral, strike, expiry, principal, maxPremium, limits)`](contracts/src/interfaces/IFloorMarket.sol). For a minimum cash requirement, set `maxPremium` to principal minus that minimum. If funding succeeds at a better price, the borrower gets the difference.

Pass the eight `Terms` fields from the reviewed market parameters, a maximum repayment in USDC base units and an absolute last funding time in `RequestLimits`. The terms must match at inclusion, including the rate, grace period, timeout and auction parameters. The full request-to-expiry repayment must fit the borrower’s cap, and the entire timeout must fit before or through the last funding time. A mismatch reverts before collateral or principal moves. Show the borrower a fresh quote before submitting again.

For example, with a 20-minute timeout and a last acceptable funding time of 12:30 UTC, the request must land by 12:10 UTC. A request at 12:08 would have a 12:28 cutoff. The limit cannot make the keeper fund or cancel on time. Use exact units for a transaction. The lightpaper’s rounded \$8,516.30 represents 8,516,301,370 mock USDC base units.

## Price the cash, then test the exit

For a fixed-balance mock with one unit of hedge per token, let `q` be whole tokens, `K` strike, `S` settlement price, `P` principal, `A` premium, `b` buffer and `r` annual rate. [FloorMath](contracts/src/libraries/FloorMath.sol) handles base units and rounding.

- The repayment limit is `q × K × (1 − b)`, rounded down at each conversion. At request time, use the longest possible term from request to expiry to check the limit.
- Net cash is `P − A`. Interest is `P × r × seconds from funding to expiry / 31,536,000`, rounded up to the nearest USDC base unit. Repayment is principal plus interest. Compare offers using `(premium + interest) / net cash` over the actual term, before any payoff or fees.
- The put pays `q × max(K − S, 0)`, rounded down. Given a full payment and a sale, the vault receives the lesser of repayment and combined proceeds. For a repaid loan, the borrower gets the payoff instead.

A low strike can make a requested amount ineligible. A false fill, unpaid settlement or token that stops tracking the stock can expose the lender after funding. None creates a right to sell early. For a pilot, stop new commitments when coverage or transferability is in doubt. Existing loans still need a funded means of repayment or recovery.

## The incentive to default

Let `D` be repayment, `H` the payoff actually collected and `B` the whole-lot sale proceeds. Assume completed settlement, sale, resolution and claims. Ignore fees and the time value of cash.

| Quantity | Amount |
| --- | --- |
| Vault principal loss | `max(P − B − H, 0)` |
| Vault shortfall including missed interest | `max(D − B − H, 0)` |
| Borrower pays to recover the tokens by repaying | `D − H` net, after advancing `D` |
| Borrower pays to recover the tokens by winning the auction | `B − max(B + H − D, 0)` net, after advancing `B` |

Subtract the last row from the one above it. **If the borrower wins, their saving equals the vault’s entire shortfall.** Competing buyers can take the tokens first. Excluding one borrower address would still leave related accounts and would do nothing to create a competing bid.

In the [seven-day example](LIGHTPAPER.md#where-the-lender-gets-paid), the \$9,000 reference exceeds repayment by \$483.70. That includes \$450 of required buffer and \$33.70 of unused capacity. A further \$16.30 of discount exhausts interest. At a \$60 settlement with \$3,000 paid, a \$55 bid per token covers principal. The first whole-cent bid that covers repayment is \$55.17.

At \$48, the borrower can save \$716.30. The [contract test](contracts/test/unit/FloorMarket.t.sol) compares both choices from the same settled state. It uses a 55-minute auction to reach the illustrative bid exactly. Without a sale there is no winning bidder, no resolution and no realized loss figure.

**Is the lender paid enough?** Suppose every loan either earns \$16.301370 or loses \$700 of principal and earns no interest. Break-even occurs when the loss happens on `16.301370 / (700 + 16.301370)` of loans, about **2.28%**. This simplified calculation excludes costs, idle capital, late recoveries and other outcomes. It estimates neither the probability of default nor the frequency of that loss.

## Compare offers for the same cash

The [lightpaper](LIGHTPAPER.md#how-much-hits-your-wallet) varies both borrowing and protection. Now hold cash at \$8,375. Keep the same 100 tokens, seven days, simulated premiums, \$60 settlement and \$48 sale. Principal must cover the cash target plus the premium.

| Strike / premium | Required principal | Repayment | Contract cap at 5% | Vault shortfall at \$48 |
| --- | ---: | ---: | ---: | ---: |
| \$85 / \$65 | \$8,440 | \$8,456.19 | \$8,075 | Request rejected |
| \$90 / \$125 | \$8,500 | \$8,516.30 | \$8,550 | \$716.30 |
| \$95 / \$325 | \$8,700 | \$8,716.68 | \$9,025 | \$416.68 |
| \$95 / \$675 | \$9,050 | \$9,067.36 | \$9,025 | Request rejected |

For the same cash the higher eligible strike costs \$200.38 more and delivers \$500 more at this settlement. The lender’s shortfall shrinks by \$299.62. At a \$95 close both puts pay zero. The [simulator tests](app/quote.test.mjs) check the cash, cap and loss calculations.

**Proposed lending test.** Before quoting, ask for a cash target and deadline. For each executable hedge, compare repayment with both the contract cap and the amount recoverable under stress from an independent whole-lot bid plus collectible hedge proceeds, net of execution costs. Record an explicit decline if either test fails. Both eligible examples above would fail a requirement to recover full repayment at \$48. Today the contract checks the cap only. A current bid can disappear before expiry, so also test a committed buyer’s ability to pay and an auction with no buyer.

## Why the whole lot sells together

**Decision.** One dealer takes every token for the current [auction price](contracts/src/FloorMarket.sol#L289). Payment and delivery happen in one transaction. A separate resolution distributes a single known sum in order, first principal, then interest, then borrower surplus. A dealer cannot take the easiest tokens and leave the lender with the hardest to sell.

**Cost.** Smaller dealers may lack cash or inventory. If a dealer requires a buyer for every token on resale, one missing buyer can delay a sale. A falling price may attract another dealer at the cost of lower recovery. In a sample HyperCore book, the best bid covers only three tokens at 101. The next bid covers two at 100, bringing the five-token total to 503 USDC.

**Limit.** Size pilot loans to observed, recent resale depth with room to spare. Check the collateral quantity separately because a principal cap still permits excess collateral. Recheck depth, costs and free stock at purchase. Revisit lot size if otherwise viable pilot auctions repeatedly fail because a smaller quantity would have sold. A dealer may eventually split its own resale between venues without changing the whole-lot purchase.

### What if nobody buys?

The price falls to its minimum and stays there. The whole lot remains for sale. Even if the put pays in full, [the market holds that cash](contracts/test/unit/FloorMarket.t.sol#L541) and the vault still carries the principal. [Resolution requires a sale](contracts/src/FloorMarket.sol#L301), so the lender's final recovery remains open.

There is no write-off path today. Before any pilot, Floor needs a tested rule for closing an unsold loan, allocating the loss and assigning any later recovery. Two options need review.

- **Time-limited sale by the owner.** After a published notice period, the owner could dispose of the entire lot during a fixed window and report the proceeds. An owner could favor a related buyer by accepting a low price or timing the sale to exclude competitors.
- **Transfer the lot to the vault.** Lenders would bear the cost of holding and selling the stock. A valuation operator could inflate its price so a favored lender withdraws too much USDC, leaving the other lenders with the loss.

## What a dealer can commit to

The [auction](contracts/src/FloorMarket.sol#L269) has a falling price and sells the entire lot to the first successful buyer. A 95% threshold in a dealer's strategy creates no claim on the lot. Another dealer can buy sooner, leaving the least attractive lots for a buyer who promised to pay 95%. A guaranteed minimum would need a separate funded commitment and a rule for simultaneous defaults. The game lets players explore that promise. Floor does not enforce it.

An independent buyer can set a maximum spend and decline a lot with insufficient resale demand. Floor settles the purchase in USDC and transfers the collateral to the caller. A quote from another venue cannot reserve a sale there. The buyer bears resale and transfer risk, and cannot claim the loan’s put. A faster bridge may free inventory sooner. It has no effect on a borrower’s deadline or the keeper’s finality checks.

The dealer owns the proposed HyperCore precompile reader for its own purchase decision. Floor checks new strikes against the [relayed mark](contracts/src/views/RelayedView.sol), and its [precompile view](contracts/src/views/PrecompileView.sol) still reverts with `NotAvailable`. A resale bid has no authority over the lending mark or the signed expiry price.

## What to monitor separately

**Lender cash.** [FloorVault](contracts/src/FloorVault.sol) counts idle USDC plus outstanding principal at face value. Only unreserved idle cash can leave. Deposits before income and withdrawals before losses can change who benefits. A defaulted unsold lot keeps principal outstanding and any hedge cash in the market. A later recovery can even reach an empty vault. These are [tested limitations](contracts/test/unit/FloorMarket.t.sol).

**Treasury exposure.** `FloorMarket.maxUnsettledPayoff()` sums the maximum contractual payout for every funded, unsettled loan in USDC base units. It rises at funding and falls only at successful settlement, including a zero payoff. Repaid and resolved positions remain in the sum until then. Two early repayments in the tests leave zero principal outstanding and up to \$18,000 still payable. The counter measures gross exposure. It reserves no money and excludes pending orders and unfunded treasury positions. Reconcile those against the venue and journal separately.

**Who has authority.** The owner sets future parameters, data sources and signer membership and can unpause. A proposed treasury must accept, and it then covers old and new settlements. The example uses one signer. The settlement process can hold both the attestor key and the treasury transaction key. The relayer controls the marks used for new strikes and simulated expiry. RPC availability, correct finalized history and timely transaction inclusion matter throughout.

**Three different zeroes.** Incomplete relay history keeps simulation pending. Complete history without an eligible mark uses the strike and settles for zero payoff. An explicitly verified settlement price of zero pays the full floor value. See the [keeper guide](keeper/README.md#simulated-quotes).

## What would justify another step?

Keep the test market small. Use one fixed-balance mock, one expiry and a designated test lender and dealer. Record sponsored bids separately from independent bids. Rehearse late cancellation and an unsold lot alongside repayment and successful default resolution. Use the [approved 20-minute window](keeper/FINALITY.md) for controlled mock requests. Keep the one-hour cap. Measure actual request, finality, fill and funding times separately.

Before considering capital, require evidence on all of the following.

1. **One tradable pair.** Verify the exact token, transferability, wrapper conversion, option multiplier, currency and corporate-action rules. Token decimals alone cannot establish one-to-one coverage. Rebasing and fee-on-transfer tokens are unsupported.
2. **Executable prices.** Record full-size, two-sided quotes for the same expiry before and after the expected wait. Include missing quotes, fees, rejected requests and timeouts. Test whole-lot exit bids at settlement, after grace and at the fallback deadline.
3. **Demand on both sides.** Ask borrowers for minimum cash, latest useful funding time, maximum repayment and repayment source before showing a price. Compare ways to raise the same cash. Require lender terms after expected losses, idle time, hedge financing and operating costs.
4. **Enforceable limits.** Verify the wallet submits exactly the terms and limits shown to the borrower. Independently cap pending and unsettled hedge exposure, fund delivery, verify custody and settlement, and test key rotation with multiple independent signers.
5. **Loss ownership.** Specify how to dispose of unsold collateral, release recovered cash and allocate late payments after exit. A first pilot could restrict a market to a single lender and maturity with an enduring recovery claim. The current transferable vault does not enforce that restriction. Require an independent review.

If a suitable option cannot trade at the intended size and maturity, pause the lending experiment. A model price can demonstrate the mechanics but cannot satisfy that test.
