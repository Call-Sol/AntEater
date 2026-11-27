package evm

import (
	"context"
	"fmt"
	"testing"
)

type memHeaders struct {
	canon  map[uint64]blockHeader
	byHash map[string]blockHeader
	failAt *uint64
}

func (m memHeaders) HeaderByNumber(_ context.Context, number uint64) (blockHeader, error) {
	if m.failAt != nil && *m.failAt == number {
		return blockHeader{}, fmt.Errorf("rpc unavailable")
	}
	h, ok := m.canon[number]
	if !ok {
		return blockHeader{}, fmt.Errorf("block %d not available", number)
	}
	return h, nil
}

func (m memHeaders) HeaderByHash(_ context.Context, hash string) (blockHeader, bool, error) {
	h, ok := m.byHash[hash]
	return h, ok, nil
}

func header(number uint64, hash, parent string) blockHeader {
	return blockHeader{Number: number, Hash: hash, ParentHash: parent}
}

func TestCommonAncestorDeepReorg(t *testing.T) {
	// Old chain 98a-99b-100c, new chain 98a-99b2-100c2.
	src := memHeaders{
		canon: map[uint64]blockHeader{
			98:  header(98, "a", "z"),
			99:  header(99, "b2", "a"),
			100: header(100, "c2", "b2"),
		},
		byHash: map[string]blockHeader{
			"c": header(100, "c", "b"),
			"b": header(99, "b", "a"),
			"a": header(98, "a", "z"),
		},
	}
	got, err := commonAncestor(context.Background(), src, 100, "c")
	if err != nil {
		t.Fatal(err)
	}
	if got.Number != 98 || got.Hash != "a" {
		t.Fatalf("ancestor = %+v", got)
	}
}

func TestCommonAncestorOneBlockReorg(t *testing.T) {
	src := memHeaders{
		canon: map[uint64]blockHeader{
			99:  header(99, "b", "a"),
			100: header(100, "c2", "b"),
		},
		byHash: map[string]blockHeader{
			"c": header(100, "c", "b"),
			"b": header(99, "b", "a"),
		},
	}
	got, err := commonAncestor(context.Background(), src, 100, "c")
	if err != nil {
		t.Fatal(err)
	}
	if got.Number != 99 || got.Hash != "b" {
		t.Fatalf("ancestor = %+v", got)
	}
}

func TestCommonAncestorRPCErrorDoesNotGuess(t *testing.T) {
	fail := uint64(99)
	src := memHeaders{
		canon: map[uint64]blockHeader{
			100: header(100, "c2", "b"),
		},
		byHash: map[string]blockHeader{
			"c": header(100, "c", "b"),
		},
		failAt: &fail,
	}
	if _, err := commonAncestor(context.Background(), src, 100, "c"); err == nil {
		t.Fatal("expected rpc error")
	}
}

func TestCommonAncestorPrunedOrphanRewindsCanonicalWindow(t *testing.T) {
	canon := map[uint64]blockHeader{}
	var parent string
	for n := uint64(0); n <= 100; n++ {
		hash := fmt.Sprintf("h%d", n)
		canon[n] = header(n, hash, parent)
		parent = hash
	}
	src := memHeaders{canon: canon, byHash: map[string]blockHeader{}}
	got, err := commonAncestor(context.Background(), src, 100, "orphaned")
	if err != nil {
		t.Fatal(err)
	}
	if got.Number != 100-maxReorgDepth {
		t.Fatalf("rewind number = %d", got.Number)
	}
}
