package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"whale/internal/applog"

	"whale/internal/config"
	"whale/internal/domain"
	"whale/internal/evm"
	"whale/internal/solana"
	"whale/internal/store"
	"whale/internal/watched"
)

type Server struct {
	cfg     *config.Config
	db      *store.DB
	watched *watched.State
	queue   *backfillQueue
	once    sync.Once
	workers sync.WaitGroup
}

type backfillJob struct {
	chain   string
	address string
}

func New(cfg *config.Config, db *store.DB, state *watched.State) *Server {
	return &Server{cfg: cfg, db: db, watched: state, queue: newBackfillQueue()}
}

func (s *Server) StartWorkers(ctx context.Context) {
	s.once.Do(func() {
		s.workers.Add(1)
		go func() {
			defer s.workers.Done()
			s.backfillLoop(ctx)
		}()
	})
}

// Wait blocks until the backfill worker started by StartWorkers returns.
func (s *Server) Wait() {
	s.workers.Wait()
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		s.health(w, r)
	})
	mux.HandleFunc("/wallets", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			s.listWallets(w, r)
		case http.MethodPost:
			s.addWallet(w, r)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/wallets/", s.walletByPath)
	mux.HandleFunc("/tokens", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			s.listTokens(w, r)
		case http.MethodPost:
			s.addToken(w, r)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/deposits", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		s.listDeposits(w, r)
	})
	mux.HandleFunc("/backfills", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		s.listBackfills(w, r)
	})
	mux.HandleFunc("/webhooks/helius", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		s.helius(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requiresAPIToken(r.URL.Path) && !secretAuthorized(r.Header.Get("Authorization"), s.cfg.APIToken) {
			writeErr(w, fmt.Errorf("unauthorized"), http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func requiresAPIToken(path string) bool {
	return path != "/health" && path != "/webhooks/helius"
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.db.Ping(r.Context()); err != nil {
		writeErr(w, err, 500)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) listWallets(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.ListWallets(r.Context(), r.URL.Query().Get("chain"))
	if err != nil {
		writeErr(w, err, 500)
		return
	}
	if rows == nil {
		rows = []domain.Wallet{}
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s *Server) addWallet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Chain   string  `json:"chain"`
		Address string  `json:"address"`
		Label   *string `json:"label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Chain == "" || body.Address == "" {
		writeErr(w, fmt.Errorf("chain and address are required"), 400)
		return
	}
	ch, err := s.cfg.Chain(body.Chain)
	if err != nil {
		writeErr(w, err, 400)
		return
	}
	addr := config.NormalizeAddress(ch.Family, body.Address)
	wallet, created, err := s.db.InsertWallet(r.Context(), body.Chain, addr, body.Label)
	if err != nil {
		writeErr(w, err, 500)
		return
	}
	_ = s.watched.Reload(r.Context())
	if created {
		s.enqueue(body.Chain, wallet.Address)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"wallet": wallet, "created": created})
}

func (s *Server) walletByPath(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/wallets/")
	parts := strings.SplitN(rest, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		writeErr(w, fmt.Errorf("chain and address are required"), 400)
		return
	}
	s.removeWallet(w, r, parts[0], parts[1])
}

func (s *Server) removeWallet(w http.ResponseWriter, r *http.Request, chain, address string) {
	ch, err := s.cfg.Chain(chain)
	if err != nil {
		writeErr(w, err, 400)
		return
	}
	addr := config.NormalizeAddress(ch.Family, address)
	ok, err := s.db.DeleteWallet(r.Context(), chain, addr)
	if err != nil {
		writeErr(w, err, 500)
		return
	}
	_ = s.watched.Reload(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"deleted": ok})
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.ListTokens(r.Context(), r.URL.Query().Get("chain"))
	if err != nil {
		writeErr(w, err, 500)
		return
	}
	if rows == nil {
		rows = []domain.Token{}
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s *Server) addToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Chain    string `json:"chain"`
		Address  string `json:"address"`
		Symbol   string `json:"symbol"`
		Decimals int    `json:"decimals"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Chain == "" || body.Address == "" || body.Symbol == "" {
		writeErr(w, fmt.Errorf("chain, address, symbol, and decimals are required"), 400)
		return
	}
	if _, err := s.cfg.Chain(body.Chain); err != nil {
		writeErr(w, err, 400)
		return
	}
	tok, err := s.db.UpsertToken(r.Context(), domain.Token{Chain: body.Chain, Address: body.Address, Symbol: body.Symbol, Decimals: body.Decimals})
	if err != nil {
		writeErr(w, err, 500)
		return
	}
	_ = s.watched.Reload(r.Context())
	writeJSON(w, http.StatusCreated, tok)
}

func (s *Server) listDeposits(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var status *domain.Status
	if raw := q.Get("status"); raw != "" {
		st := domain.Status(raw)
		switch st {
		case domain.StatusSeen, domain.StatusConfirmed, domain.StatusFinalized, domain.StatusReorged:
			status = &st
		default:
			writeErr(w, fmt.Errorf("invalid status"), 400)
			return
		}
	}
	chain := q.Get("chain")
	addr := q.Get("address")
	if chain != "" && addr != "" {
		if ch, err := s.cfg.Chain(chain); err == nil {
			addr = config.NormalizeAddress(ch.Family, addr)
		}
	}
	limit := 100
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	rows, err := s.db.ListDeposits(r.Context(), chain, addr, status, limit)
	if err != nil {
		writeErr(w, err, 500)
		return
	}
	if rows == nil {
		rows = []domain.DepositRow{}
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s *Server) listBackfills(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.ListBackfillJobs(r.Context(), 50)
	if err != nil {
		writeErr(w, err, 500)
		return
	}
	if rows == nil {
		rows = []domain.BackfillJob{}
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s *Server) helius(w http.ResponseWriter, r *http.Request) {
	if !secretAuthorized(r.Header.Get("Authorization"), s.cfg.HeliusWebhookSecret) {
		writeErr(w, fmt.Errorf("unauthorized"), http.StatusUnauthorized)
		return
	}
	var raw json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		writeErr(w, err, 400)
		return
	}
	sigs := solana.HeliusSignatures(raw)
	if len(sigs) == 0 {
		writeErr(w, fmt.Errorf("signature is required"), 400)
		return
	}
	ch, err := s.cfg.Chain("solana")
	if err != nil || ch.RPCURL == "" {
		writeErr(w, fmt.Errorf("SOLANA_RPC_URL is not set"), http.StatusServiceUnavailable)
		return
	}
	deposits, err := solana.DepositsForSignatures(r.Context(), solana.NewClient(ch.RPCURL), "solana", sigs, s.watched.WalletsOn("solana"), s.watched.SPLMints("solana"))
	if err != nil {
		writeErr(w, err, http.StatusBadGateway)
		return
	}
	n, err := s.db.Ingest(r.Context(), deposits)
	if err != nil {
		writeErr(w, err, 500)
		return
	}
	applog.Info("solana.helius.ingest", "found", len(deposits), "inserted", n)
	writeJSON(w, http.StatusOK, map[string]any{"inserted": n})
}

func secretAuthorized(header, secret string) bool {
	if secret == "" || header == "" {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(header), []byte(secret)) == 1 {
		return true
	}
	const prefix = "Bearer "
	if strings.HasPrefix(header, prefix) && subtle.ConstantTimeCompare([]byte(header[len(prefix):]), []byte(secret)) == 1 {
		return true
	}
	return false
}

func (s *Server) enqueue(chain, address string) {
	s.queue.push(backfillJob{chain: chain, address: address})
}

func (s *Server) backfillLoop(ctx context.Context) {
	for {
		if job, ok := s.queue.pop(); ok {
			if err := s.runBackfill(ctx, job.chain, job.address); err != nil {
				applog.Error("backfill.queue.error", "chain", job.chain, "address", job.address, "error", err)
			}
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-s.queue.wake:
		}
	}
}

func (s *Server) runBackfill(ctx context.Context, chainID, address string) error {
	ch, err := s.cfg.Chain(chainID)
	if err != nil {
		return err
	}
	if ch.Family == config.FamilyEVM {
		if ch.RPCURL == "" {
			applog.Warn("backfill.skipped", "chain", chainID, "reason", "no rpc")
			return nil
		}
		return evm.BackfillWallet(ctx, ch, s.db, s.watched, address, s.cfg.LookbackBlocks)
	}
	return solana.BackfillWallet(ctx, ch, s.db, s.watched, address, s.cfg.LookbackSignatures)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error, status int) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
