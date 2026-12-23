package chain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

	"github.com/crede-finance/floor/keeper/internal/store"
)

func TestPrepareTransactionLeavesStoreUnlockedAndJournalsOneNonce(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	server := rpc.NewServer()
	defer server.Stop()
	backend := &preparationRPC{estimating: make(chan struct{}, 2), release: make(chan struct{}), sent: make(chan *types.Transaction, 2)}
	if err := server.RegisterName("eth", backend); err != nil {
		t.Fatal(err)
	}
	client := &Client{RPC: ethclient.NewClient(rpc.DialInProc(server)), ChainID: big.NewInt(31337),
		timeout: 3 * time.Second, store: store.New(filepath.Join(t.TempDir(), "floor.bolt"))}
	defer client.RPC.Close()
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 2)
	for i := range byte(2) {
		go func() { result <- client.send(ctx, key, common.Address{1}, []byte{i}) }()
	}
	for range 2 {
		select {
		case <-backend.estimating:
		case err := <-result:
			t.Fatalf("preparation finished before estimation: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	short, stop := context.WithTimeout(ctx, 500*time.Millisecond)
	defer stop()
	if err := client.store.Update(short, func(tx store.Tx) error { return tx.Put("venue", "purchase", 1) }); err != nil {
		t.Fatalf("RPC estimation blocked an unrelated store write: %v", err)
	}
	close(backend.release)
	var submitted, pending int
	for range 2 {
		switch err := <-result; {
		case err == nil:
			submitted++
		case errors.Is(err, ErrTxPending):
			pending++
		default:
			t.Fatal(err)
		}
	}
	if submitted != 1 || pending != 1 || len(backend.sent) != 1 {
		t.Fatalf("submitted=%d pending=%d broadcasts=%d", submitted, pending, len(backend.sent))
	}
	tx := <-backend.sent
	if tx.Nonce() != 0 || tx.Gas() != 24_012 {
		t.Fatalf("signed nonce=%d gas=%d", tx.Nonce(), tx.Gas())
	}
}

type preparationRPC struct {
	estimating chan struct{}
	release    chan struct{}
	sent       chan *types.Transaction
}

func (*preparationRPC) GetBlockByNumber(rpc.BlockNumber, bool) *types.Header {
	return &types.Header{Number: big.NewInt(1), Difficulty: new(big.Int), BaseFee: big.NewInt(100), GasLimit: 30_000_000}
}

func (*preparationRPC) GetCode(common.Address, rpc.BlockNumberOrHash) hexutil.Bytes {
	return []byte{1}
}

func (*preparationRPC) GetTransactionCount(common.Address, rpc.BlockNumberOrHash) hexutil.Uint64 {
	return 0
}

func (*preparationRPC) MaxPriorityFeePerGas() *hexutil.Big {
	return (*hexutil.Big)(new(big.Int))
}

func (r *preparationRPC) EstimateGas(ctx context.Context, _ json.RawMessage) (hexutil.Uint64, error) {
	r.estimating <- struct{}{}
	select {
	case <-r.release:
		return 20_010, nil
	case <-ctx.Done():
		return 0, fmt.Errorf("stop estimate: %w", ctx.Err())
	}
}

func (r *preparationRPC) SendRawTransaction(raw hexutil.Bytes) (common.Hash, error) {
	var tx types.Transaction
	if err := tx.UnmarshalBinary(raw); err != nil {
		return common.Hash{}, fmt.Errorf("decode transaction: %w", err)
	}
	r.sent <- &tx
	return tx.Hash(), nil
}

type cancellationRPC struct {
	sender common.Address
}

func (r cancellationRPC) EstimateGas(msg struct {
	From  common.Address
	To    common.Address
	Value *hexutil.Big
	Input hexutil.Bytes
}, block rpc.BlockNumber) (hexutil.Uint64, error) {
	if block != 7 || msg.From != r.sender || msg.To != r.sender || msg.Value == nil || msg.Value.ToInt().Sign() != 0 || len(msg.Input) != 0 {
		return 0, errors.New("expected a zero-value self-transfer at the pinned block")
	}
	return 27_500, nil
}
func (cancellationRPC) MaxPriorityFeePerGas() *hexutil.Big { return (*hexutil.Big)(big.NewInt(1)) }

func TestCancellationEstimatesGasForReplacementAndReplay(t *testing.T) {
	t.Parallel()
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	sender := addressOf(key)
	server := rpc.NewServer()
	defer server.Stop()
	if err := server.RegisterName("eth", cancellationRPC{sender}); err != nil {
		t.Fatal(err)
	}
	c := &Client{RPC: ethclient.NewClient(rpc.DialInProc(server)), ChainID: big.NewInt(31337), timeout: time.Second}
	defer c.RPC.Close()
	head := &types.Header{Number: big.NewInt(7), BaseFee: big.NewInt(100), GasLimit: 30_000_000}
	to := common.Address{1}
	action := types.NewTx(&types.DynamicFeeTx{ChainID: c.ChainID, To: &to, Data: []byte{1}, Nonce: 4, Gas: 80_000, GasTipCap: big.NewInt(2), GasFeeCap: big.NewInt(200)})
	replace := func(balance int64) (*types.Transaction, error) {
		return c.replace(t.Context(), head, key, action, feesOf(action), big.NewInt(balance), nil, false, 0)
	}
	signed, err := replace(10_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if !isCancellation(signed, sender) || signed.Nonce() != action.Nonce() || signed.Gas() != 33_000 {
		t.Fatalf("replacement nonce=%d, gas=%d", signed.Nonce(), signed.Gas())
	}
	if _, err := replace(3_299_999); err == nil {
		t.Fatal("balance cannot cover the buffered gas at the base fee")
	}
	legacy := types.NewTx(&types.LegacyTx{To: &sender, Gas: 21_000})
	if gas, err := c.replayGas(t.Context(), head, sender, legacy); err != nil || gas != 27_500 {
		t.Fatalf("estimated %d gas for old cancellation: %v", gas, err)
	}
}
