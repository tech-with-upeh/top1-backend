# top1-backend

Go API + worker for Top1.

## Docker dev stack

Requires Docker Desktop (or Docker Engine + Compose v2).

```bash
docker compose up --build
# or
make docker-up
```

| Service | URL / connection |
|---|---|
| API | http://localhost:8000/api/v1/ |
| Liveness / readiness | http://localhost:8000/livez · http://localhost:8000/readyz |
| Swagger | http://localhost:8000/api/v1/docs/index.html |
| Postgres | `localhost:5432` — db/user/password: `top1` / `top1` / `top1` |
| Redis | `localhost:6379` |
| Mailpit UI | http://localhost:8025 |
| Mailpit SMTP | `localhost:1025` |
| Adminer | http://localhost:8080 — system `PostgreSQL`, server `postgres`, user `top1`, password `top1`, db `top1` |

Migrations are applied automatically by the one-shot `migrate` service before the API and
worker start. Both Go processes run under [Air](https://github.com/air-verse/air), so edits
to the bind-mounted source trigger a rebuild/restart.

### Useful commands

```bash
make docker-up       # build + start everything
make docker-down     # stop containers
make docker-logs     # follow API + worker logs
make docker-reset    # stop and delete Postgres/Redis volumes
make docker-ps       # container status
make test            # run unit tests
make test-race       # unit tests with the race detector
```

### Configuration

`JWT_SECRET` and `OTP_SECRET` are required and must each be at least 32 bytes. Generate them
with `openssl rand -hex 32`. The compose defaults are dev-only.

Other important variables:

| Variable | Default | Notes |
|---|---|---|
| `APP_ENV` | `development` | `production` enables release mode, HSTS, and disables Swagger by default |
| `CORS_ALLOWED_ORIGINS` | `http://localhost:3000` | Comma-separated exact origins |
| `TRUSTED_PROXIES` | empty | Comma-separated proxy CIDRs; leave empty when directly exposed |
| `ENABLE_SWAGGER` | `true` in dev, `false` in production | |
| `MAX_BODY_BYTES` | `2097152` | Request body cap; sized for Didit decision payloads |
| `APP_URL` | `http://localhost:3000` | Used in verification and reset links |
| `MAIL_FROM` | `Top1 <noreply@top1.local>` | SMTP sender |
| `DIDIT_API_KEY` | empty | Server-side key for the Didit verification API. Missing key = tier-2 routes answer `503` |
| `DIDIT_WEBHOOK_SECRET` | empty | `secret_shared_key` from the Didit webhook destination. Missing secret = `/webhooks/didit` answers `503` |
| `DIDIT_WORKFLOW_ID` | `bafaaaf9-…` | "Basic KYC" workflow (OCR + liveness + face match + IP analysis) |
| `DIDIT_KYB_WORKFLOW_ID` | `d4c8be6c-…` | "Top1 Basic KYB" workflow (KYB_REGISTRY only, Lite/basic tier, 250 countries incl. Nigeria) |
| `DIDIT_BASE_URL` | `https://verification.didit.me` | Didit API base URL |
| `SOCIALENS_API_KEY` | empty | Server-side SocialLens key for creator social metrics. Missing key = reviews route to manual review without fetching |
| `SOCIALENS_BASE_URL` | `https://api.sociallens.dev` | SocialLens API base URL |
| `SOCIALENS_DNS_SERVER` | empty | Optional custom DNS resolver (`host:port`) for `api.sociallens.dev` |
| `ADMIN_USER_IDS` | empty | Comma-separated user IDs allowed on `/api/v1/admin/*` routes |
| `CREATOR_AUTO_APPROVE_MIN_SCORE` | `50` | Minimum 0-100 score for the 6-hour auto-decision to approve instead of reject |
| `CREATOR_REVIEW_AUTO_DECIDE_MINUTES` | `360` | Human review window that starts when enrichment finishes |
| `FLUTTERWAVE_PUBLIC_KEY` | empty | Flutterwave public key (`FLWPUBK_TEST-…` in test mode) |
| `FLUTTERWAVE_SECRET_KEY` | empty | Flutterwave secret key (`FLWSECK_TEST-…` in test mode). Missing key = provider operations disabled; wallet ledger still works |
| `FLUTTERWAVE_ENCRYPTION_KEY` | empty | Flutterwave encryption key for direct card charge flows (later phases) |
| `FLUTTERWAVE_BASE_URL` | `https://api.flutterwave.com/v3` | Flutterwave v3 API base URL |
| `FLUTTERWAVE_WEBHOOK_HASH` | empty | Shared secret checked against Flutterwave's `verif-hash` header. Missing hash = `/webhooks/flutterwave` answers `503` |
| `FLUTTERWAVE_REDIRECT_URL` | `APP_URL/wallet/topup/complete` | Frontend return URL passed to Flutterwave Standard Checkout. Must be an `http(s)` URL for checkout initialization |
| `FLUTTERWAVE_MERCHANT_ID` | empty | Flutterwave merchant ID used as `account_number` for fiat ↔ USDT/USDC conversion transfers. Required for stablecoin funding conversions and stablecoin payouts; missing = those routes answer `503` |
| `PAYMENTS_ENCRYPTION_KEY` | empty | 32-byte hex secret (64 hex chars) used to encrypt BVN/NIN and payout beneficiary account numbers at rest. Missing or invalid key = virtual account provisioning and payouts answer `503`. Generate with `openssl rand -hex 32` |
| `PAYOUTS_ENABLED` | `false` | Feature flag for payout operations; payout routes answer `503` while false (keep off until Flutterwave transfer access is approved) |
| `PAYOUT_CORRIDORS` | empty | Comma-separated approved payout corridors (for example `NGN_BANK,USD_BANK,GHS_BANK,GHS_STABLECOIN`). Bank payouts use `<walletCurrency>_BANK`; USDT/USDC payouts use `<walletCurrency>_STABLECOIN`. If `corridor` is omitted on payout creation it is inferred from the wallet currency and destination type, but it must still be enabled here |
| `PAYOUT_STABLECOIN_ENABLED` | `false` | Optional USDT/USDC payout flag, off by default. Requires `FLUTTERWAVE_MERCHANT_ID` |
| `STABLECOIN_FUNDING_ENABLED` | `false` | Enables external USDT/USDC deposit verification and automatic conversion into the base fiat wallet. Requires `FLUTTERWAVE_MERCHANT_ID` |
| `ACCESS_TOKEN_TTL_MINUTES` | `60` | Access JWT lifetime in minutes |
| `REFRESH_TOKEN_TTL_HOURS` | `24` | Refresh token lifetime in hours |
| `REMEMBER_ME_TTL_DAYS` | `30` | Refresh token lifetime when `remember_me` is true |

Rate limits are configurable. Development defaults:

| Variable | Development | Production |
|---|---:|---:|
| `RATE_LIMIT_GLOBAL_PER_MINUTE` | 300 | 120 |
| `RATE_LIMIT_ONBOARDING_PER_HOUR` | 100 | 20 |
| `RATE_LIMIT_VERIFICATION_PER_HOUR` | 20 | 5 |
| `RATE_LIMIT_LOGIN_PER_MINUTE` | 60 | 10 |
| `RATE_LIMIT_REGISTER_PER_HOUR` | 20 | 5 |
| `RATE_LIMIT_RESEND_PER_HOUR` | 20 | 5 |
| `RATE_LIMIT_VERIFY_PER_10_MINUTES` | 100 | 20 |
| `RATE_LIMIT_FORGOT_PER_HOUR` | 20 | 5 |
| `RATE_LIMIT_RESET_PER_HOUR` | 30 | 10 |
| `RATE_LIMIT_REFRESH_PER_MINUTE` | 120 | 30 |
| `RATE_LIMIT_LOGOUT_PER_MINUTE` | 120 | 30 |

Set `APP_ENV=production` to use the production defaults, or override any value explicitly.

Override dev values from your shell:

```bash
JWT_SECRET="$(openssl rand -hex 32)" \
OTP_SECRET="$(openssl rand -hex 32)" \
APP_URL=http://localhost:3000 \
docker compose up --build
```

### Auth endpoints

| Method | Path | Purpose |
|---|---|---|
| POST | `/api/v1/register` | Create an unverified account and queue the verification email |
| POST | `/api/v1/resend-verification` | Resend the verification email (60s cooldown) |
| POST | `/api/v1/verify-otp` | Verify with the 6-digit email code |
| POST | `/api/v1/verify-token` | Verify with the emailed link token |
| POST | `/api/v1/login` | Password login (configurable rate limit, 5 failures → 15-minute lockout) |
| POST | `/api/v1/refresh` | Rotate a refresh token (reuse revokes the session family) |
| POST | `/api/v1/logout` | Revoke the supplied refresh token |
| POST | `/api/v1/forgot-password` | Queue a single-use reset link (no account enumeration) |
| POST | `/api/v1/reset-password` | Consume a reset token and revoke all sessions |
| GET | `/api/v1/users/me` | Authenticated user (Bearer access token) |

Access tokens last 60 minutes by default (`ACCESS_TOKEN_TTL_MINUTES`). Refresh
tokens last 24 hours (`REFRESH_TOKEN_TTL_HOURS`), or 30 days
(`REMEMBER_ME_TTL_DAYS`) with `remember_me`. Refresh tokens are hashed at rest
and rotated on every use.

Login, email verification (`/verify-otp`, `/verify-token`), refresh, and
`/reset-password` return token metadata alongside the tokens:

```json
{
  "access_token": "...",
  "refresh_token": "...",
  "token_type": "Bearer",
  "expires_in": 3600,
  "expires_at": "2026-12-18T18:30:00Z",
  "refresh_expires_in": 86400,
  "refresh_expires_at": "2026-12-19T17:30:00Z"
}
```

`/reset-password` revokes old refresh sessions and issues a fresh token pair in
the same response.

After email verification — and on the first verified login for accounts that
verified before this feature existed — the API queues a one-time welcome email
with links to identity verification and creator/business onboarding. The links
are built from `APP_URL` (`/verify-identity`, `/creator/onboarding`,
`/business/onboarding`) and can be adjusted to match the web app.

### Wallet ledger (payments foundation)

Phase 0-8 adds Flutterwave configuration, a provider-independent authoritative
double-entry ledger, the verified Flutterwave webhook core, NGN static
virtual accounts with verified bank-transfer funding, multi-currency wallet
top-up checkout, campaign escrow with creator awards, gated fiat and
USDT/USDC payouts with automatic conversion, and admin finance
operations/reporting.

**Phase 8 single-wallet model:** registration no longer collects
`phone_number` and requires an ISO2 `nationality` (returned by `/users/me`).
Each user has exactly **one** wallet in their nationality base fiat currency
(for example NG→NGN, GH→GHS, KE→KES, ZA→ZAR, US→USD); valid nationalities
without a configured local currency fall back to USD. Migration `000018`
resets legacy dev multi-currency wallet/payment data and widens ledger
currency columns for fiat and USDT/USDC assets; `000019` and `000020` add
conversions, crypto deposit verification, and explicit fee fields.

- Every new user gets **one** wallet in their nationality base currency
  atomically inside the signup transaction. Existing users are lazily
  backfilled the first time they read their wallet. Only one wallet row per
  user is allowed by the database.
- Each wallet has two liability ledger accounts (`pending` and `available`)
  whose balances are stored as integer minor units. The chart also reserves
  account types for provider clearing, campaign reserve, creator payable,
  payout pending, platform revenue, provider fees, and refunds payable.
- Every ledger transaction has a unique idempotency key, one currency, and at
  least two entries whose debits equal credits. The database enforces balanced
  transactions at commit, non-negative balances, immutable account identities,
  and append-only transactions/entries. Corrections are posted as reversals.
- No provider funds move and no service fee is posted in Phase 2. A verified
  Flutterwave charge is posted as a debit to provider clearing and a credit to
  the user's `pending` wallet account for the exact intent amount, followed
  immediately by an idempotent settlement transaction (`flutterwave:settle:intent:<id>`
  or `flutterwave:settle:deposit:<id>`) that debits pending and credits the
  available wallet account. Successful funding is spendable immediately while
  retaining both ledger postings for audit.

Authenticated wallet APIs are organized into three groups:

- **Wallet Core:** `/api/v1/wallet` and `/api/v1/wallet/transactions*`
- **Deposits:** `/api/v1/wallet/deposits*`
- **Withdrawals:** `/api/v1/wallet/withdrawals*`

Legacy paths (`/wallet/payment-intents`, `/wallet/payouts`, `/wallet/virtual-account`, `/wallet/crypto-deposit-addresses`, `/wallet/crypto-deposits`, `/wallet/conversions`) remain available as backward-compatible aliases.

Wallet Core routes:

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/wallet` | Returns the user's single base-currency wallet with `pending_balance_minor`, `available_balance_minor` and `total_balance_minor` |
| GET | `/api/v1/wallet/transactions` | Wallet activity, newest first. Successful funding entries include `status` (`pending`/`settled`), `type` (`wallet_topup`, `virtual_account_deposit`, etc.), `payment_method`, provider references, `settlement_transaction_id` and `settled_at`. Query: `currency` (optional supported asset code, e.g. NGN or USD), `limit` (default 20, max 100), `offset` |
| GET | `/api/v1/wallet/transactions/:id` | Owner-scoped ledger transaction detail with wallet entries, settlement status, method/provider metadata, timestamps and ledger transaction ID |
| GET | `/api/v1/wallet/transactions/:id/receipt` | Printable receipt for one owner-visible transaction. Returns JSON by default; use `?format=pdf` or `Accept: application/pdf` for PDF. Unsupported formats return `400` |

### Flutterwave webhook core (Phase 2)

`POST /api/v1/webhooks/flutterwave` is public but authenticated by
Flutterwave's shared `verif-hash` header (constant-time comparison against
`FLUTTERWAVE_WEBHOOK_HASH`). Missing configuration returns `503`, a missing or
incorrect hash returns `401`, a malformed payload returns `400`, and an
oversized body returns `413`.

- `payment_intents` records the server-side expectation (`user_id`, unique
  `tx_ref`, NGN/USD `currency`, integer `amount_minor`). Checkout APIs will
  create these intents; until then the table is populated by tests/finance
  tooling.
- Authenticated deliveries are archived in `flutterwave_webhook_events` with a
  SHA-256 `payload_hash` so exact retries dedupe and return `200`. Unsupported
  event types are archived as `ignored` (`unsupported_event`) without queueing.
- `charge.completed` and `transfer.completed` deliveries enqueue a
  bounded-retry `worker` task on the `flutterwave_webhooks` queue. The worker
  re-verifies charges against `GET /transactions/:id/verify` before trusting
  status, amount, currency or `tx_ref`, and verifies transfers against
  `GET /transfers/:id` before updating a payout to `paid` or `failed`.
  Unknown transfer IDs are archived as ignored (`unknown_transfer`).
- A successful verified charge matching a pending intent posts an idempotent
  ledger transaction (`flutterwave:charge:intent:<intent_id>`) crediting the
  user's pending wallet. Provider fees are not netted in Phase 2. Verified
  failed/cancelled transactions mark the intent failed; unknown or non-payable
  intents and mismatches never credit. Pending/unavailable provider responses
  fail the event and retry up to the task's retry limit.

To test the webhook locally, restart the API and worker, then send a signed
request (using the actual hash from `.env`):

```bash
curl -X POST http://localhost:8000/api/v1/webhooks/flutterwave \
  -H 'Content-Type: application/json' \
  -H "verif-hash: $FLUTTERWAVE_WEBHOOK_HASH" \
  -d '{"event":"charge.completed","data":{"id":123,"tx_ref":"top1-demo","status":"successful"}}'
```

The payload is archived and queued; a matching verified Flutterwave transaction
is required before any ledger credit occurs.

Integration tests for the ledger, Flutterwave webhooks, and NGN static virtual
accounts run against a disposable database when `TEST_DATABASE_URL` is set (for example
`postgres://top1:top1@127.0.0.1:5432/top1_test?sslmode=disable` after running
migrations on `top1_test`). Without it, they are skipped and `make test` stays
database-free.

