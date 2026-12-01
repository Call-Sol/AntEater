package store

import (
	"context"
	_ "embed"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"whale/internal/config"
	"whale/internal/domain"
)

//go:embed schema.sql
var schemaSQL string

type DB struct {
	Pool *pgxpool.Pool
}

func Open(ctx context.Context, databaseURL string) (*DB, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &DB{Pool: pool}, nil
}

func (db *DB) Close() { db.Pool.Close() }

func (db *DB) Migrate(ctx context.Context) error {
	_, err := db.Pool.Exec(ctx, schemaSQL)
	return err
}

func (db *DB) Ping(ctx context.Context) error {
	return db.Pool.Ping(ctx)
}

func (db *DB) ListWallets(ctx context.Context, chain string) ([]domain.Wallet, error) {
	q := `SELECT id, chain, address, label, backfill_cursor FROM wallets ORDER BY chain, created_at`
	args := []any{}
	if chain != "" {
		q = `SELECT id, chain, address, label, backfill_cursor FROM wallets WHERE chain = $1 ORDER BY created_at`
		args = append(args, chain)
	}
	rows, err := db.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanWallets(rows)
}

func (db *DB) GetWallet(ctx context.Context, chain, address string) (*domain.Wallet, error) {
	row := db.Pool.QueryRow(ctx,
		`SELECT id, chain, address, label, backfill_cursor FROM wallets WHERE chain = $1 AND address = $2`,
		chain, address)
	w, err := scanWallet(row)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	return w, err
}

func (db *DB) InsertWallet(ctx context.Context, chain, address string, label *string) (domain.Wallet, bool, error) {
	existing, err := db.GetWallet(ctx, chain, address)
	if err != nil {
		return domain.Wallet{}, false, err
	}
	if existing != nil {
		return *existing, false, nil
	}
	id := uuid.NewString()
	_, err = db.Pool.Exec(ctx,
		`INSERT INTO wallets (id, chain, address, label) VALUES ($1, $2, $3, $4) ON CONFLICT (chain, address) DO NOTHING`,
		id, chain, address, label)
	if err != nil {
		return domain.Wallet{}, false, err
	}
	w, err := db.GetWallet(ctx, chain, address)
	if err != nil || w == nil {
		return domain.Wallet{}, false, err
	}
	return *w, w.ID == id, nil
}

func (db *DB) DeleteWallet(ctx context.Context, chain, address string) (bool, error) {
	tag, err := db.Pool.Exec(ctx, `DELETE FROM wallets WHERE chain = $1 AND address = $2`, chain, address)
	return tag.RowsAffected() > 0, err
}

func (db *DB) SetWalletCursor(ctx context.Context, chain, address, cursor string) error {
	_, err := db.Pool.Exec(ctx,
		`UPDATE wallets SET backfill_cursor = $3 WHERE chain = $1 AND address = $2`,
		chain, address, cursor)
	return err
}

