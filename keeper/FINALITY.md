# Elysium testnet timing

**Approved December 15, 2026.** Use a 20-minute (1,200-second) request timeout for a controlled mock rehearsal. Keep the one-hour contract cap and the 120-second default for ordinary local tests. This decision covers the timeout only. Testnet deployment and broadcasts remain separate decisions.

[Local Anvil tests](internal/command/integration_test.go) now exercise the approved window. No timeout within the contract cap covered the longest observed wait, even before adding execution time. Include an unfunded request and permissionless cancellation in the rehearsal.

## What the RPC showed

Both runs used the same Alchemy endpoint on chain 99801 with a five-second sampling interval. A successful sample reads finalized first and latest second. Timestamp lag compares the two block timestamps. Time to finality (TTF) here measures wall time from a sampled latest block’s timestamp until the first observation of a finalized height at or above it.

| Observation | Dec 11, one hour | Dec 11–12, 24 hours |
| --- | ---: | ---: |
| Successful samples / attempts | 645 / 645 | 9,967 / 10,035 |
| RPC errors / anomalous samples | 0 / 0 | 68 / 0 |
| Sampling gaps / elapsed time in gaps | 0 / 0 | 23 / 9.09 h |
| Completed / dropped / still open heights | 482 / 0 / 163 | 9,322 / 597 / 48 |
| Timestamp lag, median / p95 / p99 / max (s) | 479 / 883 / 921 / 938 | 513 / 2,789 / 5,036 / 5,590 |
| TTF, median / p95 / p99 / max (s) | 476.13 / 879.13 / 922.18 / 938.18 | 511.16 / 2,970.56 / 5,070.56 / 5,594.56 |
| Latest head age, median / max (s) | 1.06 / 2.69 | 1.03 / 3.16 |
| Max-based / p99-based window with 67 s budget | 17 / 17 min | 95 / 86 min |

Four earlier public RPC samples on Nov 19 showed 451–617 seconds of lag. The one-hour run had four finalized-height advances separated by 895, 903 and 916 seconds. The 24-hour run had 71 advances. Of 46 uninterrupted intervals, 44 lasted 889.20–927.42 seconds (median 905.29). The other two were a stall and a catch-up.

**The stall matters.** From 16:05:12 to 17:38:03 UTC on Dec 11 the endpoint showed no finalized-height advance for 5,570.71 seconds, with uninterrupted sampling and no RPC errors. Lag was still 970 seconds after the first advance and fell to 39 seconds after another 28.70 seconds. The longest wait outside those two intervals was 950.95 seconds. The longest catch-up wait was 993.26 seconds.

The endpoint alone cannot locate the cause of the stall. A 742.9-second RPC outage and overnight host sleep also interrupted observation, leaving about 14.91 hours of active sampling. The historical CSVs lack block hashes. Treat the results as height crossings. A keeper purchase separately verifies the exact request origin. The latest timestamp never led the host in these runs, so funding age and wall-clock TTF agree.

## How much room was left?

Use the later of the host and latest block clocks at observation. Count a completed height only if its elapsed time plus the 67-second execution budget is strictly below the window.

| Window | Fits among 9,322 completed heights | Share |
| --- | ---: | ---: |
| 2 min | 270 | 2.90% |
| 17 min | 8,492 | 91.10% |
| 20 min | 8,529 | 91.49% |
| 30 min | 8,636 | 92.64% |
| 60 min | 8,955 | 96.06% |

These are correlated observations from batches. Missing time, dropped heights and still-open heights are excluded. There were no loan requests in this experiment. No percentage here estimates a borrower’s chance of funding.

Twenty minutes leaves about 140 seconds beyond the longest catch-up wait plus the assumed budget. Raising it to 30 minutes would have included 107 more observations while extending the time before an unfunded borrower can cancel by ten minutes. Neither window handles the stall. A fresh, always-awake run against independent endpoints and actual request-to-inclusion measurements are still needed.

## Reproduce the comparison

The original raw samples stay outside Git. From the repository root, with the original files in place, run:

```sh
cd research
uv run --locked python finality.py data/finality-99801-24h-20261211.csv
```

| File | SHA-256 |
| --- | --- |
| `finality-99801-1h-20261211.csv` | `2fd0114372afd6100d1326da42ab0f62f85bbbf5fe04e442d9d4ff77ab9a4bce` |
| `finality-99801-24h-20261211.csv` | `f9092d6ab195639e3ec1cdc35155488c552f2c37f5bee08784646817ae475bf5` |

Replaying the first five hours of the longer run illustrates a failure mode. The old calculation endorsed 1,020 seconds from completed waits even though 792 heights were still open and the oldest had already waited at least 4,455.84 seconds. The [sampler](internal/command/finality.go) now flags that window as invalid. The same check applies just before a sampling gap. See [measurement and preflight](README.md#elysium-testnet-finality) for the current reporting rules.
