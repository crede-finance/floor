// SPDX-License-Identifier: BUSL-1.1
pragma solidity 0.8.39;

import {IMarketView} from "./IMarketView.sol";

/// Testnet-only market view fed by allow-listed relayers. The relayer is trusted for the price and its timestamp.
///
/// A reported observation must be newer than the stored one and no later than the current block.
/// These checks cannot detect a stale price reported with a fresh timestamp. A simulated post supplies
/// zero for both HyperCore fields and uses inclusion time, which can equal the previous timestamp.
interface IRelayedView is IMarketView {
    /// A relayer was added or removed.
    /// @param relayer Relayer address.
    /// @param allowed Whether it may post marks.
    event RelayerSet(address indexed relayer, bool allowed);
    /// A relayed mark was stored. The event name carries the label required for simulated data.
    /// @param underlying Ticker.
    /// @param price USD per one whole token, 1e18 fixed point.
    /// @param coreBlock HyperCore block height reported by the relayer.
    /// @param coreTimestamp HyperCore timestamp reported by the relayer.
    /// @param relayer Poster.
    event RelayedMarkPosted(
        bytes32 indexed underlying, uint256 price, uint64 coreBlock, uint64 coreTimestamp, address indexed relayer
    );

    error NotRelayer(address caller);
    error ZeroPrice();
    error ZeroAddress();
    /// The mark is dated after the current block.
    error MarkFromFuture(uint64 coreTimestamp, uint256 blockTimestamp);
    /// A reported observation failed to advance time or a simulated post would move time backwards.
    error MarkNotNewer(uint64 coreTimestamp, uint64 storedTimestamp);

    /// Stores a mark. Relayer only.
    /// @param underlying Ticker.
    /// @param price USD per one whole token, 1e18 fixed point; non-zero.
    /// @param coreBlock HyperCore block height of the observation.
    /// @param coreTimestamp Observation time in seconds, strictly newer than the stored time and at most block time.
    /// With both HyperCore fields zero the view uses block time and allows same-second simulated posts.
    function postMark(bytes32 underlying, uint256 price, uint64 coreBlock, uint64 coreTimestamp) external;

    /// Adds or removes a relayer. Owner only.
    /// @param relayer Relayer address.
    /// @param allowed Whether it may post marks.
    function setRelayer(address relayer, bool allowed) external;

    /// Whether an address may post marks.
    /// @param relayer Address to check.
    /// @return True when allow-listed.
    function isRelayer(address relayer) external view returns (bool);
}
