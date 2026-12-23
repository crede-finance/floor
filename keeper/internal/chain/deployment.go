package chain

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/crede-finance/floor/keeper/internal/store"
)

const deploymentBucket = "deployment-anchors"

type deploymentAnchor struct {
	Block uint64
	Hash  common.Hash
}

func (c *Client) bindDeployment(ctx context.Context, head *types.Header) error {
	reported, err := read(ctx, c, c.marketBound, head, c.marketABI.PackDeploymentBlock(), c.marketABI.UnpackDeploymentBlock)
	if err != nil {
		// Earlier non-upgradeable Floor markets had no creation-height getter.
		if _, reverted := revertData(err); !reverted && !strings.Contains(err.Error(), "execution reverted") {
			return fmt.Errorf("read market creation height: %w", err)
		}
		reported = nil
	}
	anchor, err := c.creationAnchor(ctx, head.Number.Uint64(), reported)
	if err != nil {
		return err
	}
	c.anchor = anchor
	c.Scope = c.scopePrefix() + c.genesis.Hex() + "/" + c.anchor.Hash.Hex()
	c.Deployment = max(c.Deployment, c.anchor.Block)
	return nil
}

// Solidity block.number is only a hint. Bind the journal to the RPC block
// containing this market's constructor event and its successful receipt.
func (c *Client) creationAnchor(ctx context.Context, tip uint64, reported *big.Int) (deploymentAnchor, error) {
	if reported != nil && reported.IsUint64() && reported.Uint64() <= tip {
		anchor, found, err := c.creationAt(ctx, c.Market, reported.Uint64())
		if err != nil || found {
			return anchor, err
		}
		// An older keeper may already have written under the incorrect hash.
		// Never silently fork that database into a new purchase namespace.
		old := c.scopePrefix() + c.genesis.Hex() + "/" + anchor.Hash.Hex()
		if _, exists, err := store.Read[deploymentAnchor](ctx, c.store, deploymentBucket, old); err != nil {
			return deploymentAnchor{}, fmt.Errorf("check previous deployment identity: %w", err)
		} else if exists {
			return deploymentAnchor{}, fmt.Errorf("saved deployment %s has no creation receipt; reconcile before restarting", old)
		}
	}
	// The scan start often comes directly from a deployment receipt. Check
	// it before requiring historical state from an archive node.
	if c.Deployment != 0 && c.Deployment <= tip {
		anchor, found, err := c.creationAt(ctx, c.Market, c.Deployment)
		if err != nil || found {
			return anchor, err
		}
	}
	block, err := c.legacyCreationBlock(ctx, tip)
	if err != nil {
		return deploymentAnchor{}, err
	}
	anchor, found, err := c.creationAt(ctx, c.Market, block.Uint64())
	if err != nil {
		return deploymentAnchor{}, err
	}
	if !found {
		return deploymentAnchor{}, errors.New("cannot establish the market creation receipt")
	}
	return anchor, nil
}

func (c *Client) creationAt(ctx context.Context, market common.Address, block uint64) (deploymentAnchor, bool, error) {
	header, err := c.header(ctx, new(big.Int).SetUint64(block))
	if err != nil {
		return deploymentAnchor{}, false, fmt.Errorf("read market creation block: %w", err)
	}
	anchor := deploymentAnchor{Block: block, Hash: header.Hash()}
	// Ownable emits a transfer from address(0) only at construction.
	topic := crypto.Keccak256Hash([]byte("OwnershipTransferred(address,address)"))
	logs, err := c.filter(ctx, market, block, block, []common.Hash{topic}, []common.Hash{{}})
	if err != nil {
		return anchor, false, fmt.Errorf("find market creation event: %w", err)
	}
	if len(logs) == 0 {
		return anchor, false, nil
	}
	log := logs[0]
	if len(logs) != 1 || log.Removed || log.Address != market || log.BlockNumber != block || log.BlockHash != anchor.Hash ||
		len(log.Topics) != 3 || log.Topics[0] != topic || log.Topics[1] != (common.Hash{}) || log.Topics[2] == (common.Hash{}) {
		return anchor, false, errors.New("invalid or conflicting market creation event")
	}
	call, cancel := c.bounded(ctx)
	defer cancel()
	receipt, err := c.RPC.TransactionReceipt(call, log.TxHash)
	if err != nil {
		return anchor, false, fmt.Errorf("read market creation receipt: %w", err)
	}
	if receipt.Status != types.ReceiptStatusSuccessful || receipt.TxHash != log.TxHash ||
		receipt.BlockNumber == nil || receipt.BlockNumber.Cmp(header.Number) != 0 || receipt.BlockHash != anchor.Hash {
		return anchor, false, errors.New("market creation receipt disagrees with canonical block")
	}
	// A factory transaction may create the market internally.
	for _, entry := range receipt.Logs {
		if entry != nil && entry.Address == market && entry.Index == log.Index && slices.Equal(entry.Topics, log.Topics) {
			return anchor, true, nil
		}
	}
	return anchor, false, errors.New("market creation event missing from receipt")
}

