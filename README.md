# Floor on Elysium

**You are the borrower.** Borrow USDC, a digital dollar, against tokenized stock for a fixed term. A price drop alone cannot force an early sale. The loan includes a put, a contract that pays if the stock price at expiry is below an agreed price called the strike.

| Role | Gives | Gets | Main risk |
| --- | --- | --- | --- |
| Borrower | Stock as collateral and the premium, the price of the put | USDC for a fixed term | Losing the stock after missing repayment |
| Lender | USDC through a lending vault | Interest if the loan pays | The sale and protection may leave a shortfall |
| Dealer | USDC for the whole lot after a default | The collateral at a falling auction price | Selling for less than expected |

**Switch to the dealer.** [Try the dealer simulator](https://floor.crede.finance/) and select **Show me how**. Decide how much to pay for all five tokens when the best bid covers only three. It uses sample data and needs no wallet.

[Read the lightpaper](LIGHTPAPER.md) · [Explore the design](DESIGN.md) · [See the testnet measurements](keeper/FINALITY.md)

## Try the same loan three ways

**Back to the borrower.** In this separate 100-token example, choose an outcome. Then switch to the lender to see what the vault receives. A put can pay in full while the vault still waits for a dealer.

Run the [interactive example](app/src/App.tsx) with Node 26.15.0 and pnpm 10.28.2. No wallet, RPC or keys required.

```sh
make -C app setup
make -C app dev
```

| Scenario | Try this |
| --- | --- |
| **Rebound** | Raise the strike to \$95. Open the comparison for the same \$8,375 of cash. What changes if the premium rises to \$675? |
| **Thin auction** | Set the strike to \$90. Move the winning bid from \$48 to \$56. When does the borrower lose the incentive to buy the tokens back at auction? |
| **No bids** | Follow the put payment. Which account holds the cash while the collateral waits for a buyer? |

Prefer a terminal puzzle? Start as a borrower in [Floor Arcade](https://github.com/crede-finance/floor-arcade) with Wick Shift. Rearrange a week of prices and try to keep the stock.

## Run the protocol locally

With Go 1.27 and Foundry installed, run the integration suite from the repository root.

```sh
git submodule update --init --recursive
make -C keeper integration
```

The suite deploys the [contracts](contracts/src/) to Anvil and runs the [Go keepers](keeper/README.md) through repayment, default, settlement and sale. It also exercises a reorg, a restart after a simulated trade and the 20-minute rehearsal window. The [research script](research/finality.py) replays saved RPC observations offline.

## Who buys the collateral?

The first dealer to accept the [falling auction price](contracts/src/FloorMarket.sol#L289) receives the whole lot. If nobody buys, the loan stays unresolved. A 95% standing bid is a scenario you can play in Last Bid. Floor offers no guaranteed buyer.

An [independent dealer](DESIGN.md#what-a-dealer-can-commit-to) receives the collateral and bears the cost of selling it. The put stays with the loan.

## Project status

**Local prototype.** The app illustrates the economics. The integration suite uses mock assets, a static price relay, simulated puts and a single signer. The Elysium testnet evidence covers RPC timing. A wallet-connected loan, a testnet lifecycle and real option execution remain open.

[Business Source License 1.1](LICENSE)
