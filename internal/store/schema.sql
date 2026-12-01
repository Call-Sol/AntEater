CREATE TABLE IF NOT EXISTS wallets (
  id UUID PRIMARY KEY,
  chain TEXT NOT NULL,
  address TEXT NOT NULL,
  label TEXT,
  backfill_cursor TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (chain, address)
);

CREATE TABLE IF NOT EXISTS tokens (
  chain TEXT NOT NULL,
  address TEXT NOT NULL,
  symbol TEXT NOT NULL,
  decimals INT NOT NULL,
  PRIMARY KEY (chain, address)
);

CREATE TABLE IF NOT EXISTS deposits (
  id UUID PRIMARY KEY,
  chain TEXT NOT NULL,
  tx_hash TEXT NOT NULL,
  log_index INT NOT NULL,
  from_address TEXT NOT NULL,
  to_address TEXT NOT NULL,
  asset TEXT NOT NULL,
  amount_raw NUMERIC(78, 0) NOT NULL,
  block_number BIGINT NOT NULL,
  block_hash TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'seen'
    CHECK (status IN ('seen', 'confirmed', 'finalized', 'reorged')),
  credited_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (chain, tx_hash, log_index)
);

CREATE INDEX IF NOT EXISTS deposits_wallet_idx
  ON deposits (chain, to_address, block_number DESC);

CREATE INDEX IF NOT EXISTS deposits_open_idx
  ON deposits (chain, status, block_number)
  WHERE status IN ('seen', 'confirmed');

CREATE INDEX IF NOT EXISTS deposits_uncredited_idx
  ON deposits (chain, block_number)
  WHERE credited_at IS NULL AND status IN ('confirmed', 'finalized');

CREATE TABLE IF NOT EXISTS chain_cursors (
  chain TEXT PRIMARY KEY,
  last_block BIGINT NOT NULL,
  last_block_hash TEXT NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS backfill_jobs (
  id UUID PRIMARY KEY,
  chain TEXT NOT NULL,
  address TEXT NOT NULL,
  from_block BIGINT,
  to_block BIGINT,
  status TEXT NOT NULL DEFAULT 'pending'
    CHECK (status IN ('pending', 'running', 'done', 'failed')),
  error TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO tokens (chain, address, symbol, decimals) VALUES
  ('ethereum', 'native', 'ETH', 18),
  ('ethereum', '0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48', 'USDC', 6),
  ('ethereum', '0xdac17f958d2ee523a2206206994597c13d831ec7', 'USDT', 6),
  ('ethereum', '0xc02aaa39b223fe8d0a0e5c4f27ead9083c756cc2', 'WETH', 18),
  ('base', 'native', 'ETH', 18),
  ('base', '0x833589fcd6edb6e08f4c7c32d4f71b54bda02913', 'USDC', 6),
  ('solana', 'native', 'SOL', 9),
  ('solana', 'EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v', 'USDC', 6)
ON CONFLICT (chain, address) DO NOTHING;
