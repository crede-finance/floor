// SPDX-License-Identifier: BUSL-1.1
pragma solidity 0.8.39;

import {FloorMarket} from "../../src/FloorMarket.sol";
import {IFloorMarket} from "../../src/interfaces/IFloorMarket.sol";
import {IFloorVault} from "../../src/interfaces/IFloorVault.sol";
import {IHedgeAttestor} from "../../src/interfaces/IHedgeAttestor.sol";
import {IMarketView} from "../../src/interfaces/IMarketView.sol";
import {FloorMath} from "../../src/libraries/FloorMath.sol";
import {MockTokenizedStock} from "../../src/mocks/MockTokenizedStock.sol";
import {MockUSDC} from "../../src/mocks/MockUSDC.sol";
import {PrecompileView} from "../../src/views/PrecompileView.sol";
import {FloorFixture} from "../helpers/FloorFixture.sol";
import {quoteLimits} from "../helpers/RequestLimits.sol";
import {FloorDeployment} from "../invariant/FloorHandler.sol";
import {Ownable} from "@openzeppelin/contracts/access/Ownable.sol";
import {IERC20Errors} from "@openzeppelin/contracts/interfaces/draft-IERC6093.sol";
import {IERC20Metadata} from "@openzeppelin/contracts/token/ERC20/extensions/IERC20Metadata.sol";
import {Pausable} from "@openzeppelin/contracts/utils/Pausable.sol";
import {Vm} from "forge-std/Vm.sol";

