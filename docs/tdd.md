# Technical design document

Whale is a hybrid blockchain deposit indexer: the process owns the data model, watched-address set, confirmation policy, and credit notifications; JSON-RPC providers (and optional Helius webhooks) supply chain data.

This document describes the v1 implementation in this repository.

## 1. Goals and non-goals

### Goals

- Detect **incoming deposits** of native assets and **whitelisted** fungible tokens into a **known wallet set**
- Support Ethereum, Base (EVM family) and Solana behind one deposit schema
- Persist every match idempotently and survive process restarts via Postgres cursors
- Handle chain reorgs / dropped signatures before and after crediting
- Notify an optional HTTP webhook once, when a deposit reaches the configured credit threshold

### Non-goals (v1)

- Indexing every transfer on a chain
- Internal (trace-level) native EVM transfers from contracts to wallets
- Mempool / unconfirmed-pending credits
- NFTs, approvals, mints that do not increase a watched wallet’s token balance
- Self-hosted nodes, The Graph, Ponder, or Geyser/Yellowstone streaming
- Multi-instance leader election (a single process is assumed)

## 2. Architecture

```
                    ┌──────────────┐
  HTTP clients ────►│  API server  │──── enqueue backfill
                    └──────┬───────┘
                           │
                    ┌──────▼───────┐     ┌─────────────┐
                    │   Postgres   │◄────│ watched set │ (in-memory, reloaded)
                    └──────▲───────┘     └──────▲──────┘
                           │                    │
         ┌─────────────────┼──────────────┐     │
         │                 │              │     │
  ┌──────┴──────┐   ┌──────┴──────┐  ┌────┴─────┴────┐
  │ EVM follower│   │Solana poller│  │ Confirmation  │
  │ + backfill  │   │ + Helius    │  │ worker        │
  └──────▲──────┘   └──────▲──────┘  └──────▲───────┘
         │                 │                 │
         └──────── RPC ────┴─────────────────┘
                           │
                    CREDIT_WEBHOOK_URL (optional)
```

On startup (`cmd/whale`):

1. Load `.env` / environment
2. Open Postgres and apply `internal/store/schema.sql`
3. Load wallets and tokens into the in-memory watched set
4. Start HTTP
5. Start one EVM follower per chain with `*_RPC_URL` set
6. Start the Solana adapter if `SOLANA_RPC_URL` is set
7. Start the confirmation worker
8. Reload the watched set every 15 seconds

On SIGINT or SIGTERM the process stops accepting HTTP, waits for the follower, poller, confirmation, reload, and backfill goroutines to return, then closes Postgres.

Adapters that have no RPC URL are not started. The HTTP API still runs so wallets and tokens can be managed. Invalid numeric environment variables abort startup. Solana confirmation uses `confirmationStatus` from RPC. `SOLANA_CONFIRMATIONS` is not read.

## 3. Package map

| Package | Role |
| --- | --- |
| `cmd/whale` | Process entry, signal handling, goroutine wiring |
| `internal/config` | Env, chain table, address normalization |
| `internal/domain` | Deposit / wallet / token / status types |
| `internal/store` | pgx pool, migrations, all SQL |
| `internal/watched` | In-memory `HashSet` of wallets and tokens |
| `internal/evm` | JSON-RPC client, ERC-20 decode, head follower, backfill |
| `internal/solana` | JSON-RPC client, balance-diff decode, poller, Helius parse |
| `internal/confirm` | Status transitions, credit policy, reorg handling |
| `internal/notify` | Outbound credit / reorg webhook |
| `internal/api` | HTTP + serialized backfill queue |
| `internal/jsonrpc` | Generic JSON-RPC POST helper |
| `internal/logindex` | FNV-1a synthetic log index for Solana |
| `internal/applog` | JSON logs (Go 1.20 compatible) |

## 4. Deposit model

A deposit is a **confirmed credit to a watched address**. One row is stored per `(chain, tx_hash, log_index)`.

| Field | Meaning |
| --- | --- |
| `chain` | `ethereum`, `base`, or `solana` |
| `tx_hash` | EVM tx hash (lowercase) or Solana signature |
| `log_index` | EVM native: `-1`. EVM ERC-20: log index. Solana: `StableLogIndex(...)` |
| `from` / `to` | Sender / watched recipient |
| `asset` | `native` or token contract / mint |
| `amount_raw` | Integer string in base units (`NUMERIC(78,0)`) |
| `block_number` | EVM block number or Solana slot |
| `block_hash` | Canonical EVM block hash, or `slot:<n>` on Solana |
| `status` | `seen` \| `confirmed` \| `finalized` \| `reorged` |
| `credited_at` | Set after `deposit.credited` returns 2xx. Null means the webhook is still due |

Addresses: EVM stored lowercase; Solana base58 preserved (case-sensitive).

### Idempotency