func (c *Client) legacyCreationBlock(ctx context.Context, high uint64) (*big.Int, error) {
	var low uint64
	for low < high {
		mid := low + (high-low)/2
		call, cancel := c.bounded(ctx)
		code, err := c.RPC.CodeAt(call, c.Market, new(big.Int).SetUint64(mid))
		cancel()
		if err != nil {
			return nil, fmt.Errorf("read historical market code for creation anchor: %w", err)
		}
		if len(code) == 0 {
			low = mid + 1
		} else {
			high = mid
		}
	}
	return new(big.Int).SetUint64(low), nil
}

func (c *Client) scopePrefix() string { return fmt.Sprintf("%s/%s/", c.ChainID, c.Market) }

// VerifyDeployment checks that the running client still points to the same market creation.
func (c *Client) VerifyDeployment(ctx context.Context) error {
	header, err := c.header(ctx, new(big.Int).SetUint64(c.anchor.Block))
	if err != nil {
		return fmt.Errorf("verify market creation block: %w", err)
	}
	if header.Hash() != c.anchor.Hash {
		return errors.New("market creation block is no longer canonical; reconnect to identify the deployment")
	}
	return nil
}

// MigrateState adopts legacy records whose request origins still match this deployment.
func (c *Client) MigrateState(ctx context.Context) error {
	anchor, found, err := store.Read[deploymentAnchor](ctx, c.store, deploymentBucket, c.Scope)
	if err != nil {
		return fmt.Errorf("read persisted market creation anchor: %w", err)
	}
	if found {
		if anchor != c.anchor {
			return errors.New("persisted market creation anchor differs from the canonical deployment")
		}
		return nil
	}
	scopes, err := c.store.Scopes(ctx, c.scopePrefix())
	if err != nil {
		return fmt.Errorf("list keeper state namespaces: %w", err)
	}
	var legacy string
	for _, scope := range scopes {
		ok, err := c.verifyLegacyScope(ctx, scope)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if legacy != "" {
			return errors.New("multiple legacy namespaces match this deployment")
		}
		legacy = scope
	}
	if legacy != "" {
		if err := c.store.MigrateScope(ctx, legacy, c.Scope, true); err != nil {
			return fmt.Errorf("move verified legacy market state: %w", err)
		}
	}
	if err := c.store.Update(ctx, func(tx store.Tx) error { return tx.Put(deploymentBucket, c.Scope, c.anchor) }); err != nil {
		return fmt.Errorf("record market creation anchor: %w", err)
	}
	return nil
}

func (c *Client) verifyLegacyScope(ctx context.Context, scope string) (bool, error) {
	suffix := strings.TrimPrefix(scope, c.scopePrefix())
	if strings.Contains(suffix, "/") {
		return false, nil // Creation-anchored namespaces belong to their own deployment.
	}
	raw, err := hexutil.Decode(suffix)
	if err != nil || len(raw) != common.HashLength {
		return false, errors.New("invalid legacy keeper namespace")
	}
	if hash := common.BytesToHash(raw); hash != c.genesis {
		call, cancel := c.bounded(ctx)
		start, err := c.RPC.HeaderByHash(call, hash)
		cancel()
		if errors.Is(err, ethereum.NotFound) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("identify legacy scan start: %w", err)
		}
		current, err := c.header(ctx, start.Number)
		if err != nil {
			return false, err
		}
		if current.Hash() != hash {
			return false, nil
		}
	}

	events, err := requestOrigins(ctx, c.store, scope)
	if err != nil {
		return false, err
	}
	if len(events) == 0 {
		return false, nil // A cursor alone cannot identify an old deployment.
	}
	head, err := c.Head(ctx)
	if err != nil {
		return false, err
	}
	blocks := make(map[uint64]*types.Header)
	var matches int
	for _, event := range events {
		if event.BlockNumber < c.anchor.Block || event.BlockNumber > head.Number.Uint64() {
			continue
		}
		header, err := c.cachedHeader(ctx, blocks, event.BlockNumber)
		if err != nil {
			return false, err
		}
		if event.BlockHash == header.Hash() {
			matches++
		}
	}
	if matches == 0 {
		return false, nil
	}
	if matches != len(events) {
		return false, errors.New("legacy keeper state mixes canonical and noncanonical request origins")
	}
	return true, nil
}
