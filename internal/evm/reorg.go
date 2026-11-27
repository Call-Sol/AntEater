package evm

import (
	"context"
	"fmt"
	"strings"
)

const maxReorgDepth = 64

type blockHeader struct {
	Number     uint64
	Hash       string
	ParentHash string
}

type headerSource interface {
	HeaderByNumber(ctx context.Context, number uint64) (blockHeader, error)
	HeaderByHash(ctx context.Context, hash string) (blockHeader, bool, error)
}

func (c *Client) HeaderByNumber(ctx context.Context, number uint64) (blockHeader, error) {
	block, err := c.GetBlock(ctx, number, false)
	if err != nil {
		return blockHeader{}, err
	}
	return blockHeader{Number: block.Number, Hash: block.Hash, ParentHash: block.ParentHash}, nil
}

func (c *Client) HeaderByHash(ctx context.Context, hash string) (blockHeader, bool, error) {
	block, err := c.GetBlockByHash(ctx, hash)
	if err != nil || block == nil {
		return blockHeader{}, false, err
	}
	return blockHeader{Number: block.Number, Hash: block.Hash, ParentHash: block.ParentHash}, true, nil
}

// commonAncestor walks the orphaned chain until it finds the highest block that is still canonical.
// A missing header is returned as an error so the cursor stays put. If the node has already pruned
// the orphan, it rewinds along the canonical chain up to maxReorgDepth so those blocks are replayed.
func commonAncestor(ctx context.Context, src headerSource, number uint64, hash string) (blockHeader, error) {
	for depth := 0; depth <= maxReorgDepth; depth++ {
		canon, err := src.HeaderByNumber(ctx, number)
		if err != nil {
			return blockHeader{}, err
		}
		if strings.EqualFold(canon.Hash, hash) {
			return canon, nil
		}
		orphan, ok, err := src.HeaderByHash(ctx, hash)
		if err != nil {
			return blockHeader{}, err
		}
		if !ok || orphan.ParentHash == "" {
			return canonicalRewind(ctx, src, canon, maxReorgDepth-depth)
		}
		if number == 0 {
			return blockHeader{}, fmt.Errorf("reorg reached genesis without a common ancestor")
		}
		number--
		hash = orphan.ParentHash
	}
	return blockHeader{}, fmt.Errorf("reorg deeper than %d blocks", maxReorgDepth)
}

func canonicalRewind(ctx context.Context, src headerSource, from blockHeader, steps int) (blockHeader, error) {
	cur := from
	for i := 0; i < steps && cur.Number > 0; i++ {
		parent, err := src.HeaderByNumber(ctx, cur.Number-1)
		if err != nil {
			return blockHeader{}, err
		}
		cur = parent
	}
	return cur, nil
}
