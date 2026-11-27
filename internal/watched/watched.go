package watched

import (
	"context"
	"strings"
	"sync"

	"whale/internal/config"
	"whale/internal/domain"
	"whale/internal/store"
)

type State struct {
	mu             sync.RWMutex
	walletsByChain map[string]map[string]struct{}
	tokensByChain  map[string]map[string]domain.Token
	wallets        []domain.Wallet
	db             *store.DB
}

func New(db *store.DB) *State {
	return &State{db: db}
}

func (s *State) Reload(ctx context.Context) error {
	wallets, err := s.db.ListWallets(ctx, "")
	if err != nil {
		return err
	}
	tokens, err := s.db.ListTokens(ctx, "")
	if err != nil {
		return err
	}
	walletsByChain := map[string]map[string]struct{}{}
	for _, w := range wallets {
		if walletsByChain[w.Chain] == nil {
			walletsByChain[w.Chain] = map[string]struct{}{}
		}
		walletsByChain[w.Chain][w.Address] = struct{}{}
	}
	tokensByChain := map[string]map[string]domain.Token{}
	for _, t := range tokens {
		if tokensByChain[t.Chain] == nil {
			tokensByChain[t.Chain] = map[string]domain.Token{}
		}
		tokensByChain[t.Chain][t.Address] = t
	}
	s.mu.Lock()
	s.wallets = wallets
	s.walletsByChain = walletsByChain
	s.tokensByChain = tokensByChain
	s.mu.Unlock()
	return nil
}

func (s *State) IsWatched(chain, address string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.walletsByChain[chain][address]
	return ok
}

func (s *State) WalletsOn(chain string) map[string]struct{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	src := s.walletsByChain[chain]
	out := make(map[string]struct{}, len(src))
	for a := range src {
		out[a] = struct{}{}
	}
	return out
}

func (s *State) ERC20Addresses(chain string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []string
	for addr := range s.tokensByChain[chain] {
		if addr != config.NativeAsset && strings.HasPrefix(addr, "0x") {
			out = append(out, addr)
		}
	}
	return out
}

func (s *State) SPLMints(chain string) map[string]struct{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]struct{}{}
	for addr := range s.tokensByChain[chain] {
		if addr != config.NativeAsset {
			out[addr] = struct{}{}
		}
	}
	return out
}