### NGN static virtual accounts (Phase 3)

Bank-transfer funding is **opt-in**. Users who skip it use the normal wallet
ledger without providing BVN/NIN and have no virtual-account row. Authenticated
routes for users who opt in (one reusable NGN static virtual account per user):

| Method | Path | Purpose |
|---|---|---|
| `POST` | `/api/v1/wallet/deposits/virtual-account` | Opt in to bank-transfer funding: provision or reuse the user's NGN static virtual account. First-time body: `{"bvn":"12345678901"}` or `{"nin":"12345678901"}` (exactly one 11-digit identity number). Returns `201` when newly provisioned. An active account is returned with `200` without another provider call and accepts an empty body or no identity. Legacy alias: `/api/v1/wallet/virtual-account` |
| `GET` | `/api/v1/wallet/deposits/virtual-account` | Return the stored account (`provisioning`, `active`, or `failed`). Returns `404` when the user has not opted in; wallet routes remain fully usable. Legacy alias: `/api/v1/wallet/virtual-account` |
| `GET` | `/api/v1/wallet/deposits/virtual-account/deposits` | List verified NGN virtual-account bank deposits newest first (`limit`, `offset`) |

- Virtual accounts are only available to users whose base wallet currency is
  NGN (other base wallets get `409`). First-time provisioning requires exactly
  one valid BVN or NIN; missing or invalid identity returns `400` with guidance
  that it is needed only for bank-transfer setup. Provisioning also requires
  `FLUTTERWAVE_SECRET_KEY` and a valid `PAYMENTS_ENCRYPTION_KEY` (32-byte hex). `400` = invalid request/identity,
  `401` = unauthenticated, `409` = provisioning already in progress, `502` =
  provider failure, `503` = provisioning not configured. The provider is called
  with `is_permanent: true`, `currency: "NGN"`, and a deterministic `tx_ref`
  (`top1-va-<user_id>`). A failed or stale provisioning attempt is reclaimed and
  retried with the same row and `tx_ref`.