`INSERT ... ON CONFLICT (chain, tx_hash, log_index)` updates amounts and hashes. If the stored row was `reorged`, the `block_hash` changed, or `amount_raw` changed, status is reset to `seen` and `credited_at` is cleared so the confirmation worker can credit again.

Helius ingest and the Solana poller use the same synthetic `log_index`, so the same native/SPL credit upserts to one row.

### Status ranks

`seen` (0) → `confirmed` (1) → `finalized` (2). Rank never moves backward except to `reorged` (3).

## 5. EVM pipeline

### Live follower

Poll `eth_getBlockByNumber("latest")` every `POLL_INTERVAL_MS`.

- First run: index the current head, then persist the cursor there (no chain-wide historical replay). The cursor is saved only after that block is processed.
- Each tick: if the stored cursor block hash no longer matches canonical, walk orphan parents back to the common ancestor (up to 64 blocks) and replay forward. A failed header lookup leaves the cursor unchanged.
- Then process `cursor+1 … head` sequentially

Per block:

1. `eth_getBlockByNumber(n, true)` — native match if `tx.to` is watched and `value > 0`
2. Receipt check (`eth_getBlockReceipts`, then per-candidate `eth_getTransactionReceipt` for anything still missing). Reverted transactions are skipped. A missing receipt fails the block and the cursor stays put.
3. `eth_getLogs` for `Transfer(address,address,uint256)` on **whitelisted token contracts only**
4. Keep logs with three topics and 32-byte data (ERC-721 four-topic Transfer is ignored)
5. Keep if `to` is watched

Internal ETH (contract `CALL` value with no top-level `tx.to`) is out of scope.

### Backfill (on `POST /wallets`)

Lookback: `LOOKBACK_BLOCKS` (default 2000).

- **Alchemy RPC host**: `alchemy_getAssetTransfers` with `category: ["external","erc20"]`, then receipts. Each ERC-20 transfer is matched to its own log by token, from, to, and amount, including log index 0. A transfer with no matching log fails the backfill.
- **Other RPC**: `eth_getLogs` over the full lookback (chunked 2000 blocks) for ERC-20; native scan limited to the last **80** blocks. The recipient is padded to a 32-byte topic. An address longer than 32 bytes fails the backfill instead of padding.

Jobs are recorded in `backfill_jobs` (`pending` → `running` → `done` \| `failed`). The in-process queue keeps every new wallet and the worker runs them one at a time.

## 6. Solana pipeline

### Poller

For each watched Solana wallet:

- No cursor: `getSignaturesForAddress` with `LOOKBACK_SIGNATURES`
- With cursor: paginate newer signatures (`until` = last processed sig) until a short page. If the page limit is hit before the cursor, return an error and leave the cursor unchanged
- Fetch `getTransaction` (`jsonParsed`). Failed transactions are skipped. A missing transaction or RPC error stops the scan and saves the cursor at the last signature that was fully read
- Decode deposits, ingest, store that signature on `wallets.backfill_cursor`

### Decode

- **Native SOL**: for each watched account index, `post − pre + (fee if index 0)`. Credits the received lamports, not net-of-fee for the fee payer
- **SPL**: sum `preTokenBalances` / `postTokenBalances` per `(owner, mint)`; credit positive deltas for whitelisted mints. Destination is the **token account owner**, not the token account address

`log_index` = FNV-1a32 of `native:<pubkey>` or `spl:<owner>:<mint>` modulo 2e9.

### Helius

`POST /webhooks/helius` accepts a single transaction, an array, or `{ "events": [...] }`. Only `signature` is read. The handler loads `getTransaction` and decodes with the same balance rules as the poller. Transfer amounts in the webhook body are ignored. A missing transaction or RPC error returns 502 and writes nothing. The request must send `Authorization` equal to `HELIUS_WEBHOOK_SECRET` (a `Bearer ` prefix is accepted). An empty secret rejects every request.

## 7. Confirmation and crediting

The confirmation worker polls every `POLL_INTERVAL_MS` and loads up to 1000 open rows (`seen` or `confirmed`) per chain.

**EVM:** compare stored `block_hash` to `eth_getBlockByNumber(stored_number)`. Depth = `head − block_number`. Thresholds are per-chain (`ETHEREUM_CONFIRMATIONS`, `*_FINALIZED_CONFIRMATIONS`, etc.). A block fetch failure leaves the row unchanged. A returned hash that differs from `block_hash` marks the row `reorged`.

**Solana:** `getSignatureStatuses` (`searchTransactionHistory: true`) decides depth, and `getTransaction` must agree with the stored credit before a row is promoted.

- `getTransaction` error → leave the row unchanged
- loaded transaction with no credit for that recipient and asset, or a failed transaction → `reorged`
- chain `amount_raw` differs → store the chain amount, reset to `seen`, clear `credited_at`, and do not promote on this tick
- missing signature status or no `confirmationStatus` → leave the row unchanged
- slot mismatch vs stored slot → `reorged`
- `confirmed` / `finalized` → matching status, only after the amount matches

