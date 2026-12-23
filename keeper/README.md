# Floor keepers

The three Go commands operate a single Floor market. Hedge execution uses the simulated `SIM` venue. The relayer publishes a static test mark. Live Hypercall and Hyperliquid execution is disabled. None of these commands trades the dealer's inventory or moves proceeds between networks.

## Run on local Anvil

Run `make -C keeper integration` from the repository root to start an isolated Anvil node, deploy the contracts, and exercise repayment, default, crash recovery and a pre-finality reorg. The `controlled-20-minute-window` case runs the [approved mock request timeout](FINALITY.md) on Anvil. The other cases use 120 seconds. These tests exercise the contract setting locally. Testnet inclusion times remain unmeasured.

For a local deployment, run `make -C keeper build` and copy `keeper.example.yaml` to a configuration file. Fill in the market address, the initial scan block and the simulated settlement relay. Use the same configuration and bbolt file for all three processes. The simulator and the hedgekeeper commit their records separately in that file so restart can recover a completed execution.

Set `FLOOR_KEEPER_CONFIG` to the YAML path. Each YAML setting can be overridden by its uppercase name prefixed with `FLOOR_`. List overrides take comma-separated values. Relative state and quote CSV paths resolve from the YAML file.

- Run `make -C keeper run-relayer` with `FLOOR_TX_KEY_FILE` pointing to an allow-listed relayer's key.
- Run `make -C keeper run-hedgekeeper` with the current single attestor signer's key in `FLOOR_SIGNER_KEY_FILE` and a funded sender in `FLOOR_TX_KEY_FILE`. The signer also needs gas to reject a request.
- Run `make -C keeper run-settlekeeper` with the same attestor key and the funded hedge treasury's key as the sender. A different sender can settle when the treasury has already granted sufficient USDC allowance.

Key variables hold absolute file paths outside the checkout. Key files must be readable only by their owner. Use mode `0600` or `0400`. On Anvil, use disposable test keys. Each process journals signed transactions before submission and shares the sender's nonce state with other keeper processes that use the same database.

A keeper waits for external predecessors to finalize before it signs a successor. Recovery fees must fit the sender's balance, and repeated fee increases require a newer block. The dynamic recovery tip ceiling is the greater of twice the original signed tip and `recovery_tip_floor_wei` (1 gwei by default). Transaction preparation runs outside the shared database lock.

The relayer keeps publishing to each address pinned by a simulated purchase until its expiry observation is recorded. Keep those addresses allow-listed for the relayer and readable by the RPC after changes to `simulated_settlement_relay`.

## Deployment identity and recovery

State is scoped by chain ID, genesis, market address and the canonical hash of the market creation block.
The keeper checks the constructor’s ownership event and its transaction receipt. The Solidity block
number and configured scan start are hints. If neither locates the receipt, the RPC needs historical
code for a creation search. Keep access to creation logs and receipts. A saved deployment under a
contradictory block hash requires reconciliation before reuse.

Set `deployment_block` to the creation receipt’s RPC height. A later start can omit requests.
Correcting it downwards on the same database prepends the missing pages. Older databases without
a recorded start replay once from the configured height. Each page commits coverage, audit entries
and both work queues together. A restart resumes from the last committed page. Re-reading an
identical origin preserves completed work. A conflicting origin, changed creation block or replaced
finalized checkpoint stops processing. Returning to the same block number cannot clear a hash mismatch.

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
journal formats without a market scope. Quarantined entries remain under `orphaned-transactions/` in bbolt.

### If the sources disagree

1. Stop all three processes. Preserve the full bbolt file and the deployment record together.
   Work on a copy. Verify chain, genesis, market, creation receipt, finalized checkpoint and sender.
   Keep the signed transaction history, including replacements and quarantined records.
2. **Finalized chain state** owns request origins, status, funded execution identity and completed
   effects. Scan from creation and compare the IDs through `nextRequestId() - 1` at the same finalized
   block. Latest state can veto a submission. Wait for finalized evidence before retiring work.
3. **The venue** owns execution, terms, premium, relay pin and settlement credit. **The journal**
   owns authorized attempts, deadlines, signed bytes, nonce history and retry progress. If a
   process stopped after execution, recover that same purchase by ID before any retry. The SIM
   venue returns the stored outcome for a repeated ID even if the expiry schedule has changed.
   It writes separately in the shared file. Replaying logs cannot recreate a lost SIM execution.
   An empty replacement database cannot prove that a purchase never happened.
4. Restore the matching state, correct the scan start and run the upgrade above. Allow discovery
   to catch up over multiple passes for long histories. A pending request with a verified fill needs
   funding work while eligible. A different or cancelled funding outcome leaves the fill with the
   treasury. A funded loan needs settlement even after repayment or resolution, plus any open auction
   work. With incomplete evidence, preserve the records and recover the original venue data before
   resuming purchases. Never guess a settlement relay or buy again to fill a gap.

### Monitoring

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

Optional CSVs use the header `underlying,strike,expiry,quantity,premium`. Strike uses 1e18 price units, expiry uses RFC 3339, quantity uses collateral base units and premium uses USDC base units. A CSV row must match all put terms and the quantity. Without a matching row the simulator prices the put from a fresh relay mark, the configured implied volatility and the spread. A quote expiring before an execution can be refreshed after reconciliation while the funding window is still open.