contract FloorMarketTest is FloorFixture {
    uint256 private constant COLLATERAL = 100e18;
    uint256 private constant STRIKE = 90e18;
    uint256 private constant PRINCIPAL = 8500 * UNIT;
    uint256 private constant MAX_PREMIUM = 125 * UNIT;

    FloorDeployment private _deployment;
    IFloorMarket private _market;
    IFloorVault private _vault;
    MockUSDC private _usdc;
    MockTokenizedStock private _stock;
    address private _borrower;

    function setUp() public {
        vm.warp(10 days);
        _deployment = deployFloor();
        _market = _deployment.market;
        _vault = _deployment.vault;
        _borrower = makeAddr("borrower");
        _usdc = MockUSDC(address(_market.usdc()));
        _stock = MockTokenizedStock(address(_market.collateralToken()));
        _usdc.mint(address(this), 30_000 * UNIT);
        _usdc.approve(address(_vault), type(uint256).max);
        _usdc.approve(address(_market), type(uint256).max);
        _vault.deposit(25_000 * UNIT, address(this));

        _stock.mint(_borrower, 3 * COLLATERAL);
        vm.prank(_borrower);
        _stock.approve(address(_market), type(uint256).max);
        vm.prank(_deployment.relayer);
        _deployment.relayedView.postMark(TICKER, 100e18, 1, uint64(vm.getBlockTimestamp()));
    }

    function test_noRequestCanBypassBorrowerLimits() public {
        bytes memory data = abi.encodeWithSignature(
            "requestLoan(uint256,uint256,uint64,uint256,uint256)", COLLATERAL, STRIKE, _expiry(), PRINCIPAL, MAX_PREMIUM
        );
        vm.prank(_borrower);
        (bool accepted,) = address(_market).call(data);
        assertFalse(accepted, "unprotected request still accepted");
        assertEq(_market.nextRequestId(), 1);
        assertEq(_vault.reserved(), 0);
        assertEq(_stock.balanceOf(_borrower), 3 * COLLATERAL);
    }

    function test_rehearsalWindowAllowsFundingThroughMinuteTwentyThenCancellation() public {
        IFloorMarket.Params memory p = _market.params();
        p.requestTimeout = 1 hours + 1;
        vm.expectRevert(IFloorMarket.InvalidParams.selector);
        _market.setParams(p);
        p.requestTimeout = 20 minutes;
        _market.setParams(p);

        uint256 funded = _request(MAX_PREMIUM);
        uint256 expired = _request(MAX_PREMIUM);
        uint256 cutoff = vm.getBlockTimestamp() + 20 minutes;
        vm.warp(cutoff);
        vm.expectPartialRevert(IFloorMarket.RequestNotTimedOut.selector);
        _market.cancelRequest(expired);
        _fund(funded);

        vm.warp(cutoff + 1);
        _expectFillError(expired, _fill(expired), IFloorMarket.RequestTimedOut.selector);
        _market.cancelRequest(expired);
        assertEq(_market.claimableCollateral(_borrower), COLLATERAL);
        assertEq(_vault.reserved(), 0);
        assertEq(_vault.outstandingPrincipal(), PRINCIPAL);
    }

    // A request accepted under borrower limits must keep the agreed terms,
    // a funding cutoff no later than approved and repayment within the quote.
    function test_changedTermsBeforeInclusionCannotLockBorrowerCollateral() public {
        IFloorMarket.RequestLimits memory limits = _quotedLimits();
        IFloorMarket.Params memory p = _market.params();
        p.borrowRateBps = 2000;
        _market.setParams(p);
        uint64 expiry = _expiry();
        vm.expectRevert(IFloorMarket.RequestTermsChanged.selector);
        vm.prank(_borrower);
        _market.requestLoan(COLLATERAL, STRIKE, expiry, PRINCIPAL, MAX_PREMIUM, limits);

        p.borrowRateBps = limits.terms.borrowRateBps;
        p.gracePeriod -= 1 hours;
        _market.setParams(p);
        vm.expectRevert(IFloorMarket.RequestTermsChanged.selector);
        vm.prank(_borrower);
        _market.requestLoan(COLLATERAL, STRIKE, expiry, PRINCIPAL, MAX_PREMIUM, limits);
        assertEq(_market.nextRequestId(), 1);
        assertEq(_vault.reserved(), 0);
        assertEq(_stock.balanceOf(_borrower), 3 * COLLATERAL);
    }

    function test_borrowerLimitsRejectOneExtraUnitOrSecond() public {
        IFloorMarket.RequestLimits memory limits = _quotedLimits();
        uint64 expiry = _expiry();
        limits.maxRepayment--;
        vm.expectPartialRevert(IFloorMarket.RepaymentAboveCap.selector);
        vm.prank(_borrower);
        _market.requestLoan(COLLATERAL, STRIKE, expiry, PRINCIPAL, MAX_PREMIUM, limits);

        limits.maxRepayment++;
        vm.warp(vm.getBlockTimestamp() + 1);
        vm.expectPartialRevert(IFloorMarket.FundingTooLate.selector);
        vm.prank(_borrower);
        _market.requestLoan(COLLATERAL, STRIKE, expiry, PRINCIPAL, MAX_PREMIUM, limits);
        assertEq(_market.nextRequestId(), 1);
        assertEq(_vault.reserved(), 0);
        assertEq(_stock.balanceOf(_borrower), 3 * COLLATERAL);
    }

    function testFuzz_borrowerLimitsHoldThroughFunding(uint64 delay) public {
        IFloorMarket.RequestLimits memory limits = _quotedLimits();
        uint64 expiry = _expiry();
        vm.prank(_borrower);
        uint256 id = _market.requestLoan(COLLATERAL, STRIKE, expiry, PRINCIPAL, MAX_PREMIUM, limits);

        IFloorMarket.Params memory p = _market.params();
        p.requestTimeout = 1 hours;
        p.borrowRateBps = 2000;
        _market.setParams(p);
        IFloorMarket.Request memory r = _market.getRequest(id);
        assertEq(abi.encode(r.terms), abi.encode(limits.terms));
        assertEq(r.requestedAt + r.terms.requestTimeout, limits.latestFundingAt);
        vm.warp(bound(delay, 0, limits.terms.requestTimeout) + r.requestedAt);
        _fund(id);
        assertLe(_market.getLoan(id).repayment, limits.maxRepayment);
        assertEq(_usdc.balanceOf(_borrower), PRINCIPAL - MAX_PREMIUM);
        assertEq(_vault.reserved(), 0);
    }

    function _quotedLimits() private view returns (IFloorMarket.RequestLimits memory limits) {
        limits.terms = IFloorMarket.Terms({
            requestTimeout: 120,
            gracePeriod: 6 hours,
            settlementDeadline: 24 hours,
            auctionDuration: 6 hours,
            bufferBps: 500,
            borrowRateBps: 1000,
            auctionStartBps: 10_500,
            auctionFloorBps: 5000
        });
        limits.maxRepayment = 8_516_301_370;
        limits.latestFundingAt = uint64(vm.getBlockTimestamp() + limits.terms.requestTimeout);
    }

    function test_requestRejectsInvalidTermsCollateralAndCaps() public {
        uint64 expiry = _expiry();
        IFloorMarket.RequestLimits memory limits = _quotedLimits();
        vm.expectRevert(IFloorMarket.ZeroAmount.selector);
        _market.requestLoan(0, STRIKE, expiry, PRINCIPAL, MAX_PREMIUM, limits);
        vm.expectRevert(IFloorMarket.ZeroAmount.selector);
        _market.requestLoan(COLLATERAL, STRIKE, expiry, 0, MAX_PREMIUM, limits);
        vm.expectPartialRevert(IFloorMarket.TermOutOfBounds.selector);
        _market.requestLoan(COLLATERAL, STRIKE, uint64(vm.getBlockTimestamp()), PRINCIPAL, MAX_PREMIUM, limits);
        vm.expectPartialRevert(IFloorMarket.TermOutOfBounds.selector);
        _market.requestLoan(COLLATERAL, STRIKE, expiry + 10 days, PRINCIPAL, MAX_PREMIUM, limits);
        vm.expectPartialRevert(IFloorMarket.StrikeOutOfBounds.selector);
        _market.requestLoan(COLLATERAL, 69e18, expiry, PRINCIPAL, MAX_PREMIUM, limits);
        vm.expectPartialRevert(IFloorMarket.StrikeOutOfBounds.selector);
        _market.requestLoan(COLLATERAL, 96e18, expiry, PRINCIPAL, MAX_PREMIUM, limits);
        vm.expectPartialRevert(IFloorMarket.PerLoanCapExceeded.selector);
        _market.requestLoan(COLLATERAL, STRIKE, expiry, 10_001 * UNIT, MAX_PREMIUM, limits);
        // Allow the full seven-day repayment so only the market cap can reject it.
        IFloorMarket.RequestLimits memory atCap = _quotedLimits();
        atCap.maxRepayment = 8_566_397_261;
        vm.expectRevert(
            abi.encodeWithSelector(IFloorMarket.RepaymentAboveCap.selector, atCap.maxRepayment, 8550 * UNIT)
        );
        vm.prank(_borrower);
        _market.requestLoan(COLLATERAL, STRIKE, expiry, 8550 * UNIT, MAX_PREMIUM, atCap);

        _request(MAX_PREMIUM);
        IFloorMarket.Params memory p = _market.params();
        p.borrowCap = p.perLoanCap;
        _market.setParams(p);
        vm.expectPartialRevert(IFloorMarket.BorrowCapExceeded.selector);
        _market.requestLoan(COLLATERAL, STRIKE, expiry, PRINCIPAL, MAX_PREMIUM, limits);
    }

    function test_requestRejectsStaleFutureAndUnavailableMarks() public {
        vm.warp(vm.getBlockTimestamp() + 61);
        uint64 expiry = _expiry();
        IFloorMarket.RequestLimits memory limits = _quotedLimits();
        vm.expectPartialRevert(IFloorMarket.StaleMark.selector);
        _market.requestLoan(COLLATERAL, STRIKE, expiry, PRINCIPAL, MAX_PREMIUM, limits);
        vm.mockCall(
            address(_deployment.relayedView),
            abi.encodeCall(IMarketView.mark, (TICKER)),
            abi.encode(IMarketView.Mark(100e18, 2, uint64(vm.getBlockTimestamp() + 1)))
        );
        vm.expectPartialRevert(IFloorMarket.MarkAheadOfBlock.selector);
        _market.requestLoan(COLLATERAL, STRIKE, expiry, PRINCIPAL, MAX_PREMIUM, limits);
        vm.clearMockedCalls();

        _market.setMarketView(new PrecompileView());
        vm.expectRevert(IMarketView.NotAvailable.selector);
        _market.requestLoan(COLLATERAL, STRIKE, expiry, PRINCIPAL, MAX_PREMIUM, limits);
    }

    function test_configurationAndPausePermissions() public {
        address outsider = makeAddr("outsider");
        vm.expectPartialRevert(IFloorMarket.NotGuardian.selector);
        vm.prank(outsider);
        _market.pause();
        vm.expectPartialRevert(Ownable.OwnableUnauthorizedAccount.selector);
        vm.prank(outsider);
        _market.setGuardian(outsider);
        vm.expectRevert(IFloorMarket.ZeroAddress.selector);
        _market.setMarketView(IMarketView(address(0)));

        IFloorMarket.Params memory p = _market.params();
        p.minTerm = 1 hours;
        p.requestTimeout = 1 hours;
        vm.expectRevert(IFloorMarket.InvalidParams.selector);
        _market.setParams(p);

        _market.proposeHedgeTreasury(outsider);
        _market.proposeHedgeTreasury(address(0));
        vm.expectPartialRevert(IFloorMarket.NotPendingHedgeTreasury.selector);
        vm.prank(outsider);
        _market.acceptHedgeTreasury();

        uint256 id = _request(MAX_PREMIUM);
        IHedgeAttestor.Fill memory fill = _fill(id);
        bytes[] memory signatures = _sign(_deployment.attestor.fillDigest(fill));
        vm.prank(_deployment.guardian);
        _market.pause();
        uint64 expiry = _expiry();
        IFloorMarket.RequestLimits memory limits = _quotedLimits();
        vm.expectRevert(Pausable.EnforcedPause.selector);
        _market.requestLoan(COLLATERAL, STRIKE, expiry, PRINCIPAL, MAX_PREMIUM, limits);
        vm.expectRevert(Pausable.EnforcedPause.selector);
        _market.fundLoan(id, fill, signatures);
        vm.expectPartialRevert(Ownable.OwnableUnauthorizedAccount.selector);
        vm.prank(_deployment.guardian);
        _market.unpause();
        _market.unpause();

        _market.setGuardian(outsider);
        vm.prank(outsider);
        _market.pause();
        assertTrue(_market.paused());
    }

    function test_fillChecksAndReplayAtFundingCutoff() public {
        uint256 id = _request(MAX_PREMIUM);
        IHedgeAttestor.Fill memory fill = _fill(id);
        fill.requestId = id + 1;
        _expectFillError(id, fill, IFloorMarket.FillMismatch.selector);
        fill = _fill(id);
        fill.quantity--;
        _expectFillError(id, fill, IFloorMarket.FillQuantityTooLow.selector);
        fill = _fill(id);
        fill.premium++;
        _expectFillError(id, fill, IFloorMarket.PremiumAboveMax.selector);
        fill = _fill(id);
        fill.executionId = bytes32(0);
        _expectFillError(id, fill, IFloorMarket.MissingExecutionId.selector);
        fill = _fill(id);
        fill.validUntil = uint64(vm.getBlockTimestamp() - 1);
        _expectFillError(id, fill, IFloorMarket.AttestationExpired.selector);

        fill = _fill(id);
        fill.quantity += 1;
        uint256 cutoff = vm.getBlockTimestamp() + _market.params().requestTimeout;
        vm.warp(cutoff);
        bytes32 digest = _deployment.attestor.fillDigest(fill);
        bytes[] memory signatures = _sign(digest);
        _market.fundLoan(id, fill, signatures);
        vm.expectRevert(abi.encodeWithSelector(IFloorMarket.FillAlreadyUsed.selector, digest));
        _market.fundLoan(id, fill, signatures);
    }

    function test_rejectOnlyCurrentSignerAndNeverFundAfterTimeout() public {
        uint256 first = _request(PRINCIPAL);
        uint256 second = _request(MAX_PREMIUM);
        IHedgeAttestor.Fill memory fill = _fill(first);
        fill.premium = PRINCIPAL;
        _expectFillError(first, fill, IFloorMarket.PremiumNotBelowPrincipal.selector);

        vm.expectPartialRevert(IFloorMarket.NotAttestorSigner.selector);
        _market.rejectRequest(first);
        address signer = vm.addr(_deployment.signerKeys[0]);
        vm.prank(signer);
        _market.rejectRequest(first);
        _expectFillError(first, _fill(first), IFloorMarket.RequestNotPending.selector);
        assertEq(_vault.reserved(), PRINCIPAL);
        assertEq(_stock.balanceOf(_borrower), COLLATERAL);
        assertEq(_market.claimableCollateral(_borrower), COLLATERAL);

        vm.warp(vm.getBlockTimestamp() + _market.params().requestTimeout + 1);
        _expectFillError(second, _fill(second), IFloorMarket.RequestTimedOut.selector);
        _market.cancelRequest(second);
        assertEq(_vault.reserved(), 0);
        assertEq(_market.claimableCollateral(_borrower), 2 * COLLATERAL);
        vm.prank(_borrower);
        assertEq(_market.claimCollateral(), 2 * COLLATERAL);
    }

    function test_refundTransferFailureDoesNotBlockReservationRelease() public {
        uint256 rejected = _request(MAX_PREMIUM);
        uint256 expired = _request(MAX_PREMIUM);
        vm.mockCallRevert(
            address(_stock), abi.encodeCall(_stock.transfer, (_borrower, COLLATERAL)), bytes("borrower frozen")
        );
        vm.prank(vm.addr(_deployment.signerKeys[0]));
        _market.rejectRequest(rejected);
        vm.warp(vm.getBlockTimestamp() + _market.params().requestTimeout + 1);
        _market.cancelRequest(expired);
        assertEq(_vault.reserved(), 0);
        assertEq(_market.claimableCollateral(_borrower), 2 * COLLATERAL);

        vm.mockCallRevert(
            address(_stock), abi.encodeCall(_stock.transfer, (_borrower, 2 * COLLATERAL)), bytes("borrower frozen")
        );
        vm.prank(_borrower);
        vm.expectRevert(bytes("borrower frozen"));
        _market.claimCollateral();
        assertEq(_market.claimableCollateral(_borrower), 2 * COLLATERAL);

        vm.clearMockedCalls();
        vm.prank(_borrower);
        assertEq(_market.claimCollateral(), 2 * COLLATERAL);
        assertEq(_market.claimableCollateral(_borrower), 0);
        assertEq(_stock.balanceOf(_borrower), 3 * COLLATERAL);
    }

    function test_rejectsInvalidDeploymentAndTreasuryAddresses() public {
        address treasury = _market.hedgeTreasury();
        vm.expectRevert(IFloorMarket.CollateralIsVaultAsset.selector);
        _deployMarket(_usdc, TICKER, treasury);
        vm.expectRevert(IFloorMarket.EmptyUnderlying.selector);
        _deployMarket(_stock, bytes32(0), treasury);
        vm.expectRevert(abi.encodeWithSelector(IFloorMarket.InvalidHedgeTreasury.selector, address(_vault)));
        _deployMarket(_stock, TICKER, address(_vault));
        address predicted = vm.computeCreateAddress(address(this), vm.getNonce(address(this)));
        vm.expectRevert(abi.encodeWithSelector(IFloorMarket.InvalidHedgeTreasury.selector, predicted));
        _deployMarket(_stock, TICKER, predicted);
        vm.expectPartialRevert(IFloorMarket.InvalidHedgeTreasury.selector);
        _market.proposeHedgeTreasury(address(_market));
        vm.expectPartialRevert(IFloorMarket.InvalidHedgeTreasury.selector);
        _market.proposeHedgeTreasury(address(_vault));
    }

    function test_zeroSettlementRequiresAttestationAndPaysFullFloor() public {
        uint256 id = _request(MAX_PREMIUM);
        _fund(id);
        IFloorMarket.Request memory r = _market.getRequest(id);
        vm.warp(r.expiry);
        IHedgeAttestor.Settlement memory zero = _settlement(id, 0);
        vm.expectPartialRevert(IHedgeAttestor.NotEnoughSignatures.selector);
        _market.settleHedge(id, zero, new bytes[](0));
        assertFalse(_market.getLoan(id).hedgeSettled);

        _settle(id, 0);
        assertEq(_market.getLoan(id).payoff, 9000 * UNIT);
        vm.warp(uint256(r.expiry) + r.terms.gracePeriod + 1);
        _market.startAuction(id);
        assertEq(_market.auctionPrice(id), 0);
        _market.buy(id);
        _market.resolve(id);
        assertEq(_market.getLoan(id).vaultReceived, _market.getLoan(id).repayment);
        assertEq(_market.claimable(_borrower), 9000 * UNIT - _market.getLoan(id).repayment);
    }

    function test_zeroPayoffAfterResolutionEmitsSettlementOnly() public {
        uint256 id = _request(MAX_PREMIUM);
        _fund(id);
        IFloorMarket.Request memory r = _market.getRequest(id);
        vm.warp(uint256(r.expiry) + r.terms.settlementDeadline + 1);
        _market.startAuction(id);
        vm.warp(vm.getBlockTimestamp() + r.terms.auctionDuration);
        _market.buy(id);
        _market.resolve(id);
        uint256 received = _market.getLoan(id).vaultReceived;

        vm.recordLogs();
        _settle(id, STRIKE);
        Vm.Log[] memory logs = vm.getRecordedLogs();
        assertEq(logs.length, 1);
        assertEq(logs[0].topics[0], IFloorMarket.HedgeSettled.selector);
        assertTrue(_market.getLoan(id).hedgeSettled);
        assertEq(_market.getLoan(id).vaultReceived, received);
    }

    function _deployMarket(IERC20Metadata stock, bytes32 ticker, address treasury) private {
        new FloorMarket(
            address(this),
            _deployment.guardian,
            treasury,
            stock,
            ticker,
            _vault,
            _deployment.attestor,
            _deployment.relayedView,
            defaultParams()
        );
    }

    function test_thirdPartyRepaymentSucceedsWhenBorrowerCannotReceiveCollateral() public {
        uint256 id = _request(MAX_PREMIUM);
        _fund(id);
        uint256 repayment = _market.getLoan(id).repayment;
        uint256 vaultBefore = _usdc.balanceOf(address(_vault));
        _usdc.mint(address(this), repayment);
        bytes memory transfer = abi.encodeCall(_stock.transfer, (_borrower, COLLATERAL));
        vm.mockCallRevert(address(_stock), transfer, bytes("borrower frozen"));

        _market.repay(id);
        assertEq(uint256(_market.getLoan(id).status), uint256(IFloorMarket.LoanStatus.Repaid));
        assertEq(_usdc.balanceOf(address(_vault)), vaultBefore + repayment);
        assertEq(_vault.outstandingPrincipal(), 0);
        assertEq(_market.claimableCollateral(_borrower), COLLATERAL);
        assertEq(_market.claimableCollateral(address(this)), 0);

        vm.prank(_borrower);
        vm.expectRevert(bytes("borrower frozen"));
        _market.claimCollateral();
        assertEq(_market.claimableCollateral(_borrower), COLLATERAL);

        vm.clearMockedCalls();
        vm.prank(_borrower);
        assertEq(_market.claimCollateral(), COLLATERAL);
        assertEq(_stock.balanceOf(_borrower), 3 * COLLATERAL);
    }

    function test_repayAtGraceEndUsesSnapshotAndCreditsHeldSettlement() public {
        uint256 id = _request(MAX_PREMIUM);
        IFloorMarket.Request memory request = _market.getRequest(id);
        IFloorMarket.Params memory p = _market.params();
        p.gracePeriod = 1 hours;
        p.borrowRateBps = 0;
        p.borrowCap = 0;
        p.perLoanCap = 0;
        _market.setParams(p);
        _fund(id);
        uint256 repayment = _market.getLoan(id).repayment;
        assertEq(repayment, FloorMath.repayment(PRINCIPAL, request.terms.borrowRateBps, 7 days));

        vm.warp(uint256(request.expiry) + request.terms.gracePeriod);
        _settle(id, 80e18);
        assertEq(_market.claimable(_borrower), 0);
        _market.pause();
        _market.setMarketView(new PrecompileView());
        _deployment.attestor.setSigners(new address[](0), 1);
        _usdc.mint(address(this), repayment);
        _market.repay(id);
        assertEq(_vault.outstandingPrincipal(), 0);
        assertEq(_market.claimableCollateral(_borrower), COLLATERAL);
        vm.prank(_borrower);
        assertEq(_market.claimCollateral(), COLLATERAL);
        assertEq(_stock.balanceOf(_borrower), 3 * COLLATERAL);
        assertEq(_market.claimable(_borrower), 1000 * UNIT);
        vm.prank(_borrower);
        assertEq(_market.claim(), 1000 * UNIT);
        vm.expectPartialRevert(IFloorMarket.NothingToClaim.selector);
        vm.prank(_borrower);
        _market.claim();
    }

    function test_settlementWindowsAndSingleUse() public {
        uint256 id = _request(MAX_PREMIUM);
        IHedgeAttestor.Settlement memory settlement = _settlement(id, 90e18);
        _expectSettlementError(id, settlement, IFloorMarket.LoanNotFunded.selector);
        _fund(id);
        _expectSettlementError(id, settlement, IFloorMarket.NotExpired.selector);

        vm.warp(settlement.settledAt);
        settlement = _settlement(id, 90e18);
        settlement.settledAt--;
        _expectSettlementError(id, settlement, IFloorMarket.SettlementMismatch.selector);
        settlement = _settlement(id, 90e18);
        settlement.settledAt++;
        _expectSettlementError(id, settlement, IFloorMarket.SettlementMismatch.selector);
        settlement = _settlement(id, 90e18);
        settlement.validUntil = uint64(vm.getBlockTimestamp() - 1);
        _expectSettlementError(id, settlement, IFloorMarket.AttestationExpired.selector);
        _settle(id, 90e18);
        assertEq(_market.getLoan(id).payoff, 0);
        _expectSettlementError(id, _settlement(id, 90e18), IFloorMarket.HedgeAlreadySettled.selector);
    }

    function test_repaidLoansStillNeedTreasuryCapacityUntilSettlement() public {
        uint256 first = _request(MAX_PREMIUM);
        uint256 second = _request(MAX_PREMIUM);
        assertEq(_market.maxUnsettledPayoff(), 0);
        _usdc.mint(address(this), 2 * PRINCIPAL);
        _fund(first);
        _market.repay(first);
        _fund(second);
        _market.repay(second);
        assertEq(_vault.outstandingPrincipal(), 0);
        assertEq(_market.maxUnsettledPayoff(), 18_000 * UNIT);

        vm.warp(_market.getRequest(first).expiry);
        _settle(second, 100e18);
        assertEq(_market.maxUnsettledPayoff(), 9000 * UNIT);
        _settle(first, 0);
        assertEq(_market.maxUnsettledPayoff(), 0);
        assertEq(_market.claimable(_borrower), 9000 * UNIT);
    }

    // Characterize the testnet vault. It has no record of former shareholders.
    function test_lateRecoveryAfterLastRedemptionDoesNotPayExitedLender() public {
        uint256 id = _request(MAX_PREMIUM);
        _fund(id);
        IFloorMarket.Request memory r = _market.getRequest(id);
        vm.warp(uint256(r.expiry) + r.terms.settlementDeadline + 1);
        _market.startAuction(id);
        vm.warp(vm.getBlockTimestamp() + r.terms.auctionDuration);
        assertEq(_market.buy(id), 4500 * UNIT);
        _market.resolve(id);
        assertEq(_market.maxUnsettledPayoff(), 9000 * UNIT);
        assertEq(_vault.outstandingPrincipal(), 0);
        _vault.redeem(_vault.balanceOf(address(this)), address(this), address(this));
        uint256 balance = _usdc.balanceOf(address(this));
        uint256 idle = _vault.idle();

        _settle(id, 60e18);
        assertEq(_market.maxUnsettledPayoff(), 0);
        assertEq(_vault.totalSupply(), 0);
        assertEq(_vault.idle(), idle + 3000 * UNIT);
        assertEq(_usdc.balanceOf(address(this)), balance);
    }

    function test_unsoldLotKeepsSettledCashOutsideVault() public {
        uint256 id = _request(MAX_PREMIUM);
        _fund(id);
        IFloorMarket.Request memory r = _market.getRequest(id);
        vm.warp(uint256(r.expiry) + r.terms.gracePeriod + 1);
        _settle(id, 60e18);
        _market.startAuction(id);
        vm.warp(vm.getBlockTimestamp() + r.terms.auctionDuration + 1 days);
        vm.expectPartialRevert(IFloorMarket.NotSold.selector);
        _market.resolve(id);
        assertEq(_market.auctionPrice(id), 3000 * UNIT);
        assertEq(_usdc.balanceOf(address(_market)), 3000 * UNIT);
        assertEq(_vault.available(), 16_500 * UNIT);
        assertEq(_vault.outstandingPrincipal(), PRINCIPAL);
    }

    function test_underfundedTreasuryLeavesSettlementPendingUntilFullPayoff() public {
        uint256 id = _request(MAX_PREMIUM);
        _fund(id);
        vm.warp(_market.getRequest(id).expiry);
        IHedgeAttestor.Settlement memory settlement = _settlement(id, 60e18);
        bytes[] memory signatures = _sign(_deployment.attestor.settlementDigest(settlement));
        address treasury = _market.hedgeTreasury();
        _usdc.mint(treasury, 2400 * UNIT - MAX_PREMIUM);
        vm.prank(treasury);
        _usdc.approve(address(_market), 3000 * UNIT);

        vm.expectRevert(
            abi.encodeWithSelector(IERC20Errors.ERC20InsufficientBalance.selector, treasury, 2400 * UNIT, 3000 * UNIT)
        );
        _market.settleHedge(id, settlement, signatures);
        assertFalse(_market.getLoan(id).hedgeSettled);
        assertEq(_market.getLoan(id).payoff, 0);
        assertEq(_usdc.balanceOf(treasury), 2400 * UNIT);
        assertEq(_market.maxUnsettledPayoff(), 9000 * UNIT);

        _usdc.mint(treasury, 600 * UNIT);
        _market.settleHedge(id, settlement, signatures);
        assertTrue(_market.getLoan(id).hedgeSettled);
        assertEq(_market.getLoan(id).payoff, 3000 * UNIT);
        assertEq(_usdc.balanceOf(address(_market)), 3000 * UNIT);
    }

    function test_repaidLoanCreditsSettlementFromAcceptedTreasury() public {
        uint256 id = _request(MAX_PREMIUM);
        _fund(id);
        _usdc.mint(address(this), PRINCIPAL);
        _market.repay(id);

        address replacement = makeAddr("replacement");
        _market.proposeHedgeTreasury(replacement);
        vm.prank(replacement);
        _market.acceptHedgeTreasury();
        vm.warp(_market.getRequest(id).expiry);
        _settle(id, 80e18);
        assertEq(_market.claimable(_borrower), 1000 * UNIT);
        assertEq(_usdc.balanceOf(replacement), 0);
        assertEq(_usdc.balanceOf(makeAddr("treasury")), MAX_PREMIUM);
    }

    function test_auctionRequiresDefaultAndSaleAndCreditsSurplus() public {
        vm.expectPartialRevert(IFloorMarket.LoanNotActive.selector);
        _market.repay(99);
        vm.expectPartialRevert(IFloorMarket.LoanNotDefaulted.selector);
        _market.auctionPrice(99);

        uint256 id = _request(MAX_PREMIUM);
        _fund(id);
        IFloorMarket.Request memory r = _market.getRequest(id);
        vm.warp(uint256(r.expiry) + r.terms.settlementDeadline + 1);
        vm.expectPartialRevert(IFloorMarket.RepayWindowClosed.selector);
        _market.repay(id);
        _market.startAuction(id);

        vm.expectPartialRevert(IFloorMarket.NotSold.selector);
        _market.resolve(id);
        uint256 price = _market.auctionPrice(id);
        _usdc.mint(address(this), price);
        assertEq(_market.buy(id), price);
        vm.expectPartialRevert(IFloorMarket.AlreadySold.selector);
        _market.buy(id);
        _market.resolve(id);
        uint256 repayment = _market.getLoan(id).repayment;
        assertEq(_market.claimable(_borrower), price - repayment);

        _settle(id, 80e18);
        assertEq(_market.getLoan(id).vaultReceived, repayment);
        assertEq(_market.claimable(_borrower), price - repayment + 1000 * UNIT);
    }

    // Compare the same loan in two branches. Both return all tokens to the
    // borrower. With no competing bids the cash difference equals unpaid debt.
    function test_thinAuctionCanRewardDefaultEvenWhenThePutPays() public {
        IFloorMarket.Params memory p = _market.params();
        p.auctionDuration = 55 minutes;
        _market.setParams(p);
        uint256 id = _request(MAX_PREMIUM);
        _fund(id);
        IFloorMarket.Request memory r = _market.getRequest(id);
        vm.warp(r.expiry);
        _settle(id, 60e18);
        _usdc.mint(_borrower, 200 * UNIT);
        vm.prank(_borrower);
        _usdc.approve(address(_market), type(uint256).max);
        uint256 initial = _usdc.balanceOf(_borrower);
        uint256 beforeChoice = vm.snapshotState();

        vm.startPrank(_borrower);
        _market.repay(id);
        _market.claimCollateral();
        _market.claim();
        vm.stopPrank();
        uint256 netRepayment = initial - _usdc.balanceOf(_borrower);
        assertEq(netRepayment, 5_516_301_370);
        assertEq(_stock.balanceOf(_borrower), 3 * COLLATERAL);

        assertTrue(vm.revertToState(beforeChoice));
        vm.warp(uint256(r.expiry) + r.terms.gracePeriod + 1);
        _market.startAuction(id);
        vm.warp(vm.getBlockTimestamp() + 25 minutes);
        vm.prank(_borrower);
        assertEq(_market.buy(id), 4800 * UNIT);
        _market.resolve(id);
        assertEq(_stock.balanceOf(_borrower), 3 * COLLATERAL);
        assertEq(_market.claimable(_borrower), 0);
        uint256 difference = netRepayment - (initial - _usdc.balanceOf(_borrower));
        IFloorMarket.Loan memory loan = _market.getLoan(id);
        assertEq(difference, 716_301_370);
        assertEq(difference, loan.repayment - loan.vaultReceived);
    }

    function test_lightpaperFullPutAndThinAuctionLeavePrincipalLoss() public {
        // The 105% to 50% curve drops one percentage point per minute, reaching exactly 80% after 25 minutes.
        IFloorMarket.Params memory p = _market.params();
        p.auctionDuration = 55 minutes;
        _market.setParams(p);

        uint256 assetsBefore = _vault.totalAssets();
        uint256 id = _request(MAX_PREMIUM);
        _fund(id);
        assertEq(_usdc.balanceOf(_borrower), 8375 * UNIT);
        assertEq(_market.getLoan(id).repayment, 8_516_301_370);

        IFloorMarket.Request memory r = _market.getRequest(id);
        vm.warp(r.expiry);
        _settle(id, 60e18);
        assertEq(_market.getLoan(id).payoff, 3000 * UNIT);

        vm.warp(uint256(r.expiry) + r.terms.gracePeriod + 1);
        _market.startAuction(id);
        vm.warp(vm.getBlockTimestamp() + 25 minutes);
        assertEq(_market.buy(id), 4800 * UNIT);

        // Only missing principal is bad debt. The vault earns no interest on this loan.
        vm.expectEmit(address(_market));
        emit IFloorMarket.LoanResolved(id, 7800 * UNIT, 0, 0, 700 * UNIT);
        vm.expectEmit(address(_vault));
        emit IFloorVault.BadDebt(PRINCIPAL, 7800 * UNIT, 700 * UNIT);
        _market.resolve(id);
        assertEq(_market.getLoan(id).vaultReceived, 7800 * UNIT);
        assertEq(_vault.outstandingPrincipal(), 0);
        assertEq(_vault.totalAssets(), assetsBefore - 700 * UNIT);
    }

    function _expiry() private view returns (uint64) {
        return uint64(vm.getBlockTimestamp() + 7 days);
    }

    function _request(uint256 maxPremium) private returns (uint256 id) {
        uint64 expiry = _expiry();
        IFloorMarket.RequestLimits memory limits = quoteLimits(_market.params(), PRINCIPAL, expiry);
        vm.prank(_borrower);
        return _market.requestLoan(COLLATERAL, STRIKE, expiry, PRINCIPAL, maxPremium, limits);
    }

    function _fund(uint256 id) private {
        IHedgeAttestor.Fill memory fill = _fill(id);
        _market.fundLoan(id, fill, _sign(_deployment.attestor.fillDigest(fill)));
    }

    function _fill(uint256 id) private view returns (IHedgeAttestor.Fill memory) {
        return IHedgeAttestor.Fill({
            market: address(_market),
            requestId: id,
            venue: "SIM",
            underlying: TICKER,
            strike: STRIKE,
            expiry: _market.getRequest(id).expiry,
            quantity: COLLATERAL,
            premium: MAX_PREMIUM,
            venueRef: bytes32(id),
            executionId: bytes32(id),
            validUntil: uint64(vm.getBlockTimestamp() + 1 hours),
            signerSetEpoch: _deployment.attestor.signerSetEpoch()
        });
    }

    function _settle(uint256 id, uint256 price) private {
        IHedgeAttestor.Settlement memory settlement = _settlement(id, price);
        uint256 payoff = FloorMath.payoff(COLLATERAL, STRIKE, price, _market.priceScale());
        if (payoff != 0) {
            address treasury = _market.hedgeTreasury();
            _usdc.mint(treasury, payoff);
            vm.prank(treasury);
            _usdc.approve(address(_market), payoff);
        }
        _market.settleHedge(id, settlement, _sign(_deployment.attestor.settlementDigest(settlement)));
    }

    function _settlement(uint256 id, uint256 price) private view returns (IHedgeAttestor.Settlement memory) {
        return IHedgeAttestor.Settlement({
            market: address(_market),
            loanId: id,
            settlementPrice: price,
            settledAt: _market.getRequest(id).expiry,
            validUntil: uint64(vm.getBlockTimestamp() + 1 hours),
            signerSetEpoch: _deployment.attestor.signerSetEpoch()
        });
    }

    function _expectFillError(uint256 id, IHedgeAttestor.Fill memory fill, bytes4 errorSelector) private {
        bytes[] memory signatures = _sign(_deployment.attestor.fillDigest(fill));
        vm.expectPartialRevert(errorSelector);
        _market.fundLoan(id, fill, signatures);
    }

    function _expectSettlementError(uint256 id, IHedgeAttestor.Settlement memory settlement, bytes4 errorSelector)
        private
    {
        bytes[] memory signatures = _sign(_deployment.attestor.settlementDigest(settlement));
        vm.expectPartialRevert(errorSelector);
        _market.settleHedge(id, settlement, signatures);
    }

    function _sign(bytes32 digest) private view returns (bytes[] memory signatures) {
        (uint8 v, bytes32 r, bytes32 s) = vm.sign(_deployment.signerKeys[0], digest);
        signatures = new bytes[](1);
        signatures[0] = abi.encodePacked(r, s, v);
    }
}
