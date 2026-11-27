package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"
	"whale/internal/applog"

	"whale/internal/domain"
)

type Event struct {
	Type    string `json:"type"`
	Deposit struct {
		ID          string `json:"id"`
		Chain       string `json:"chain"`
		TxHash      string `json:"txHash"`
		LogIndex    int    `json:"logIndex"`
		From        string `json:"from"`
		To          string `json:"to"`
		Asset       string `json:"asset"`
		AmountRaw   string `json:"amountRaw"`
		BlockNumber int64  `json:"blockNumber"`
		BlockHash   string `json:"blockHash"`
		Status      string `json:"status"`
	} `json:"deposit"`
}

func Deposit(ctx context.Context, webhookURL, eventType string, row domain.DepositRow) {
	if webhookURL == "" {
		return
	}
	var ev Event
	ev.Type = eventType
	ev.Deposit.ID = row.ID
	ev.Deposit.Chain = row.Chain
	ev.Deposit.TxHash = row.TxHash
	ev.Deposit.LogIndex = row.LogIndex
	ev.Deposit.From = row.FromAddress
	ev.Deposit.To = row.ToAddress
	ev.Deposit.Asset = row.Asset
	ev.Deposit.AmountRaw = row.AmountRaw
	ev.Deposit.BlockNumber = row.BlockNumber
	ev.Deposit.BlockHash = row.BlockHash
	ev.Deposit.Status = string(row.Status)
	body, err := json.Marshal(ev)
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 10 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		applog.Warn("notify.error", "id", row.ID, "error", err)
		return
	}
	res.Body.Close()
	if res.StatusCode >= 300 {
		applog.Warn("notify.failed", "id", row.ID, "status", res.StatusCode)
	}
}