**Credit webhook** (`CREDIT_ON`):

| Previous | Next | `CREDIT_ON=confirmed` | `CREDIT_ON=finalized` |
| --- | --- | --- | --- |
| seen | confirmed | credit | — |
| seen | finalized | credit | credit |
| confirmed | finalized | — (already credited) | credit |
| any | reorged | if `credited_at` set → `deposit.reorged` | same |

Webhook POST timeout is 10s. `credited_at` is written only after a 2xx response. A timeout or any other non-2xx leaves it null. Each confirmation poll sends `deposit.credited` again for those rows, including ones already `finalized`. An empty `CREDIT_WEBHOOK_URL` sets `credited_at` without a request. A crash after the HTTP success and before the timestamp update can deliver the same deposit id twice.

## 8. HTTP contract

JSON request/response. Errors: `{ "error": "..." }` with 400, 401, or 500.

Every route except `GET /health` and `POST /webhooks/helius` requires `Authorization` equal to `API_TOKEN` (`Bearer <token>` is accepted). An empty token rejects those routes. Helius uses `HELIUS_WEBHOOK_SECRET` instead.

### Wallets

`POST /wallets`

```json
{ "chain": "ethereum", "address": "0xAbc...", "label": "hot" }
```

201:

```json
{
  "wallet": {
    "id": "uuid",
    "chain": "ethereum",
    "address": "0xabc...",
    "label": "hot",
    "backfill_cursor": null
  },
  "created": true
}
```

Unknown `chain` → 400. Duplicate `(chain, address)` → `created: false`, no second backfill.

`DELETE /wallets/{chain}/{address}` → `{ "deleted": true|false }`.

### Tokens

`POST /tokens`

```json
{ "chain": "ethereum", "address": "0x...", "symbol": "DAI", "decimals": 18 }
```

`address` may be `native`. EVM addresses are lowercased.

### Deposits

`GET /deposits?chain=&address=&status=&limit=`

`status` one of `seen`, `confirmed`, `finalized`, `reorged`. Default `limit` 100, max 500. Ordered by `block_number DESC`.

Row JSON uses snake_case field names from `domain.DepositRow` (`tx_hash`, `from_address`, …). The outbound credit webhook uses camelCase.

### Helius

`POST /webhooks/helius` requires `Authorization` matching `HELIUS_WEBHOOK_SECRET`. Body is one object, an array, or `{ "events": [...] }` with a `signature`. Response `{ "inserted": N }` is the count of **new** rows after `getTransaction` decode. `401` unauthorized, `400` no signature, `502` RPC failure, `503` when `SOLANA_RPC_URL` is unset.

## 9. Database

Applied automatically from `internal/store/schema.sql`.

- `wallets` — unique `(chain, address)`; Solana cursor on `backfill_cursor`
- `tokens` — PK `(chain, address)`; seeded whitelist
- `deposits` — unique `(chain, tx_hash, log_index)`; partial index on open statuses
- `chain_cursors` — EVM head follower position
- `backfill_jobs` — observability for address backfills

## 10. Runtime assumptions

- **Single process.** Two instances would double-follow heads and race on cursors.
- **Watched set size.** Designed for tens to low hundreds of thousands of addresses: native matching is an in-memory set lookup; ERC-20 filters by token list, not by `to` topic OR (provider topic limits).
- **RPC.** Public endpoints will rate-limit catch-up. Alchemy is recommended for Ethereum native backfill.
- **Finality.** L2 sequencer confirm ≠ L1 withdrawable; operators pick EVM `*_CONFIRMATIONS` and `CREDIT_ON` per risk. Solana promotion follows `confirmationStatus`.

## 11. Testing

```bash
go test ./...
```

| Package | Coverage |
| --- | --- |
| `internal/evm` | ERC-20 vs ERC-721, native success/revert/zero, whitelist / watched filters, topic padding, reorg ancestor, Alchemy log matching |
| `internal/solana` | Native lamport credit, fee-payer adjustment, SPL whitelist, signature page limit, Helius balance decode |
| `internal/confirm` | Depth promotions, hash mismatch reorg, Solana signature status, `ShouldCredit` |
| `internal/api` | Helius auth, API token, backfill queue retention |
| `internal/config` | Invalid integers fail `Load`; chain family comes from one catalog |

No Postgres or RPC in unit tests.

## 12. Extension points

- New EVM chain: add an entry in `config.Load()` (`RPCURL` env + confirmation depths) and seed `tokens`
- Internal ETH: add `trace_block` / Alchemy `internal` category into the same `Deposit` ingest path
- Horizontal scale: shard watched addresses per process, or move followers behind a queue with a single writer for `chain_cursors`
- Stronger Solana live path: Yellowstone/Geyser instead of signature polling
