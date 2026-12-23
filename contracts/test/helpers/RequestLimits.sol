// SPDX-License-Identifier: BUSL-1.1
pragma solidity 0.8.39;

import {IFloorMarket} from "../../src/interfaces/IFloorMarket.sol";
import {FloorMath} from "../../src/libraries/FloorMath.sol";

/// Build a borrower's quote at the current test timestamp from the displayed parameters.
function quoteLimits(IFloorMarket.Params memory p, uint256 principal, uint64 expiry)
    view
    returns (IFloorMarket.RequestLimits memory limits)
{
    limits.terms = IFloorMarket.Terms({
        requestTimeout: p.requestTimeout,
        gracePeriod: p.gracePeriod,
        settlementDeadline: p.settlementDeadline,
        auctionDuration: p.auctionDuration,
        bufferBps: p.bufferBps,
        borrowRateBps: p.borrowRateBps,
        auctionStartBps: p.auctionStartBps,
        auctionFloorBps: p.auctionFloorBps
    });
    limits.maxRepayment = FloorMath.repayment(principal, p.borrowRateBps, expiry - block.timestamp);
    limits.latestFundingAt = uint64(block.timestamp) + p.requestTimeout;
}
