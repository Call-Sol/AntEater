package api

import (
	"context"
	"fmt"
	"testing"
	"time"

	"whale/internal/config"
)

func TestBackfillQueueRetainsOverflow(t *testing.T) {
	s := New(&config.Config{
		Chains: map[string]config.Chain{
			"ethereum": {ID: "ethereum", Family: config.FamilyEVM},
		},
	}, nil, nil)
	const n = 80
	for i := 0; i < n; i++ {
		s.enqueue("ethereum", fmt.Sprintf("0x%02x", i))
	}
	if got := s.queue.len(); got != n {
		t.Fatalf("queued %d, want %d", got, n)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.StartWorkers(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for s.queue.len() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("still queued %d", s.queue.len())
		}
		time.Sleep(5 * time.Millisecond)
	}
}
