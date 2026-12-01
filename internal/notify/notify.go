package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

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

func Deposit(ctx context.Context, webhookURL, eventType string, row domain.DepositRow) error {
	if webhookURL == "" {
		return nil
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
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 10 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("webhook status %d", res.StatusCode)
	}
	return nil
}
