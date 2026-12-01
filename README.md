# Whale

Go service that indexes **incoming native and whitelisted token deposits** into a set of watched wallets.

You own the database, confirmation rules, and credit notifications. RPC (and optional Helius webhooks) are rented. The service does not index the whole chain — only transfers **to** addresses you register.

Supported chains in v1: **Ethereum**, **Base**, **Solana**.

Technical design: [docs/tdd.md](docs/tdd.md).

## What it does

- Watches wallets you add over HTTP
- Detects native deposits (`ETH`, `SOL`) and ERC-20 / SPL transfers on a token whitelist
- Stores each deposit idempotently and advances status: `seen` → `confirmed` → `finalized` (or `reorged`)
- Optionally POSTs a credit (or reorg) event to `CREDIT_WEBHOOK_URL` when the deposit reaches `CREDIT_ON`

## Requirements

- Go 1.20+
- Postgres 16 (or compatible)
- At least one RPC URL for the chains you want to follow

## Quick start

```bash
docker compose up -d
cp .env.example .env
# set API_TOKEN, and ETHEREUM_RPC_URL and/or BASE_RPC_URL and/or SOLANA_RPC_URL
go test ./...
go run ./cmd/whale
```

Schema migrations run on startup.

Add a wallet (this also starts a historical backfill):

```bash
curl -sS -X POST http://localhost:3000/wallets \
  -H 'authorization: Bearer change-me' \
  -H 'content-type: application/json' \
  -d '{"chain":"ethereum","address":"0xYourWallet","label":"hot"}'
```

List deposits:

```bash
curl -sS 'http://localhost:3000/deposits?chain=ethereum&address=0xYourWallet&status=confirmed' \
  -H 'authorization: Bearer change-me'
```

## Configuration

Copy [.env.example](.env.example). Adapters start only for chains that have an RPC URL.

| Variable | Default | Purpose |
| --- | --- | --- |
| `DATABASE_URL` | `postgres://whale:whale@localhost:5432/whale` | Postgres |
| `PORT` | `3000` | HTTP API |
| `API_TOKEN` | unset | Required `Authorization` for every route except `/health` and `/webhooks/helius`. Empty rejects those routes |
| `CREDIT_ON` | `confirmed` | When to fire the credit webhook: `confirmed` or `finalized` |
| `CREDIT_WEBHOOK_URL` | unset | Optional `POST` target for credit / reorg events |
| `LOOKBACK_BLOCKS` | `2000` | EVM backfill window when a wallet is added |
| `LOOKBACK_SIGNATURES` | `50` | Solana backfill window (signatures) |
| `POLL_INTERVAL_MS` | `2000` | Head / confirmation poll interval |
| `ETHEREUM_RPC_URL` / `BASE_RPC_URL` | unset | EVM JSON-RPC (Alchemy URLs unlock native historical backfill) |
| `SOLANA_RPC_URL` | unset | Solana JSON-RPC (Helius HTTP URL works) |
| `HELIUS_WEBHOOK_SECRET` | unset | `Authorization` value required by `POST /webhooks/helius`. Empty rejects every webhook |
| `ETHEREUM_CONFIRMATIONS` | `12` | Depth for `confirmed` on Ethereum |
| `ETHEREUM_FINALIZED_CONFIRMATIONS` | `32` | Depth for `finalized` on Ethereum |
| `BASE_CONFIRMATIONS` | `6` | Depth for `confirmed` on Base |
| `BASE_FINALIZED_CONFIRMATIONS` | `20` | Depth for `finalized` on Base |

## HTTP API

| Method | Path | Description |
| --- | --- | --- |
| `GET` | `/health` | Postgres ping. No API token |
| `GET` | `/wallets?chain=` | List watched wallets |
| `POST` | `/wallets` | Watch an address; enqueue backfill if new |
| `DELETE` | `/wallets/{chain}/{address}` | Stop watching |
| `GET` | `/tokens?chain=` | List whitelist (native + tokens) |
| `POST` | `/tokens` | Add or update a whitelisted token |
| `GET` | `/deposits?chain=&address=&status=&limit=` | List deposits (`limit` max 500) |
| `GET` | `/backfills` | Recent backfill jobs |
| `POST` | `/webhooks/helius` | Solana signature notification. Amounts come from `getTransaction`. Requires `Authorization` |

`POST /wallets` body:

```json
{ "chain": "ethereum", "address": "0x...", "label": "optional" }
```

`chain` must be `ethereum`, `base`, or `solana`.

Credit webhook payload (`CREDIT_WEBHOOK_URL`):

```json
{
  "type": "deposit.credited",
  "deposit": {
    "id": "...",
    "chain": "ethereum",
    "txHash": "0x...",
    "logIndex": -1,
    "from": "0x...",
    "to": "0x...",
    "asset": "native",
    "amountRaw": "1000000000000000000",
    "blockNumber": 123,
    "blockHash": "0x...",
    "status": "confirmed"
  }
}
```

`type` is `deposit.credited` or `deposit.reorged`. Amounts are integer strings in the smallest unit (wei, lamports, token base units). `asset` is `native` or a contract / mint address. `deposit.credited` is retried on the next poll until the receiver returns 2xx. Treat `deposit.id` as idempotent.

## Default token whitelist

| Chain | Asset | Address |
| --- | --- | --- |
| ethereum | ETH | `native` |
| ethereum | USDC | `0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48` |
| ethereum | USDT | `0xdac17f958d2ee523a2206206994597c13d831ec7` |
| ethereum | WETH | `0xc02aaa39b223fe8d0a0e5c4f27ead9083c756cc2` |
| base | ETH | `native` |
| base | USDC | `0x833589fcd6edb6e08f4c7c32d4f71b54bda02913` |
| solana | SOL | `native` |
| solana | USDC | `EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v` |

Add more with `POST /tokens`. Unlisted ERC-20 / SPL tokens are ignored.

## Tests

```bash
go test ./...
```

Unit tests cover EVM log decoding, Solana native/SPL matching, Helius idempotency keys, and confirmation / reorg transitions. They do not need Postgres or RPC.

## v1 limits

- Internal (contract-sent) native EVM transfers are not indexed
- Without an Alchemy RPC URL, native EVM backfill only scans the last ~80 blocks; ERC-20 still uses `eth_getLogs` for the full lookback
- No mempool / pending credits, NFTs, or full-chain transfer indexing
