package command

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rpc"

	"github.com/crede-finance/floor/keeper/internal/chain"
)

const (
	minMarketRequestTimeout = 30 * time.Second
	maxMarketRequestTimeout = time.Hour
	defaultMarketMinTerm    = 3 * 24 * time.Hour
	defaultSampleInterval   = 5 * time.Second
)

type finalityHeaderReader interface {
	ChainID(ctx context.Context) (*big.Int, error)
	HeaderByNumber(ctx context.Context, number *big.Int) (*types.Header, error)
}

type finalityClock interface {
	Now() time.Time
	WithTimeout(parent context.Context, d time.Duration) (context.Context, context.CancelFunc)
	Wait(ctx context.Context, d time.Duration) bool
}

type realFinalityClock struct{}

func (realFinalityClock) Now() time.Time { return time.Now().UTC() }

func (realFinalityClock) WithTimeout(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, d)
}

func (realFinalityClock) Wait(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type measureFinalityFlags struct {
	duration time.Duration
	interval time.Duration
	csvPath  string
	minTerm  time.Duration
}

func parseMeasureFinalityArgs(args []string) (measureFinalityFlags, error) {
	var parsed measureFinalityFlags
	fs := flag.NewFlagSet("measure-finality", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.DurationVar(&parsed.duration, "duration", 0, "total measurement duration")
	fs.DurationVar(&parsed.interval, "interval", defaultSampleInterval, "sampling interval")
	fs.StringVar(&parsed.csvPath, "csv", "", "optional per-sample CSV output path")
	fs.DurationVar(&parsed.minTerm, "min-term", defaultMarketMinTerm, "market minTerm upper bound")
	if err := fs.Parse(args); err != nil {
		return measureFinalityFlags{}, fmt.Errorf("parse --measure-finality flags: %w", err)
	}
	if fs.NArg() != 0 {
		return measureFinalityFlags{}, errors.New("unexpected positional argument for --measure-finality")
	}
	if parsed.duration <= 0 {
		return measureFinalityFlags{}, errors.New("--duration must be positive")
	}
	if parsed.interval <= 0 || parsed.interval > parsed.duration {
		return measureFinalityFlags{}, errors.New("--interval must be positive and at most --duration")
	}
	if parsed.minTerm < time.Hour || parsed.minTerm > 30*24*time.Hour || parsed.minTerm%time.Second != 0 {
		return measureFinalityFlags{}, errors.New("--min-term must be whole seconds from 1 hour to 30 days")
	}
	return parsed, nil
}

type finalityOptions struct {
	ChainID         uint64
	RPCEndpoint     string
	RPCTimeout      time.Duration
	Duration        time.Duration
	Interval        time.Duration
	PollInterval    time.Duration
	QuoteTTL        time.Duration
	SignatureTTL    time.Duration
	ExecutionBudget time.Duration
	MinTerm         time.Duration
	CSVPath         string
}

type finalityMetricSummary struct {
	Count         uint64   `json:"count"`
	Failures      uint64   `json:"failures"`
	NegativeCount uint64   `json:"negative_count"`
	P50           *float64 `json:"p50"`
	P95           *float64 `json:"p95"`
	P99           *float64 `json:"p99"`
	Max           *float64 `json:"max"`
}

type finalitySummary struct {
	ChainID                          uint64                `json:"chain_id"`
	Completed                        bool                  `json:"completed"`
	StartedAt                        time.Time             `json:"started_at"`
	EndedAt                          time.Time             `json:"ended_at"`
	DurationSeconds                  float64               `json:"duration_seconds"`
	IntervalSeconds                  float64               `json:"interval_seconds"`
	PollIntervalSeconds              float64               `json:"poll_interval_seconds"`
	RPCTimeoutSeconds                float64               `json:"rpc_timeout_seconds"`
	QuoteTTLSeconds                  float64               `json:"quote_ttl_seconds"`
	SignatureTTLSeconds              float64               `json:"signature_ttl_seconds"`
	ExecutionBudgetSeconds           uint64                `json:"execution_budget_seconds"`
	SamplesAttempted                 uint64                `json:"samples_attempted"`
	SamplesSucceeded                 uint64                `json:"samples_succeeded"`
	RPCErrors                        uint64                `json:"rpc_errors"`
	Anomalies                        uint64                `json:"anomalies"`
	Gaps                             uint64                `json:"gaps"`
	DroppedTrackedBlocks             uint64                `json:"dropped_tracked_blocks"`
	UnfinalizedTrackedBlocks         uint64                `json:"unfinalized_tracked_blocks"`
	TimestampLagSeconds              finalityMetricSummary `json:"timestamp_lag_seconds"`
	TimeToFinalitySeconds            finalityMetricSummary `json:"time_to_finality_seconds"`
	FundingAgeSeconds                finalityMetricSummary `json:"funding_age_seconds"`
	HeadStalenessSeconds             finalityMetricSummary `json:"head_staleness_seconds"`
	RecommendedRequestTimeoutSeconds *uint64               `json:"recommended_request_timeout_seconds"`
	RecommendedP99TimeoutSeconds     *uint64               `json:"recommended_p99_request_timeout_seconds"`
	MinTermSeconds                   uint64                `json:"min_term_seconds"`
	UnfinishedWaitLowerBoundSeconds  float64               `json:"unfinished_wait_lower_bound_seconds"`
	WindowWithinContractBounds       bool                  `json:"window_within_contract_bounds"`
	WindowValid                      bool                  `json:"window_valid"`
	WindowError                      string                `json:"window_error,omitempty"`
}

type trackedBlock struct {
	hash          common.Hash
	inclusionTime time.Time
}

type finalityCSVWriter struct {
	file   *os.File
	writer *csv.Writer
}

func openFinalityCSV(path string) (*finalityCSVWriter, error) {
	if path == "" {
		return nil, nil
	}
	dir := filepath.Dir(path)
	// #nosec G301,G703 -- The operator supplies the local CSV path via --csv.
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create finality CSV directory: %w", err)
	}
	// #nosec G304,G703 -- The operator supplies the local CSV path via --csv.
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open finality CSV: %w", err)
	}
	w := csv.NewWriter(file)
	header := []string{
		"sampled_at",
		"status",
		"latest_block",
		"latest_time",
		"finalized_block",
		"finalized_time",
		"block_gap",
		"timestamp_lag_seconds",
		"head_staleness_seconds",
		"resolved_blocks",
		"resolved_ttf_max_seconds",
		"gap_detected",
		"error",
		"latest_hash",
		"finalized_hash",
	}
	if err := w.Write(header); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("write finality CSV header: %w", err)
	}
	w.Flush()
	if err := w.Error(); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("flush finality CSV header: %w", err)
	}
	return &finalityCSVWriter{file: file, writer: w}, nil
}

