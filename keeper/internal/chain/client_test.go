package chain

import (
	"errors"
	"math/big"
	"path/filepath"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"

	"github.com/crede-finance/floor/keeper/internal/bindings"
	"github.com/crede-finance/floor/keeper/internal/store"
)

type headPairRPC struct {
	creation, latest, finalized *types.Header
	params                      hexutil.Bytes
}

func (r *headPairRPC) GetBlockByNumber(n rpc.BlockNumber, _ bool) *types.Header {
	switch n {
	case rpc.LatestBlockNumber:
		return r.latest
	case rpc.FinalizedBlockNumber:
		return r.finalized
	default:
		return r.creation
	}
}

func (r *headPairRPC) Call(map[string]any, rpc.BlockNumberOrHash) hexutil.Bytes { return r.params }

func (*headPairRPC) GetTransactionCount(common.Address, rpc.BlockNumberOrHash) hexutil.Uint64 {
	return 1
}

func TestConflictingHeadsDoNotAuthorizeOrPruneNonces(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	abi, err := bindings.FloorMarketMetaData.ParseABI()
	if err != nil {
		t.Fatal(err)
	}
	params, err := abi.Methods["params"].Outputs.Pack(bindings.IFloorMarketParams{
		RequestTimeout: 1200, BorrowCap: big.NewInt(100), PerLoanCap: big.NewInt(10),
	})
	if err != nil {
		t.Fatal(err)
	}
	creation := &types.Header{Number: big.NewInt(1), Difficulty: big.NewInt(1), Time: 100}
	latest := &types.Header{Number: big.NewInt(2), Difficulty: big.NewInt(1), Time: 101, ParentHash: creation.Hash()}
	backend := &headPairRPC{creation: creation, latest: latest, finalized: types.CopyHeader(latest), params: params}
	backend.finalized.Root = common.Hash{1}
	server := rpc.NewServer()
	defer server.Stop()
	if err := server.RegisterName("eth", backend); err != nil {
		t.Fatal(err)
	}
	c := &Client{RPC: ethclient.NewClient(rpc.DialInProc(server)), ChainID: big.NewInt(99801),
		Market: common.Address{1}, marketABI: bindings.NewFloorMarket(), timeout: time.Second,
		anchor: deploymentAnchor{Block: 1, Hash: creation.Hash()}, store: store.New(filepath.Join(t.TempDir(), "floor.bolt"))}
	defer c.RPC.Close()
	c.marketBound = c.marketABI.Instance(c.RPC, c.Market)
	c.Scope = c.scopePrefix() + c.genesis.Hex() + "/" + c.anchor.Hash.Hex()
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	sender := addressOf(key)
	bucket := archiveBucket(c.txSlot(sender))
	entry := pendingTransaction{Scope: c.Scope, Deployment: c.anchor}
	if err := c.store.Update(ctx, func(tx store.Tx) error { return tx.Put(bucket, nonceKey(0), entry) }); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.FinalityWindow(ctx); !errors.Is(err, ErrInconsistentHeads) {
		t.Errorf("finality preflight on conflicting blocks: %v", err)
	}
	if _, err := c.checkPredecessors(ctx, sender, 1, 1, latest); !errors.Is(err, ErrInconsistentHeads) {
		t.Errorf("successor check on conflicting blocks: %v", err)
	}
	if err := c.resume(ctx, key); !errors.Is(err, ErrInconsistentHeads) {
		t.Errorf("journal recovery on conflicting blocks: %v", err)
	}
	if _, found, err := store.Read[pendingTransaction](ctx, c.store, bucket, nonceKey(0)); err != nil || !found {
		t.Fatalf("journal lost before confirmation: found=%t err=%v", found, err)
	}
	// A successor from another fork has the expected height and timestamp.
	// Its parent is the only evidence that the two RPC views disagree.
	successor := &types.Header{Number: big.NewInt(3), Difficulty: big.NewInt(1), Time: latest.Time, ParentHash: latest.Hash()}
	backend.latest = successor
	if _, _, err := c.FinalityWindow(ctx); !errors.Is(err, ErrInconsistentHeads) {
		t.Errorf("preflight accepted conflicting parent: %v", err)
	}
	if _, err := c.checkPredecessors(ctx, sender, 1, 1, backend.latest); !errors.Is(err, ErrInconsistentHeads) {
		t.Errorf("successor accepted conflicting parent: %v", err)
	}
	if err := c.resume(ctx, key); !errors.Is(err, ErrInconsistentHeads) {
		t.Errorf("recovery accepted conflicting parent: %v", err)
	}
	if _, found, err := store.Read[pendingTransaction](ctx, c.store, bucket, nonceKey(0)); err != nil || !found {
		t.Fatalf("journal lost on parent mismatch: found=%t err=%v", found, err)
	}
	backend.latest = latest
	backend.finalized = types.CopyHeader(latest)
	backend.finalized.Time++
	if _, _, err := c.FinalityWindow(ctx); !errors.Is(err, ErrInconsistentHeads) {
		t.Fatalf("older latest timestamp at the same height: %v", err)
	}
	backend.finalized.Time = latest.Time
	if lag, window, err := c.FinalityWindow(ctx); err != nil || lag != 0 || window != 1200 {
		t.Fatalf("consistent heads: lag=%d window=%d err=%v", lag, window, err)
	}
	backend.latest = successor
	if err := c.resume(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Read[pendingTransaction](ctx, c.store, bucket, nonceKey(0)); err != nil || found {
		t.Fatalf("journal retained after confirmation: found=%t err=%v", found, err)
	}
}