func (db *DB) ListTokens(ctx context.Context, chain string) ([]domain.Token, error) {
	q := `SELECT chain, address, symbol, decimals FROM tokens ORDER BY chain, symbol`
	args := []any{}
	if chain != "" {
		q = `SELECT chain, address, symbol, decimals FROM tokens WHERE chain = $1 ORDER BY symbol`
		args = append(args, chain)
	}
	rows, err := db.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Token
	for rows.Next() {
		var t domain.Token
		if err := rows.Scan(&t.Chain, &t.Address, &t.Symbol, &t.Decimals); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (db *DB) UpsertToken(ctx context.Context, t domain.Token) (domain.Token, error) {
	addr := t.Address
	if addr != config.NativeAsset {
		ch, err := chainFamily(t.Chain)
		if err == nil {
			addr = config.NormalizeAddress(ch, addr)
		}
	}
	_, err := db.Pool.Exec(ctx, `INSERT INTO tokens (chain, address, symbol, decimals)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (chain, address) DO UPDATE SET symbol = EXCLUDED.symbol, decimals = EXCLUDED.decimals`,
		t.Chain, addr, t.Symbol, t.Decimals)
	t.Address = addr
	return t, err
}

func (db *DB) UpsertDeposit(ctx context.Context, d domain.Deposit) (domain.DepositRow, bool, error) {
	id := uuid.NewString()
	row := db.Pool.QueryRow(ctx, `INSERT INTO deposits (
			id, chain, tx_hash, log_index, from_address, to_address, asset,
			amount_raw, block_number, block_hash, status
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'seen')
		ON CONFLICT (chain, tx_hash, log_index) DO UPDATE SET
			from_address = EXCLUDED.from_address,
			to_address = EXCLUDED.to_address,
			asset = EXCLUDED.asset,
			amount_raw = EXCLUDED.amount_raw,
			block_number = EXCLUDED.block_number,
			block_hash = EXCLUDED.block_hash,
			status = CASE
				WHEN deposits.status = 'reorged' THEN 'seen'
				WHEN deposits.block_hash IS DISTINCT FROM EXCLUDED.block_hash THEN 'seen'
				WHEN deposits.amount_raw IS DISTINCT FROM EXCLUDED.amount_raw THEN 'seen'
				ELSE deposits.status
			END,
			credited_at = CASE
				WHEN deposits.status = 'reorged' THEN NULL
				WHEN deposits.block_hash IS DISTINCT FROM EXCLUDED.block_hash THEN NULL
				WHEN deposits.amount_raw IS DISTINCT FROM EXCLUDED.amount_raw THEN NULL
				ELSE deposits.credited_at
			END,
			updated_at = now()
		RETURNING id, chain, tx_hash, log_index, from_address, to_address, asset,
			amount_raw::text, block_number, block_hash, status, credited_at, created_at, updated_at`,
		id, d.Chain, d.TxHash, d.LogIndex, d.From, d.To, d.Asset, d.AmountRaw, int64(d.BlockNumber), d.BlockHash)
	out, err := scanDeposit(row)
	if err != nil {
		return domain.DepositRow{}, false, err
	}
	return *out, out.ID == id, nil
}

func (db *DB) Ingest(ctx context.Context, deposits []domain.Deposit) (int, error) {
	inserted := 0
	for _, d := range deposits {
		_, isNew, err := db.UpsertDeposit(ctx, d)
		if err != nil {
			return inserted, err
		}
		if isNew {
			inserted++
		}
	}
	return inserted, nil
}

func (db *DB) ListDeposits(ctx context.Context, chain, address string, status *domain.Status, limit int) ([]domain.DepositRow, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	q := `SELECT id, chain, tx_hash, log_index, from_address, to_address, asset,
		amount_raw::text, block_number, block_hash, status, credited_at, created_at, updated_at FROM deposits`
	var clauses []string
	var args []any
	if chain != "" {
		args = append(args, chain)
		clauses = append(clauses, fmt.Sprintf("chain = $%d", len(args)))
	}
	if address != "" {
		args = append(args, address)
		clauses = append(clauses, fmt.Sprintf("to_address = $%d", len(args)))
	}
	if status != nil {
		args = append(args, string(*status))
		clauses = append(clauses, fmt.Sprintf("status = $%d", len(args)))
	}
	if len(clauses) > 0 {
		q += " WHERE " + join(clauses, " AND ")
	}
	args = append(args, limit)
	q += fmt.Sprintf(" ORDER BY block_number DESC, created_at DESC LIMIT $%d", len(args))
	rows, err := db.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDeposits(rows)
}

func (db *DB) ListOpenDeposits(ctx context.Context, chain string) ([]domain.DepositRow, error) {
	rows, err := db.Pool.Query(ctx, `SELECT id, chain, tx_hash, log_index, from_address, to_address, asset,
		amount_raw::text, block_number, block_hash, status, credited_at, created_at, updated_at
		FROM deposits WHERE chain = $1 AND status IN ('seen', 'confirmed')
		ORDER BY block_number ASC LIMIT 1000`, chain)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDeposits(rows)
}

func (db *DB) UpdateDepositStatus(ctx context.Context, id string, status domain.Status) (*domain.DepositRow, error) {
	row := db.Pool.QueryRow(ctx, `UPDATE deposits SET
		status = $2,
		credited_at = CASE
			WHEN $2 = 'reorged' THEN NULL
			ELSE credited_at
		END,
		updated_at = now()
		WHERE id = $1
		RETURNING id, chain, tx_hash, log_index, from_address, to_address, asset,
			amount_raw::text, block_number, block_hash, status, credited_at, created_at, updated_at`,
		id, string(status))
	return scanDeposit(row)
}

func (db *DB) ListUncredited(ctx context.Context, chain string, statuses []string) ([]domain.DepositRow, error) {
	if len(statuses) == 0 {
		return nil, nil
	}
	rows, err := db.Pool.Query(ctx, `SELECT id, chain, tx_hash, log_index, from_address, to_address, asset,
		amount_raw::text, block_number, block_hash, status, credited_at, created_at, updated_at
		FROM deposits
		WHERE chain = $1 AND credited_at IS NULL AND status = ANY($2)
		ORDER BY block_number ASC LIMIT 1000`, chain, statuses)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDeposits(rows)
}

func (db *DB) MarkCredited(ctx context.Context, id string) error {
	_, err := db.Pool.Exec(ctx, `UPDATE deposits
		SET credited_at = now(), updated_at = now()
		WHERE id = $1 AND credited_at IS NULL`, id)
	return err
}

func (db *DB) GetCursor(ctx context.Context, chain string) (*domain.Cursor, error) {
	var lastBlock int64
	var hash string
	err := db.Pool.QueryRow(ctx,
		`SELECT last_block, last_block_hash FROM chain_cursors WHERE chain = $1`, chain).
		Scan(&lastBlock, &hash)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &domain.Cursor{Chain: chain, LastBlock: uint64(lastBlock), LastBlockHash: hash}, nil
}

func (db *DB) SetCursor(ctx context.Context, chain string, lastBlock uint64, lastBlockHash string) error {
	_, err := db.Pool.Exec(ctx, `INSERT INTO chain_cursors (chain, last_block, last_block_hash, updated_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (chain) DO UPDATE SET
			last_block = EXCLUDED.last_block,
			last_block_hash = EXCLUDED.last_block_hash,
			updated_at = now()`, chain, int64(lastBlock), lastBlockHash)
	return err
}

func (db *DB) CreateBackfillJob(ctx context.Context, chain, address string, fromBlock, toBlock *uint64) (domain.BackfillJob, error) {
	id := uuid.NewString()
	var from, to *int64
	if fromBlock != nil {
		v := int64(*fromBlock)
		from = &v
	}
	if toBlock != nil {
		v := int64(*toBlock)
		to = &v
	}
	_, err := db.Pool.Exec(ctx,
		`INSERT INTO backfill_jobs (id, chain, address, from_block, to_block, status) VALUES ($1,$2,$3,$4,$5,'pending')`,
		id, chain, address, from, to)
	return domain.BackfillJob{ID: id, Chain: chain, Address: address, FromBlock: from, ToBlock: to, Status: "pending"}, err
}

func (db *DB) MarkBackfillJob(ctx context.Context, id, status, errMsg string) error {
	var errp *string
	if errMsg != "" {
		errp = &errMsg
	}
	_, err := db.Pool.Exec(ctx,
		`UPDATE backfill_jobs SET status = $2, error = $3, updated_at = now() WHERE id = $1`,
		id, status, errp)
	return err
}

func (db *DB) ListBackfillJobs(ctx context.Context, limit int) ([]domain.BackfillJob, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := db.Pool.Query(ctx, `SELECT id, chain, address, from_block, to_block, status, error
		FROM backfill_jobs ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.BackfillJob
	for rows.Next() {
		var j domain.BackfillJob
		if err := rows.Scan(&j.ID, &j.Chain, &j.Address, &j.FromBlock, &j.ToBlock, &j.Status, &j.Error); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func chainFamily(id string) (config.Family, error) {
	switch id {
	case "ethereum", "base":
		return config.FamilyEVM, nil
	case "solana":
		return config.FamilySolana, nil
	default:
		return "", fmt.Errorf("unknown chain")
	}
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanWallet(row rowScanner) (*domain.Wallet, error) {
	var w domain.Wallet
	if err := row.Scan(&w.ID, &w.Chain, &w.Address, &w.Label, &w.BackfillCursor); err != nil {
		return nil, err
	}
	return &w, nil
}

func scanWallets(rows pgx.Rows) ([]domain.Wallet, error) {
	var out []domain.Wallet
	for rows.Next() {
		w, err := scanWallet(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *w)
	}
	return out, rows.Err()
}

func scanDeposit(row rowScanner) (*domain.DepositRow, error) {
	var d domain.DepositRow
	if err := row.Scan(&d.ID, &d.Chain, &d.TxHash, &d.LogIndex, &d.FromAddress, &d.ToAddress, &d.Asset,
		&d.AmountRaw, &d.BlockNumber, &d.BlockHash, &d.Status, &d.CreditedAt, &d.CreatedAt, &d.UpdatedAt); err != nil {
		return nil, err
	}
	return &d, nil
}

func scanDeposits(rows pgx.Rows) ([]domain.DepositRow, error) {
	var out []domain.DepositRow
	for rows.Next() {
		d, err := scanDeposit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

func join(parts []string, sep string) string {
	if len(parts) == 0 {
		return ""
	}
	out := parts[0]
	for i := 1; i < len(parts); i++ {
		out += sep + parts[i]
	}
	return out
}
