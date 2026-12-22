package models

type PaymentIntentListResponse struct {
	PaymentIntents []PaymentIntent `json:"payment_intents"`
	Limit          int             `json:"limit"`
	Offset         int             `json:"offset"`
}

type WebhookEventListResponse struct {
	Webhooks []FlutterwaveWebhookEvent `json:"webhooks"`
	Limit    int                       `json:"limit"`
	Offset   int                       `json:"offset"`
}

type LedgerAccountBalanceSummary struct {
	AccountType       string `json:"account_type"`
	Currency          string `json:"currency"`
	AccountCount      int64  `json:"account_count"`
	TotalBalanceMinor int64  `json:"total_balance_minor"`
}

type FinanceSummary struct {
	PaymentIntentsByStatus map[string]int64              `json:"payment_intents_by_status"`
	WebhookEventsByStatus  map[string]int64              `json:"webhook_events_by_status"`
	PayoutsByStatus        map[string]int64              `json:"payouts_by_status"`
	LedgerBalances         []LedgerAccountBalanceSummary `json:"ledger_balances"`
}
