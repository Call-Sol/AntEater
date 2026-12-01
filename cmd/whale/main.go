package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"whale/internal/api"
	"whale/internal/applog"
	"whale/internal/config"
	"whale/internal/confirm"
	"whale/internal/evm"
	"whale/internal/solana"
	"whale/internal/store"
	"whale/internal/watched"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		applog.Error("config", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		applog.Error("db.open", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		applog.Error("db.migrate", "error", err)
		os.Exit(1)
	}

	state := watched.New(db)
	if err := state.Reload(ctx); err != nil {
		applog.Error("watched.reload", "error", err)
		os.Exit(1)
	}

	srv := api.New(cfg, db, state)
	srv.StartWorkers(ctx)

	httpSrv := &http.Server{
		Addr:              ":" + strconv.Itoa(cfg.Port),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		applog.Info("http.listen", "port", cfg.Port)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			applog.Error("http", "error", err)
			stop()
		}
	}()

	poll := time.Duration(cfg.PollIntervalMs) * time.Millisecond
	enabled := cfg.Enabled()
	if len(enabled) == 0 {
		applog.Warn("no.rpc.configured", "hint", "Set ETHEREUM_RPC_URL, BASE_RPC_URL, and/or SOLANA_RPC_URL. HTTP API is still up.")
	}
	var wg sync.WaitGroup
	track := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}
	for _, chain := range enabled {
		ch := chain
		switch ch.Family {
		case config.FamilyEVM:
			applog.Info("evm.follower.start", "chain", ch.ID)
			track(func() { evm.RunFollower(ctx, ch, db, state, poll) })
		case config.FamilySolana:
			applog.Info("solana.adapter.start", "chain", ch.ID)
			track(func() { solana.RunAdapter(ctx, ch, db, state, cfg.LookbackSignatures, cfg.PollIntervalMs) })
		}
	}
	track(func() { confirm.Run(ctx, cfg, db, poll) })
	track(func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := state.Reload(ctx); err != nil && ctx.Err() == nil {
					applog.Error("watched.reload", "error", err)
				}
			}
		}
	})

	ids := make([]string, 0, len(enabled))
	for _, c := range enabled {
		ids = append(ids, c.ID)
	}
	applog.Info("whale.started", "chains", ids, "creditOn", cfg.CreditOn, "note", "Internal (contract-sent) native EVM transfers are not indexed in v1.")

	<-ctx.Done()
	applog.Info("whale.stop")
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdown)
	srv.Wait()
	wg.Wait()
}