func (c *finalityCSVWriter) writeRow(row []string) error {
	if c == nil {
		return nil
	}
	if err := c.writer.Write(row); err != nil {
		return fmt.Errorf("write finality CSV row: %w", err)
	}
	c.writer.Flush()
	if err := c.writer.Error(); err != nil {
		return fmt.Errorf("flush finality CSV row: %w", err)
	}
	return nil
}

func (c *finalityCSVWriter) close() error {
	if c == nil {
		return nil
	}
	c.writer.Flush()
	flushErr := c.writer.Error()
	closeErr := c.file.Close()
	if flushErr != nil {
		return fmt.Errorf("flush finality CSV: %w", flushErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close finality CSV: %w", closeErr)
	}
	return nil
}

func sampleFinality(ctx context.Context, reader finalityHeaderReader, opts finalityOptions, clock finalityClock,
	logger *slog.Logger,
) (finalitySummary, bool, error) {
	if clock == nil {
		clock = realFinalityClock{}
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	if opts.Duration <= 0 || opts.Interval <= 0 || opts.RPCTimeout <= 0 {
		return finalitySummary{}, false, errors.New("duration, interval, and rpc_timeout must be positive")
	}

	// Verify chain identity under its own timeout before creating CSV files or sampling.
	chainCtx, cancelChain := clock.WithTimeout(ctx, opts.RPCTimeout)
	remoteID, err := reader.ChainID(chainCtx)
	cancelChain()
	if err != nil {
		return finalitySummary{}, false, redactRPCError(opts.RPCEndpoint, fmt.Errorf("read RPC chain ID: %w", err))
	}
	expectedID := new(big.Int).SetUint64(opts.ChainID)
	if remoteID == nil || remoteID.Cmp(expectedID) != 0 {
		return finalitySummary{}, false, fmt.Errorf("configured chain ID %d differs from RPC chain ID %v", opts.ChainID, remoteID)
	}

	csvOut, err := openFinalityCSV(opts.CSVPath)
	if err != nil {
		return finalitySummary{}, false, err
	}

	startedAt := clock.Now().UTC()
	endAt := startedAt.Add(opts.Duration)
	finalizedTag := big.NewInt(int64(rpc.FinalizedBlockNumber))

	var (
		samplesAttempted uint64
		samplesSucceeded uint64
		rpcErrors        uint64
		anomalies        uint64
		gaps             uint64
		droppedTracked   uint64
		lastSuccessAt    time.Time
		maxSeenBlock     uint64
		hasSeenBlock     bool
		lagSamples       []float64
		ttfSamples       []float64
		fundingAges      []float64
		fundingClock     time.Time
		stalenessSamples []float64
		staleHeadErr     error
		csvErr           error
	)
	tracked := make(map[uint64]trackedBlock)
	// At a gap or the end of sampling, these waits are right-censored.
	// Only the last good observation supplies evidence. Never count host sleep.
	var unfinishedWait float64
	recordUnfinished := func() {
		for _, entry := range tracked {
			unfinishedWait = max(unfinishedWait, fundingClock.Sub(entry.inclusionTime).Seconds())
		}
	}
	completed := false

	for ctx.Err() == nil {
		finCtx, cancelFin := clock.WithTimeout(ctx, opts.RPCTimeout)
		finalized, finErr := reader.HeaderByNumber(finCtx, finalizedTag)
		cancelFin()
		if finErr != nil && ctx.Err() != nil {
			break
		}

		var latest *types.Header
		var latErr error
		if finErr == nil {
			latCtx, cancelLat := clock.WithTimeout(ctx, opts.RPCTimeout)
			latest, latErr = reader.HeaderByNumber(latCtx, nil)
			cancelLat()
			if latErr != nil && ctx.Err() != nil {
				break
			}
		}

		sampleNow := clock.Now().UTC()
		samplesAttempted++

		rpcErr := finErr
		if rpcErr == nil {
			rpcErr = latErr
		}
		if rpcErr == nil && (finalized == nil || latest == nil ||
			finalized.Number == nil || latest.Number == nil ||
			!finalized.Number.IsUint64() || !latest.Number.IsUint64()) {
			rpcErr = errors.New("RPC returned an incomplete block header")
		}

		if rpcErr != nil {
			rpcErrors++
			safeErr := redactRPCString(opts.RPCEndpoint, rpcErr.Error())
			logger.Warn("finality sample RPC failed", "error", safeErr)
			if writeErr := csvOut.writeRow([]string{
				sampleNow.Format(time.RFC3339Nano), "rpc_error",
				"", "", "", "", "", "", "", "0", "", "false", safeErr, "", "",
			}); writeErr != nil {
				csvErr = writeErr
				break
			}
		} else if err := chain.CheckHeadPair(latest, finalized); err != nil {
			anomalies++
			logger.Warn("inconsistent RPC heads", "error", err,
				"latest_block", latest.Number.Uint64(), "latest_time", latest.Time,
				"finalized_block", finalized.Number.Uint64(), "finalized_time", finalized.Time)
			if writeErr := csvOut.writeRow([]string{
				sampleNow.Format(time.RFC3339Nano), "anomaly",
				strconv.FormatUint(latest.Number.Uint64(), 10), strconv.FormatUint(latest.Time, 10),
				strconv.FormatUint(finalized.Number.Uint64(), 10), strconv.FormatUint(finalized.Time, 10),
				"", "", "", "0", "", "false", err.Error(), latest.Hash().Hex(), finalized.Hash().Hex(),
			}); writeErr != nil {
				csvErr = writeErr
				break
			}
		} else {
			samplesSucceeded++
			gapDetected := false
			// Drop pre-gap unfinalized blocks so host sleep or an RPC outage cannot inflate max TTF.
			if !lastSuccessAt.IsZero() && sampleNow.Sub(lastSuccessAt) > 3*opts.Interval {
				gaps++
				gapDetected = true
				recordUnfinished()
				droppedTracked += uint64(len(tracked))
				clear(tracked)
			}
			lastSuccessAt = sampleNow

			latestNum := latest.Number.Uint64()
			finNum := finalized.Number.Uint64()
			lagSec := float64(latest.Time - finalized.Time)
			// Preserve the signed wall-clock metric. The keeper admits quotes
			// only when both the host and the chain have enough time left.
			fundingClock = chain.BlockTime(latest)
			if sampleNow.After(fundingClock) {
				fundingClock = sampleNow
			}
			stalenessSec := sampleNow.Sub(chain.BlockTime(latest)).Seconds()
			lagSamples = append(lagSamples, lagSec)
			stalenessSamples = append(stalenessSamples, stalenessSec)
			// Keep the timing evidence even if the keeper could not sign.
			// A later fresh block cannot erase an observed stall.
			if staleHeadErr == nil {
				_, staleHeadErr = chain.SigningTime(latest, sampleNow)
			}

			// A batch crossing a sampled height gives a timing proxy, not a
			// canonical log check. At an exact match we can detect displacement.
			before := len(ttfSamples)
			for num, entry := range tracked {
				if num > finNum {
					continue
				}
				delete(tracked, num)
				if num == finNum && entry.hash != finalized.Hash() {
					droppedTracked++
					continue
				}
				ttfSamples = append(ttfSamples, sampleNow.Sub(entry.inclusionTime).Seconds())
				fundingAges = append(fundingAges, fundingClock.Sub(entry.inclusionTime).Seconds())
			}
			if latestNum > finNum {
				tracked[latestNum] = trackedBlock{hash: latest.Hash(), inclusionTime: chain.BlockTime(latest)}
			} else if hasSeenBlock && latestNum > maxSeenBlock && latest.Hash() == finalized.Hash() {
				ttfSamples = append(ttfSamples, stalenessSec)
				fundingAges = append(fundingAges, max(0, stalenessSec))
			}
			if !hasSeenBlock || latestNum > maxSeenBlock {
				maxSeenBlock = latestNum
				hasSeenBlock = true
			}

			resolvedMaxStr := ""
			resolved := ttfSamples[before:]
			if len(resolved) > 0 {
				resolvedMaxStr = strconv.FormatFloat(slices.Max(resolved), 'f', 3, 64)
			}
			if writeErr := csvOut.writeRow([]string{
				sampleNow.Format(time.RFC3339Nano), "ok",
				strconv.FormatUint(latestNum, 10), strconv.FormatUint(latest.Time, 10),
				strconv.FormatUint(finNum, 10), strconv.FormatUint(finalized.Time, 10),
				strconv.FormatUint(latestNum-finNum, 10),
				strconv.FormatFloat(lagSec, 'f', 3, 64),
				strconv.FormatFloat(stalenessSec, 'f', 3, 64),
				strconv.Itoa(len(resolved)),
				resolvedMaxStr,
				strconv.FormatBool(gapDetected),
				"", latest.Hash().Hex(), finalized.Hash().Hex(),
			}); writeErr != nil {
				csvErr = writeErr
				break
			}
		}

		now := clock.Now().UTC()
		if !now.Before(endAt) {
			completed = true
			break
		}
		wait := min(opts.Interval, endAt.Sub(now))
		if !clock.Wait(ctx, wait) {
			break
		}
		if !clock.Now().UTC().Before(endAt) {
			completed = true
			break
		}
	}

	endedAt := clock.Now().UTC()
	failures := rpcErrors + anomalies
	ageSummary := summarizeMetric(fundingAges, failures)
	recordUnfinished()
	recMax, recP99, boundsErr := evaluateRecommendations(ageSummary, opts.ExecutionBudget, opts.MinTerm)
	winErr := boundsErr
	switch {
	case !completed:
		winErr = errors.New("incomplete finality measurement")
	case boundsErr != nil:
		// Keep the contract error even if the sample also ended in a stall.
	case staleHeadErr != nil:
		winErr = staleHeadErr
	case endedAt.Sub(lastSuccessAt) > 3*opts.Interval:
		winErr = errors.New("finality measurement ended in a sampling gap")
	case unfinishedWait > 0 && unfinishedWait+float64(ceilDurationSeconds(opts.ExecutionBudget)) >= float64(*recMax):
		winErr = fmt.Errorf("unfinished wait of at least %.3fs plus execution budget consumes the %ds window from completed waits", unfinishedWait, *recMax)
	}

	summary := finalitySummary{
		ChainID:                          opts.ChainID,
		Completed:                        completed,
		StartedAt:                        startedAt,
		EndedAt:                          endedAt,
		DurationSeconds:                  opts.Duration.Seconds(),
		IntervalSeconds:                  opts.Interval.Seconds(),
		PollIntervalSeconds:              opts.PollInterval.Seconds(),
		RPCTimeoutSeconds:                opts.RPCTimeout.Seconds(),
		QuoteTTLSeconds:                  opts.QuoteTTL.Seconds(),
		SignatureTTLSeconds:              opts.SignatureTTL.Seconds(),
		ExecutionBudgetSeconds:           nonnegativeUint64(ceilDurationSeconds(opts.ExecutionBudget)),
		SamplesAttempted:                 samplesAttempted,
		SamplesSucceeded:                 samplesSucceeded,
		RPCErrors:                        rpcErrors,
		Anomalies:                        anomalies,
		Gaps:                             gaps,
		DroppedTrackedBlocks:             droppedTracked,
		UnfinalizedTrackedBlocks:         uint64(len(tracked)),
		TimestampLagSeconds:              summarizeMetric(lagSamples, failures),
		TimeToFinalitySeconds:            summarizeMetric(ttfSamples, failures),
		FundingAgeSeconds:                ageSummary,
		HeadStalenessSeconds:             summarizeMetric(stalenessSamples, failures),
		RecommendedRequestTimeoutSeconds: recMax,
		RecommendedP99TimeoutSeconds:     recP99,
		MinTermSeconds:                   nonnegativeUint64(int64(opts.MinTerm / time.Second)),
		UnfinishedWaitLowerBoundSeconds:  unfinishedWait,
		WindowWithinContractBounds:       boundsErr == nil,
		WindowValid:                      winErr == nil,
	}
	if winErr != nil {
		summary.WindowError = winErr.Error()
	}

	if closeErr := csvOut.close(); closeErr != nil && csvErr == nil {
		csvErr = closeErr
	}
	if csvErr != nil {
		return summary, true, csvErr
	}
	if !completed {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return summary, true, fmt.Errorf("finality measurement interrupted: %w", ctxErr)
		}
		return summary, true, errors.New("finality measurement ended before full duration")
	}
	if winErr != nil {
		return summary, true, winErr
	}
	return summary, true, nil
}

func summarizeMetric(values []float64, failures uint64) finalityMetricSummary {
	summary := finalityMetricSummary{
		Count:    uint64(len(values)),
		Failures: failures,
	}
	if len(values) == 0 {
		return summary
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	for _, v := range sorted {
		if v < 0 {
			summary.NegativeCount++
		}
	}
	p50 := nearestRank(sorted, 50)
	p95 := nearestRank(sorted, 95)
	p99 := nearestRank(sorted, 99)
	maxVal := sorted[len(sorted)-1]
	summary.P50 = &p50
	summary.P95 = &p95
	summary.P99 = &p99
	summary.Max = &maxVal
	return summary
}

func nearestRank(sorted []float64, percentile int) float64 {
	n := len(sorted)
	idx := (percentile*n+99)/100 - 1
	idx = max(0, min(idx, n-1))
	return sorted[idx]
}

func nonnegativeUint64(v int64) uint64 {
	if v < 0 {
		return 0
	}
	return uint64(v)
}

func ceilDurationSeconds(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	secs := int64(d / time.Second)
	if d%time.Second != 0 {
		secs++
	}
	return secs
}

func roundUpToMinute(seconds int64) uint64 {
	if seconds <= 0 {
		return 0
	}
	u := uint64(seconds)
	return ((u + 59) / 60) * 60
}

func recommendTimeoutSeconds(ageSeconds float64, budget time.Duration) uint64 {
	// Fresh quotes need strictly more than the budget remaining. At an
	// exact minute boundary the previous estimate failed its own preflight.
	raw := int64(math.Floor(ageSeconds)) + 1 + ceilDurationSeconds(budget)
	return roundUpToMinute(raw)
}

func validateRecommendedWindow(window, minTerm time.Duration) error {
	if minTerm <= 0 {
		return errors.New("min_term must be positive")
	}
	if window < minMarketRequestTimeout {
		return fmt.Errorf("recommended request_timeout %s is below FloorMarket minimum %s", window, minMarketRequestTimeout)
	}
	if window > maxMarketRequestTimeout {
		return fmt.Errorf("recommended request_timeout %s exceeds FloorMarket maximum %s (requires spec review)", window, maxMarketRequestTimeout)
	}
	if window >= minTerm {
		return fmt.Errorf("recommended request_timeout %s must be strictly below min_term %s", window, minTerm)
	}
	return nil
}

func evaluateRecommendations(age finalityMetricSummary, budget, minTerm time.Duration) (*uint64, *uint64, error) {
	if age.Count == 0 || age.Max == nil || age.P99 == nil {
		return nil, nil, errors.New("no finalized tracked blocks to size request_timeout")
	}
	maxRec := recommendTimeoutSeconds(*age.Max, budget)
	p99Rec := recommendTimeoutSeconds(*age.P99, budget)
	if maxRec > math.MaxInt64/uint64(time.Second) {
		return &maxRec, &p99Rec, errors.New("recommended request_timeout overflows duration")
	}
	err := validateRecommendedWindow(time.Duration(maxRec)*time.Second, minTerm)
	return &maxRec, &p99Rec, err
}

func writeFinalitySummary(w io.Writer, summary finalitySummary) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(summary); err != nil {
		return fmt.Errorf("encode finality summary JSON: %w", err)
	}
	return nil
}