- BVN/NIN is encrypted at rest with AES-256-GCM using
  `PAYMENTS_ENCRYPTION_KEY` and is never returned to clients or written to
  logs/errors. API responses expose only the account number, bank name,
  references, status, and timestamps.
- The user must transfer to the active virtual account from their bank.
  Flutterwave delivers a `charge.completed` webhook; the worker re-verifies the
  transaction via `GET /transactions/:id/verify`, resolves the active account by
  `tx_ref`, records a durable deposit keyed uniquely by provider transaction ID,
  and idempotently debits `provider_clearing:flutterwave:NGN` / credits the
  user's pending NGN wallet (`flutterwave:virtual_account_deposit:<deposit_id>`).
  Reusable accounts can receive many deposits; duplicate/parallel deliveries
  credit once. Pending/errored verification retries; currency, amount/account
  mismatches fail the event without credit; inactive accounts are ignored; and
  failed/cancelled verified transfers are processed without credit. No provider
  fees are netted.

### Wallet top-up checkout (Phase 4)

Authenticated wallet top-up flow in the user's single base currency using
Flutterwave Standard Checkout and the existing verified webhook credit path:

| Method | Path | Purpose |
|---|---|---|
| `POST` | `/api/v1/wallet/deposits/payment-intents` | Create a pending top-up intent. Body: `{"amount_minor":10000,"currency":"NGN"}` (`currency` defaults to and must match the user's base wallet currency; `amount_minor` must be between `100` and `1000000000`). Optional `Idempotency-Key` header replays the same intent for identical parameters (`200`) and returns `409` if reused with different amount/currency. Legacy alias: `/api/v1/wallet/payment-intents` |
| `GET` | `/api/v1/wallet/deposits/payment-intents` | List the authenticated user's top-up payment intents newest first (`limit`, `offset`). Legacy alias: `/api/v1/wallet/payment-intents` |
| `POST` | `/api/v1/wallet/deposits/payment-intents/:id/checkout` | Initialize or reuse the Flutterwave hosted checkout link for the authenticated user's payable intent. Returns `200` with `checkout_url`; repeating returns the same stored link without another provider call. Concurrent initialization or non-payable intents return `409`; disabled/invalid config returns `503`; provider failure returns `502` and leaves the intent pending for retry. Legacy alias: `/api/v1/wallet/payment-intents/:id/checkout` |
| `GET` | `/api/v1/wallet/deposits/payment-intents/:id` | Poll one owned intent's status, provider transaction details, and stored `checkout_url`. Legacy alias: `/api/v1/wallet/payment-intents/:id` |

- Intent creation is server-authoritative and never calls Flutterwave; `tx_ref`
  is generated as `top1-topup-<intent_id>`. Initialization calls
  `POST /v3/payments` with the exact minor-unit amount converted to a decimal
  major-unit JSON number, requested currency, customer email/name/phone, customizations,
  metadata, and `FLUTTERWAVE_REDIRECT_URL` (default
  `APP_URL/wallet/topup/complete`).
- Checkout initialization is claimed atomically per intent and stores
  `checkout_url` / `checkout_initialized_at`; the link is immutable once stored.
  Failed initialization records a truncated error for retry, and a stale
  in-progress claim can be reclaimed after two minutes.
- After the user pays on Flutterwave, the standard `charge.completed` webhook is
  re-verified against `GET /transactions/:id/verify`, then the existing intent
  flow marks the intent `succeeded`, posts the pending wallet credit in the
  intent currency (`flutterwave:charge:intent:<intent_id>`), and immediately
  settles pending → available (`flutterwave:settle:intent:<intent_id>`) with no
  fee netting. Verified failures/cancellations mark the intent failed;
  mismatches never credit.

### Campaign escrow and creator awards (Phase 5)

Authenticated campaign routes (`currency` defaults to and must match the owner's
single base wallet currency; `budget_minor` 100 to 1000000000):

| Method | Path | Purpose |
|---|---|---|
| `POST` | `/api/v1/campaigns` | Create a draft campaign owned by the caller |
| `GET` | `/api/v1/campaigns` | List owned campaigns (`limit`, `offset`) |
| `GET` | `/api/v1/campaigns/:id` | Get an owned campaign with funded/allocated/refunded minor totals |
| `POST` | `/api/v1/campaigns/:id/fund` | Move the full budget from the owner's available wallet into the campaign's ledger escrow account and mark it active. Idempotent once active; insufficient available balance returns `400` |
| `POST` | `/api/v1/campaigns/:id/close` | Close a draft campaign or refund unallocated escrow to the owner's available wallet. Idempotent; active campaigns with pending awards return `409` |
| `GET` | `/api/v1/campaigns/:id/awards` | List awards released from an owned campaign |

Admin-only award route (`ADMIN_USER_IDS` required):

| Method | Path | Purpose |
|---|---|---|
| `POST` | `/api/v1/admin/campaigns/:id/awards` | Body: `{"creator_user_id":"…","amount_minor":100000}`. Atomically reserves allocation against the campaign budget, debits campaign escrow, credits the creator's available wallet, and records a durable award. Optional `Idempotency-Key` replays the released award (`200`) and returns `409` on conflicting parameters |

Ledger keys: `campaign:fund:<campaign_id>`, `campaign:award:<award_id>`,
`campaign:refund:<campaign_id>`. Escrow is per campaign/currency under account
type `campaign_reserve`; failed award posting releases the allocation and
marks the award failed.

### Payouts (Phase 6)

Payouts are **off by default** (`PAYOUTS_ENABLED=false`) and remain gated until
Flutterwave transfer access and corridor approvals are confirmed. When enabled,
corridors come from `PAYOUT_CORRIDORS` (for example
`NGN_BANK,USD_BANK,GHS_BANK,GHS_STABLECOIN`). Corridor prefix must match the
**source wallet base currency**, not the destination: a GHS wallet paying a
GHS, NGN, or USD bank account uses `GHS_BANK`; paying a USDT/USDC wallet uses
`GHS_STABLECOIN`. If `corridor` is omitted, Top1 infers `<wallet>_BANK` or
`<wallet>_STABLECOIN`. Corridors containing `STABLECOIN` also require
`PAYOUT_STABLECOIN_ENABLED=true`. Payouts require a valid
`PAYMENTS_ENCRYPTION_KEY`.

| Method | Path | Purpose |
|---|---|---|
| `POST` | `/api/v1/wallet/withdrawals/quote` | Body: `destination_currency`, optional `destination_type` (`bank`/`crypto`), `destination_amount_minor`, optional `currency`. Returns explicit source debit, FX rate, provider fee, recipient amount, and for USDT/USDC the conversion amount + conversion fee |
| `POST` | `/api/v1/wallet/withdrawals` | Body: for same-currency bank payouts `amount_minor`, `currency`, `corridor`, `account_bank`, `account_number`, `account_name`, optional `meta`; for cross-currency fiat and USDT/USDC payouts supply `destination_currency`, `destination_type`, and `destination_amount_minor` (source debit is calculated from the quote). Reserves the source debit from available wallet into `payout_pending`, then calls Flutterwave `POST /v3/transfers`. Optional `Idempotency-Key` replays (`200`), conflicting reuse returns `409`. Returns `503` when disabled/not configured, `400` for insufficient balance or invalid beneficiary, `502` for provider errors |
| `GET` | `/api/v1/wallet/withdrawals` | List own payouts (`limit`, `offset`); account numbers/wallet addresses always masked as `****last4` |
| `GET` | `/api/v1/wallet/withdrawals/:id` | Get one owned payout with destination details and explicit conversion/payout fees |
| `POST` | `/api/v1/wallet/withdrawals/:id/refresh` | Verify processing payouts/conversion legs with Flutterwave `GET /v3/transfers/:id` and apply paid/failed state; failed payouts retry any missing reservation release |

Legacy aliases remain available at `/api/v1/wallet/payouts`, `/api/v1/wallet/payouts/quote`, `/api/v1/wallet/payouts/:id`, and `/api/v1/wallet/payouts/:id/refresh`.

- Beneficiary account numbers and beneficiary `meta` are encrypted at rest
  (never returned/logged) and only the last four digits of the account number
  are exposed. Provider errors are redacted so account numbers do not enter
  logs or failure reasons.
- **NGN_BANK:** `account_bank` + numeric `account_number` (6-20 digits).
- **USD_BANK:**
  - *International USD:* omit `account_bank`; supply `account_name` and
    `meta` with `routing_number`, `swift_code`, `bank_name`, `account_type`
    (`checking` or `depository`), `beneficiary_address`, `postal_code`,
    `street_number`, and `street_name` (optional email/mobile/address fields
    are passed through).
  - *Nigerian USD domiciliary:* supply the bank code in `account_bank` and a
    6-20 digit account number; optional bank-specific `meta` fields are passed
    through as a single-object Flutterwave `meta` array.
- **Cross-currency fiat payouts:** supply `destination_currency` (different
  fiat currency) and `destination_amount_minor`; Top1 quotes `GET /v3/transfers/rates`
  and `GET /v3/transfers/fee`, reserves the quoted source wallet amount, and
  sends `debit_currency` with the payout transfer. Provider fees are recorded
  explicitly in `fee_minor`/`fee_currency`; Top1 does not silently net them
  from creator earnings or campaign budgets.
- **USDT/USDC stablecoin payouts:** supply `destination_currency` `USDT` or
  `USDC`, `destination_type: "crypto"`, `destination_amount_minor`,
  `account_bank` one of `POLYGON`, `SOLANA`, `ETHEREUM`, `BASE`, and the
  external wallet address in `account_number` (no native SOL/RLUSD). Requires
  `PAYOUT_STABLECOIN_ENABLED=true`, a corridor containing `STABLECOIN`
  matching the base currency (e.g. `NGN_STABLECOIN`), and
  `FLUTTERWAVE_MERCHANT_ID`. The payout is a durable two-leg flow:
  1. quote conversion fee + stablecoin payout fee and reserve the quoted base
     fiat debit in `payout_pending`;
  2. convert fiat → USDT/USDC via Flutterwave `POST /v3/transfers` with
     `account_bank: "flutterwave"` and the merchant ID (`conversion_transfer_id`);
  3. on verified conversion success, initiate the external-wallet stablecoin
     transfer (`provider_transfer_id`) and complete the payout idempotently from
     webhooks/worker reconciliation.
  Conversion amounts/fees are stored on the payout (`conversion_amount_minor`,
  `conversion_fee_minor`, `conversion_fee_currency`) and final transfer fees in
  `fee_minor`/`fee_currency`.
- **Flutterwave transfer testing (test mode only):** Flutterwave test bank
  accounts are Access Bank (`044`) with account numbers `0690000031` through
  `0690000041` (blacklisted failure account `0690000036` returns `400`). By
  default test transfers stay `PENDING`; a reference ending in `_PMCK` mocks
  success after 10 minutes, `_PMCK_ST_F` mocks failure, and appending `DU_<n>`
  changes the delay (`_PMCKDU_1` succeeds after ~1 minute). Set
  `PAYOUT_REFERENCE_SUFFIX=_PMCKDU_1` in local `.env` to make created payout
  references test-mock success after ~1 minute; leave it empty in production.
  Flutterwave dashboard must have Transfers via API enabled and the caller IP
  whitelisted.
- Successful payouts post `payout:complete:<payout_id>`: debit
  `payout_pending` for the payout amount, debit `provider_fee_expense` for any
  provider fee (Top1 bears the fee explicitly, never netted from the payout),
  and credit Flutterwave clearing for amount + fee.
- Provider rejection/failed verification posts `payout:release:<payout_id>`:
  debit `payout_pending` and credit the user's available wallet. Insufficient
  available balance fails before reservation and never calls the provider.
- Processing payouts update automatically from `transfer.completed` webhooks
  (verified via `GET /v3/transfers/:id`) and from a worker reconciliation sweep
  every 30 seconds for stale processing payouts (webhook fallback). The user and
  admin refresh endpoints remain as immediate on-demand reconciliation.
- Provider transfer responses are parsed tolerantly for fractional fees (e.g.
  `40.325`), rounding fees half-up to integer minor units for the explicit
  `provider_fee_expense` posting. Ambiguous provider outcomes (timeout/5xx/2xx
  decode failure) do not release reserved funds; the payout stays `processing`
  with the error recorded for review. Definite 4xx rejections and verified
  `FAILED` transfers release the reservation back to available balance.

### USDT/USDC funding and conversions (Phase 8)

External stablecoin deposits use Flutterwave's merchant-level inbound USDT/USDC
addresses (shared per merchant, not per user). Top1 attributes a deposit to a
user by verifying the submitted on-chain transaction hash/reference and amount
against Flutterwave's `GET /v3/wallet/statement` before any credit is posted.
Only **USDT and USDC** are enabled (RLUSD is rejected; Solana is only a network
for USDT/USDC, never a native asset). Legacy aliases remain available at
`/api/v1/wallet/crypto-deposit-addresses`, `/api/v1/wallet/crypto-deposits*`,
and `/api/v1/wallet/conversions*`.

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/api/v1/wallet/deposits` | Unified deposits feed merging fiat top-up intents, NGN virtual-account deposits, and external USDT/USDC deposits newest first (`limit`, `offset`) |
| `GET` | `/api/v1/wallet/deposits/crypto-addresses` | Returns `enabled`, live merchant inbound USDT/USDC addresses by network, and convertible fiat list for the user's base wallet currency. Requires `STABLECOIN_FUNDING_ENABLED=true`, Flutterwave credentials, and `FLUTTERWAVE_MERCHANT_ID` |
| `POST` | `/api/v1/wallet/deposits/crypto` | Body: `coin` (`USDT`/`USDC`), `network` (e.g. `POLYGON`), `tx_hash`, optional `amount_minor` (must match statement amount if supplied). Verifies the credit against the wallet statement, records the deposit idempotently, and starts an automatic stablecoin → base fiat conversion. `200` replays the same user's deposit; another user claiming the same tx returns `409` |
| `GET` | `/api/v1/wallet/deposits/crypto` | List own verified crypto deposits with linked conversion status |
| `GET` | `/api/v1/wallet/deposits/crypto/:id` | Get one owned crypto deposit and conversion |
| `GET` | `/api/v1/wallet/deposits/conversions` | List own wallet conversions with explicit provider fees |
| `GET` | `/api/v1/wallet/deposits/conversions/:id` | Get one owned conversion |
| `POST` | `/api/v1/wallet/deposits/conversions/:id/refresh` | Manual reconciliation fallback against Flutterwave `GET /v3/transfers/:id` |

Deposit conversions are durable `wallet_conversions` rows
(`provider_reference = top1-convert-<id><PAYOUT_REFERENCE_SUFFIX>`) using a
Flutterwave conversion transfer (`debit_currency` = stablecoin, `currency` =
base fiat). On verified `transfer.completed` success (webhook) or worker
reconciliation, Top1 posts `conversion:complete:<conversion_id>`: debit
`provider_clearing:flutterwave:<base fiat>` and credit the user's available
wallet for the converted amount, stores the explicit stablecoin conversion fee
(`fee_minor`/`fee_currency`) on the conversion, and marks the deposit credited.
Failed conversions mark the deposit failed; duplicate webhooks/concurrent
reconciliation are idempotent.

### Finance operations (Phase 7)

Admin-only routes (require `ADMIN_USER_IDS`):

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/api/v1/admin/payments/intents` | Paginated payment intents (`status`, `limit`, `offset`) |
| `GET` | `/api/v1/admin/payments/webhooks` | Paginated webhook deliveries (`status`, `limit`, `offset`) |
| `GET` | `/api/v1/admin/payments/summary` | Status counts for intents/webhooks/payouts plus ledger balance totals grouped by account type and currency |
| `GET` | `/api/v1/admin/payouts` | Paginated payouts (`status`, `limit`, `offset`) |
| `POST` | `/api/v1/admin/payouts/:id/refresh` | Reconcile any payout against Flutterwave Transfers |
| `POST` | `/api/v1/admin/campaigns/:id/awards` | Release campaign escrow funds to a creator (see Phase 5) |

### Creator onboarding

Authenticated creator routes:

| Method | Path | Purpose |
|---|---|---|
| POST | `/api/v1/creators/onboarding` | Create the creator profile, social accounts and audience in `pending_review`, then queue the review acknowledgement email |
| GET | `/api/v1/creators/me` | Fetch the authenticated user's creator profile, social accounts, availability and preferences |

Onboarding ignores `bio` and `city`; those stay nullable in `profiles` for dashboard edits later. Availability and collaboration preferences are created with defaults by the database and can be changed from the dashboard after review.

### Creator review pipeline

Onboarding creates a `creator_reviews` row in `fetching` and enqueues a
`creator:enrich` task. The worker fetches each social account's public profile
and latest 3 posts from SocialLens (`GET /v1/profile`, `GET /v1/profile-posts`),
stores per-account signals on the review, updates `creator_social_accounts`
metrics (`metrics_source = 'sociallens'`), and scores the creator 0-100:

- Followers: 40 points (log-scaled 100 -> 10M)
- Average views of latest 3 posts with non-null views: 40 points (log-scaled 10 -> 10M)
- Engagement rate: 20 points (0% -> 10%+)

Tier comes from the largest verified account: `nano` (<10k), `micro` (10k-<100k),
`mid` (100k-<500k), `macro` (500k-<1M), `mega` (>=1M).

If every social account is public, has a follower count and exposes at least one
measurable recent post, the review enters `pending_review` and gets an
`auto_decide_at` deadline (`fetched_at + CREATOR_REVIEW_AUTO_DECIDE_MINUTES`).
At the deadline, an automatic decision approves when the score is at least
`CREATOR_AUTO_APPROVE_MIN_SCORE` and rejects otherwise. Any missing, private or
failed account (or a `402` credits-exhausted response) stops auto-decision and
moves the review to `needs_manual_review`. Transient provider errors are retried
without re-fetching accounts already stored on the review. A worker sweeper
runs every 5 minutes to enqueue overdue decisions and stale `fetching` reviews.

Approved reviews set `profiles.status = 'active'`; rejected reviews set it to
`archived`. The review row records the decision, source (`human`/`auto`),
reason and admin. Decision emails are queued for both outcomes.

Admin routes require a bearer token whose user ID is listed in `ADMIN_USER_IDS`:

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/admin/creator-reviews` | Review queue (`status`, `limit`, `offset`); pending reviews ordered by deadline first |
| GET | `/api/v1/admin/creator-reviews/:id` | Review detail with signals, profile summary and social accounts |
| POST | `/api/v1/admin/creator-reviews/:id/approve` | Approve a `pending_review`/`needs_manual_review` review (optional `reason`) |
| POST | `/api/v1/admin/creator-reviews/:id/reject` | Reject a review (`reason` required); emails the reason |

Creator-review detail and decision responses expose `signals.accounts` as a
deterministically sorted array (not the internal UUID-keyed storage map).

### Business onboarding

Authenticated business routes:

| Method | Path | Purpose |
|---|---|---|
| POST | `/api/v1/businesses/onboarding` | Create a business profile, keep it active at Tier 1, and queue the acknowledgement email |
| GET | `/api/v1/businesses` | List every business the authenticated user owns or is an active member of |
| GET | `/api/v1/businesses/:id` | Fetch one business the user owns or is an active member of |

A user may own multiple businesses, so there is no one-business-per-user constraint.
The onboarding request accepts `display_name`, `country`, `timezone`, `industry`,
`company_size`, `goals`, and `target_audience` as required fields, with city,
description, website, contact role, and preferred platforms/niches/formats optional.
Campaign budget is collected when a campaign is created, not during onboarding.

Business tiers:

| Tier | Meaning | Status |
|---|---|---|
| 1 | Onboarded and active | Onboarding |
| 2 | Representative identity verified | Didit hosted KYC, webhook-driven |
| 3 | Business / legal entity verified | Didit hosted KYB (registry), webhook-driven |

Onboarding always assigns Tier 1. Tier 2 verifies an authorized representative;
Tier 3 verifies the legal entity against its official company registry through
Didit's hosted KYB flow. Tier 3 requires Tier 2 first.

### Profiles

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/profile` | Every creator and business profile owned by or shared with the user, newest first, with tier state |

Business entries carry `business.verification_tier`, `representative_verified_at`,
`representative_kyc_expires_at`, `representative_verified_by`, `representative_role`,
`member_role`, the latest `representative_verification` attempt, and a `next_step`
hint (`start_representative_verification`, `resume_representative_verification`, or
`business_verification`).

### Representative identity verification (Tier 2)

Tier 2 verifies an authorized representative of the business (not necessarily its
founder). Today the creator is recorded as the business's `owner` member; the
`business_members` table is the foundation for inviting other roles later. Didit's
hosted flow captures the document and liveness data; Top1 never receives or stores
document images, and collects only explicit consent.

| Method | Path | Purpose |
|---|---|---|
| POST | `/api/v1/businesses/:id/verifications/representative/session` | Create (or reuse) a hosted Didit session. Body: `{ "consent": true }` |
| GET | `/api/v1/businesses/:id/verifications/representative` | Latest attempt: status, masked decision summary, timestamps |
| POST | `/api/v1/businesses/:id/verifications/representative/refresh` | Pull the decision from Didit and apply it (webhook fallback) |
| POST | `/api/v1/webhooks/didit` | Public Didit `status.updated` webhook (HMAC-authenticated) |

The `/verifications/owner`, `/verifications/owner/refresh`, and
`/verifications/owner/session` paths remain as aliases of the representative routes.

Roles: `owner`, `admin`, `cfo`, `cto`, `legal`, and `finance` may represent the
business for tier-2 verification (`403` otherwise); `marketing` and `employee` are
view-only. The creator is inserted as an active `owner` member when the business is
created, and verified businesses record who verified them
(`representative_verified_by`, `representative_role`).

Behaviour:

- Consent is required and its timestamp is stored server-side before Didit is called.
- One approved KYC covers every business the same user is authorized to represent:
  starting verification on a second business reuses the approval, returns `200` with
  `reused: true`, and creates no new Didit session or charge.
- A live attempt is reused while its hosted URL is younger than 7 days.
- `Approved` upgrades the business with a monotonic write
  (`verification_tier < 2 → 2`), records the verifying member, and queues the approval
  email. `Declined` and `Resubmitted` queue their own emails. Emails are delivered
  asynchronously by the worker and deduplicated by `email_deliveries`.
- Verifications do not expire in this version. `representative_kyc_expires_at`
  mirrors the document expiry for display only.
- Missing Didit credentials never block startup: session creation answers `503`
  and the webhook answers `503` so Didit retries.

### Business verification (Tier 3)

Tier 3 verifies the legal entity (company name and registration number against
the official registry via Didit KYB, Lite/basic tier). It is per business, not
reused across businesses, and requires Tier 2 first. The initiator must be an
`owner`, `admin`, `cfo`, `legal`, or `finance` member. Didit collects the company
details in the hosted flow; Top1 stores only consent and the registry summary
(legal name, registration number, country, registry status).

| Method | Path | Purpose |
|---|---|---|
| POST | `/api/v1/businesses/:id/verifications/business/session` | Create (or reuse a live) hosted Didit KYB session. Body: `{ "consent": true }` |
| GET | `/api/v1/businesses/:id/verifications/business` | Latest attempt: status, registry summary, timestamps |
| POST | `/api/v1/businesses/:id/verifications/business/refresh` | Pull the decision from Didit and apply it (webhook fallback) |

- `Approved` upgrades the business with a monotonic write
  (`verification_tier < 3 → 3`), records `business_verified_by`,
  `business_verified_role`, `business_legal_name`, `business_registration_number`,
  `business_registry_country`, and `business_registry_status`, then queues the
  approval email. `Declined` and `Resubmitted` queue their own emails and never
  lower an existing Tier 2.
- Tier 3 approval is sticky, like Tier 2.
- A live attempt is reused while its hosted URL is younger than 7 days.
- `GET /api/v1/businesses/:id` and `/profile` expose the tier-3 provenance and
  the latest `business_verification` attempt; `next_step` is `business_verification`
  (or `resume_business_verification`) at Tier 2 and `none` once Tier 3 is approved.

Webhook routing: the single `/webhooks/didit` destination serves both tiers. The
provider session id is looked up in `representative_verifications` first, then
`business_verifications`; when a delivery omits it, `metadata.tier` (`2` or `3`)
plus `metadata.business_profile_id` selects the latest attempt, with the
`vendor_data` match enforced.

Webhook security: Didit signs the canonical JSON body (sorted keys, whole floats
shortened, no HTML escaping). The API verifies `X-Signature-V2` with
`DIDIT_WEBHOOK_SECRET`, enforces the signed `timestamp` within 300 seconds, stores
`event_id` in `didit_webhook_events` (`ON CONFLICT DO NOTHING`) so retries are
no-ops, then dispatches on the case-sensitive status literal.

To register the destination (once per environment):

```bash
curl -X POST https://verification.didit.me/v3/webhook/destinations/ \
  -H "x-api-key: $DIDIT_API_KEY" -H 'Content-Type: application/json' \
  -d '{"label":"Top1 API","url":"https://api.example.com/api/v1/webhooks/didit",
       "webhook_version":"v3","subscribed_events":["status.updated"]}'
```

Copy the returned `secret_shared_key` into `DIDIT_WEBHOOK_SECRET` and restart the API.
In sandbox, force an outcome with
`POST /v3/session/{session_id}/simulate/` (`{"new_status":"Approved"}`).

### Production image

The default Dockerfile target is a small non-root runtime image:

```bash
docker build --target runtime -t top1-backend:latest .
docker run --env-file .env top1-backend:latest          # API
docker run --env-file .env top1-backend:latest worker   # worker
```

Set `APP_ENV=production` and provide real `JWT_SECRET`, `OTP_SECRET`, database, Redis,
SMTP, and CORS values.

## Local (non-Docker) workflow

```bash
make dev          # API + worker with Air
make migrate-up   # apply migrations
make swagger      # regenerate docs
make test         # unit tests
```

The local `.env` points at the Docker services on `127.0.0.1` when the containers are
running. Stop the compose `api`/`worker` first (or change `PORT`) to free port 8000.
