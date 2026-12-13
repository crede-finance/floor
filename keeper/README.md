# Floor keepers

The three Go commands operate a single Floor market. Hedge execution uses the simulated `SIM` venue. The relayer publishes a static test mark. The Hypercall and Hyperliquid adapters remain disabled pending venue documentation.

## Run on local Anvil

Run `make -C keeper integration` from the repository root to start an isolated Anvil node, deploy the contracts, and exercise repayment, default, crash recovery and a pre-finality reorg.

For a local deployment, run `make -C keeper build` and copy `keeper.example.yaml` to a configuration file. Fill in the market address, the initial scan block and the simulated settlement relay. Use the same configuration and bbolt file for all three processes. The simulator and the hedgekeeper commit their records separately in that file so restart can recover a completed execution.

Set `FLOOR_KEEPER_CONFIG` to the YAML path. Each YAML setting can be overridden by its uppercase name prefixed with `FLOOR_`. List overrides take comma-separated values. Relative state and quote CSV paths resolve from the YAML file.

- Run `make -C keeper run-relayer` with `FLOOR_TX_KEY_FILE` pointing to an allow-listed relayer's key.
- Run `make -C keeper run-hedgekeeper` with the current single attestor signer's key in `FLOOR_SIGNER_KEY_FILE` and a funded sender in `FLOOR_TX_KEY_FILE`. The signer also needs gas to reject a request.
- Run `make -C keeper run-settlekeeper` with the same attestor key and the funded hedge treasury's key as the sender. A different sender can settle when the treasury has already granted sufficient USDC allowance.

Key variables hold absolute file paths outside the checkout. Key files must be readable only by their owner. Use mode `0600` or `0400`. On Anvil, use disposable test keys. Each process journals signed transactions before submission and shares the sender's nonce state with other keeper processes that use the same database.

A keeper waits for external predecessors to finalize before it signs a successor. Recovery fees must fit the sender's balance, and repeated fee increases require a newer block. The dynamic recovery tip ceiling is the greater of twice the original signed tip and `recovery_tip_floor_wei` (1 gwei by default). Transaction preparation runs outside the shared database lock.

The relayer keeps publishing to each address pinned by a simulated purchase until its expiry observation is recorded. Keep those addresses allow-listed for the relayer and readable by the RPC after changes to `simulated_settlement_relay`.

Request and purchase state is scoped to the chain ID, genesis, market address and canonical market
creation block hash. The keeper verifies the creation anchor during operation. `deployment_block`
only controls the initial scan position. The keeper verifies the hash of its last scanned finalized block
before replaying transactions or processing work. If a restored snapshot replaced that block, the keeper
pauses and preserves its state for reconciliation. Reaching the old block height again does not clear
the mismatch. A disposable local Anvil reset can start with a fresh state file.

Stop the old keeper binaries before upgrading. The new binaries migrate one legacy namespace with
matching canonical request origins and rebuild its scan cursor. Each newly indexed request is added
to both work queues atomically. A separate, resumable pass reviews legacy audit records without an
enrollment marker, including IDs below the old queue cursor. It uses finalized request and loan state,
durable purchases and open simulated settlement observations to restore outstanding work.

The hedgekeeper also checks saved `funded` purchases against finalized requests and funding events, including
purchases the old queues already retired. It restores the saved fill to the funding queue for a pending request
and tracks a cancelled, rejected, or differently funded request's fill as a treasury position. It restores
settlement work from the finalized loan state. The keeper verifies the upgrade's finalized checkpoint until
the request scanner has covered that block. For an in-place
upgrade before restarting the keepers, back up the stopped database, set `FLOOR_KEEPER_CONFIG` to its deployment
config, and run `keeper/bin/hedgekeeper --upgrade-state`. The command updates the existing file using finalized
RPC reads and requires no signing keys. Restarting or rerunning it resumes any unfinished upgrade.

Records from previous deployments remain under their original namespaces. Each sender journal entry
records its originating market scope. Replay checks that scope's history even when the sender is shared
with another market. A history mismatch leaves the entry in place and pauses work. The keeper quarantines
signed entries whose creation anchor was replaced or whose provenance is incomplete. This includes older
journal formats without a market scope. Quarantined entries remain under `orphaned-transactions/` in bbolt. Older contracts without `deploymentBlock()`
require access to historical code so the keeper can identify their creation block.

Set `observability_addr` to a host and port, such as `127.0.0.1:9101`, to expose `/healthz`, `/livez`, and
Prometheus-format `/metrics`. Use a different port for each keeper process. Readiness (`/healthz`) requires
the latest pass to succeed within `max(3 * poll_interval + rpc_timeout, 2m)`. Per-request failures make
`/healthz` unready while the keeper continues processing other requests. Liveness (`/livez`) returns 200
while any pass (successful or failed) completes within `max(readiness_window, 10m)`, measured from the later
of process start and the last completed pass. This keeps initial history indexing and slow passes from
triggering restart loops as long as they finish within that liveness window; configure additional startup
probe allowance if initial indexing from `deployment_block` can exceed it. `/metrics` exposes cumulative and latest-pass pass and work failure counts, `floor_keeper_ready`,
`floor_keeper_last_pass_duration_seconds` (omitted before the first pass), `floor_keeper_info{role,chain_id,market}`,
and for `hedgekeeper` (once sampled) `floor_keeper_finality_lag_seconds`, `floor_keeper_funding_window_seconds`,
and `floor_keeper_finality_sample_timestamp_seconds`. The listener is disabled when the setting is empty.