The [simulator](internal/venue/simulated.go) checks the equity expiry clock when loading a CSV, quoting a put or making a new purchase. It uses 16:00 New York time, normally 20:00 UTC in daylight time and 21:00 UTC in standard time. Eight previously listed NVDA dates in 2026 retained 20:00 UTC. For example, December 17 expires at 21:00 UTC and December 25 at 20:00 UTC. See [Hypercall's settlement rules](https://docs.hypercall.xyz/docs/venue-rules/oracles/). This offline check does not establish that a given date, strike or quantity trades.

Check older CSVs against the exact instrument expiry before reusing them. A mismatched row stops loading. Never shift a recorded execution to a new hour. Reconciliation and settlement use the original fill's expiry and pinned relay.

At expiry the simulator waits for complete finalized history from the pinned relay. It uses the
latest eligible observation at or before expiry, no more than 60 seconds old. Incomplete history
retries. Complete history with no eligible mark uses the strike, producing zero simulated payoff.
A static heartbeat can keep a constant test price fresh. It supplies no evidence of a tradable market.

The generic settlement interface supports a full-floor payoff when a venue explicitly verifies a
zero price. The current SIM path cannot produce that outcome. The [relay](../contracts/src/views/RelayedView.sol)
rejects zero prices, and the simulator ignores all nonpositive observations.

## Elysium testnet finality

[December measurements and window comparison](FINALITY.md) · [Market design and risks](../DESIGN.md)

Both commands are read-only and need no keys. Build them with `make -C keeper build`. From the
repository root, set `FLOOR_CHAIN_ID=99801` and supply the intended endpoint through
`ELYSIUM_TESTNET_RPC_URL` or `FLOOR_RPC_URL`. The sampler needs no market, state or relay.
Use a fresh output name because the sampler truncates the named CSV.

```sh
FLOOR_KEEPER_CONFIG= keeper/bin/hedgekeeper --measure-finality \
  --duration 1h --interval 5s --min-term 72h --csv research/data/new-finality.csv
```

Different blocks can have the same timestamp. At the same height, latest and finalized must agree
on the block hash. One block apart, the latest block must name the finalized block as its parent.
Across a larger gap, the two headers alone cannot establish ancestry. If the heads conflict, the
keeper defers decisions that depend on that pair and keeps outstanding work for reconciliation.
The keeper verifies the original request block separately before a purchase.

The sampler checks the chain ID and gives each RPC call its own timeout. The CSV records each
attempt, redacted errors, gap markers and both header hashes on successful reads. JSON on stdout
reports signed timing statistics and counts. A gap longer than three intervals drops pending heights.
The sampler records the greatest unfinished age on either clock at the last successful observation
before each gap and at the end. Exact-height hash conflicts are discarded. When finality jumps over a height, timing
measures the crossing without verifying the intervening block hash.

- The raw estimate is the first whole minute strictly above the maximum `funding_age_seconds`
  plus the rounded-up execution budget. Funding age uses the later of host and latest-block time
  at the crossing. Wall-clock time to finality stays signed and is reported separately. The p99 alternative is descriptive. The default budget is
  `poll + RPC timeout + quote TTL + RPC timeout + poll + signature TTL` or **67 seconds**.
- `window_within_contract_bounds` checks the maximum-based estimate against 30 seconds to one
  hour inclusive and strictly below the configured minimum term. `window_valid` also requires a
  completed run, a recent successful sample and no unfinished wait known to consume the proposed
  window with the budget. If any consistent sample puts the host more than 60 whole seconds ahead
  of the latest block, the run stays invalid even after the RPC recovers. The CSV and statistics
  retain those observations. No completed waits means no recommendation. Interruption produces
  partial JSON. Check the exit code, failures and gaps as well as both flags.
- After deployment, set `FLOOR_KEEPER_CONFIG` to the market configuration and run
  `keeper/bin/hedgekeeper --check-finality`. This enforces the same 60-second signing limit and
  checks the finalized block's age on the later of the host and latest-block clocks. That age plus
  the execution budget must be strictly below the deployed timeout. The command also reports the
  raw timestamp lag. A single passing sample cannot establish reliable funding. The testnet startup
  check warns on failure and keeps recovery running.

### Purchase and cancellation deadlines

Use the request’s snapshotted cutoff, `requestedAt + requestTimeout`, on both the chain and host
clocks. Fresh quotes require more than the full execution budget remaining. For a buy, leave
`RPC timeout + poll + signature TTL` (**41 seconds** at defaults) for the call to return, the next
pass and funding inclusion. The persisted execution deadline is the earlier of that limit and
quote expiry. Before submitting, the keeper checks the finalized origin again, checks for a busy
sender nonce and refreshes funding eligibility. This cannot reserve a nonce or guarantee inclusion.

Retries respect the tighter cutoff while reconciling earlier authorizations through their original
deadlines. Already executed fills can fund through the inclusive contract cutoff. Orders that fail
to fund are reconciled as treasury positions once final state establishes the outcome.

The hedgekeeper discovers requests through finalized logs. During a stall it may not see an
expired request yet. From the request receipt, verify the market and ID, then read the current
status and snapshotted cutoff. If still pending **strictly after** that cutoff, anyone can submit
`cancelRequest(id)`, including while paused. Confirm cancellation, then the borrower calls
`claimCollateral()`. If funding won the race, follow the loan’s repayment terms instead.