A static heartbeat on the updated relay uses the timestamp of its inclusion block and reports zero as its
HyperCore height. Older pinned relays can still receive marks from advancing canonical head timestamps.
The relayer and attestation workers suspend clock-sensitive submissions when their host clock is more
than 60 seconds ahead of the latest block. A chain that stays idle longer than this limit needs a new
block before those submissions can resume.

## Simulated quotes

Optional CSVs use the header `underlying,strike,expiry,quantity,premium`. Strike uses 1e18 price units, expiry uses RFC 3339, quantity uses collateral base units and premium uses USDC base units. A CSV row must match all put terms and the quantity. Without a matching row the simulator prices the put from a fresh relay mark, the configured implied volatility and the spread. Simulated equity puts expire at 20:00 UTC. A quote expiring before an execution can be refreshed after reconciliation while the funding window is still open.

## Elysium testnet finality

The keeper only buys after verifying the exact request event under the finalized head. Two read-only CLI modes cover pre-deployment sizing and post-deployment verification; neither requires signing keys:

- **Pre-deployment sizing (`--measure-finality`):** Run `keeper/bin/hedgekeeper --measure-finality --duration 1h --interval 5s --csv research/data/finality.csv` against the intended chain ID and RPC before deploying a market. It needs no `market`, `state_path`, or `simulated_settlement_relay` (and accepts an empty `FLOOR_KEEPER_CONFIG` with `FLOOR_CHAIN_ID` and `ELYSIUM_TESTNET_RPC_URL` or `FLOOR_RPC_URL`). Optional flags are `--interval` (default `5s`), `--csv` (per-sample CSV flushed each tick with redacted errors), and `--min-term` (default `72h`). The sampler verifies `eth_chainId` before starting, applies an independent `rpc_timeout` to every RPC call, counts RPC errors and head-behind-finalized anomalies without aborting, drops unfinalized tracked blocks across sampling gaps longer than `3 * interval`, and prints a partial JSON summary with `"completed": false` on `SIGINT` or `SIGTERM`. Output on `stdout` reports `p50`/`p95`/`p99`/`max` with `count`, `failures`, and `negative_count` for timestamp lag (`latest.Time - finalized.Time`), signed wall-clock time to finality, and signed head staleness, together with the four timing inputs and post-finality execution budget (`poll + callTimeout + quoteTTL + callTimeout + poll + signatureTTL`, `67 s` at defaults) from `worker.HedgeExecutionBudget`. The recommended `requestTimeout` is `roundUpToMinute(ceil(max TTF) + ceil(budget))` (with the `p99` variant printed alongside for comparison) and is checked against `FloorMarket` bounds (`30 s` to `1 h`, strictly below `minTerm`).
- **Post-deployment Gate 2 check (`--check-finality`):** Run `keeper/bin/hedgekeeper --check-finality` against the deployed market configuration before enabling testnet keepers. This single-shot preflight reads the deployed market's `requestTimeout` and checks that current finality lag is strictly below it. The hedgekeeper also runs this preflight on testnet startup; it continues to reconcile existing purchases and expire requests when finalized blocks are available, while new buys require finalized lag to stay below the request's funding window.

On November 19, 2026 four samples from the public Elysium testnet RPC showed a 451-617 second gap between latest and finalized block timestamps, exceeding the 120-second default funding window in plan section 5.7. On December 11, 2026 a 1-hour `--measure-finality` run against the Alchemy Elysium testnet RPC (`645/645` samples, `0` RPC errors, `0` anomalies, `0` gaps, `4` finality jumps forming `3` complete ~15-minute batch intervals of `895`, `903`, and `916 s`) observed timestamp lag of `p50 479 s / p99 921 s / max 938 s`, wall-clock time to finality of `p50 476.13 s / p99 922.18 s / max 938.18 s` (`482` finalized tracked blocks), and head staleness of `p50 1.06 s / max 2.69 s` (provisional `1020 s` / 17-minute window with the `67 s` execution budget, ~14 s headroom). A follow-up 24-hour run completed on December 12, 2026 (`9967/10035` samples, `68` RPC errors, `0` anomalies, `23` sampling gaps totaling `9.09 h` across a `742.9 s` RPC outage and overnight host sleep, `597` dropped tracked blocks, `71` finality jumps, `14.91 h` active sampling). Normal uninterrupted batches stayed in the `889.20-927.42 s` range (median `905.29 s`, post-jump lag `19-43 s`, non-stall max TTF `950.95 s`, catch-up max `993.26 s`), but one gap-free `5570.71 s` (92.8-minute) on-chain finality stall (`16:05:12Z` to `17:38:03Z` on December 11, `0` RPC errors) drove overall lag to `p50 513 s / p95 2789 s / p99 5036 s / max 5590 s` and wall-clock TTF across `9322` finalized tracked blocks to `p50 511.16 s / p95 2970.56 s / p99 5070.56 s / max 5594.56 s` (head staleness `p50 1.03 s / max 3.16 s`, `0` negatives). With the `67 s` execution budget, the raw 24-hour recommendations (`5700 s` / 1h35m from max TTF; `5160 s` / 1h26m from p99 TTF) both exceed `FloorMarket`'s 1-hour (`3600 s`) cap (`window_valid: false`), pending the Amendment A8 decision before Gate 2.
