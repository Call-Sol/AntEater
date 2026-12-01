package confirm

import (
	"context"
	"strings"
	"time"
	"whale/internal/applog"

	"whale/internal/config"
	"whale/internal/domain"
	"whale/internal/evm"
	"whale/internal/notify"
	"whale/internal/solana"
	"whale/internal/store"
)

func DecideStatus(status domain.Status, head, blockNumber uint64, storedHash string, chainHash *string, confirmations, finalized int) domain.Status {
	// A missing hash means the lookup failed. Keep the current status until a real block is returned.
	if chainHash == nil || *chainHash == "" {
		return status
	}
	if !strings.EqualFold(*chainHash, storedHash) {
		return domain.StatusReorged
	}
	depth := uint64(0)
	if head >= blockNumber {
		depth = head - blockNumber
	}
	next := domain.StatusSeen
	if depth >= uint64(finalized) {
		next = domain.StatusFinalized
	} else if depth >= uint64(confirmations) {
		next = domain.StatusConfirmed
	}
	if next.Rank() < status.Rank() && status != domain.StatusReorged {
		return status
	}
	return next
}

func DecideSolanaStatus(status domain.Status, storedSlot uint64, sig *solana.SigStatus) domain.Status {
	// A null signature status is "not found yet" as well as "dropped". Do not reorg without a slot.
	if sig == nil {
		return status
	}
	if sig.Slot != nil && *sig.Slot != storedSlot {
		return domain.StatusReorged
	}
	if sig.ConfirmationStatus == nil {
		return status
	}
	next := domain.StatusSeen
	switch *sig.ConfirmationStatus {
	case "finalized":
		next = domain.StatusFinalized
	case "confirmed":
		next = domain.StatusConfirmed
	}
	if next.Rank() < status.Rank() && status != domain.StatusReorged {
		return status
	}
	return next
}

// solanaAmountGate checks a stored deposit against the credit read from getTransaction.
// A nil credit means the loaded transaction has no such transfer.
// A different amount is returned so the caller can store it and skip promotion this tick.
func solanaAmountGate(row domain.DepositRow, credit *domain.Deposit) (corrected *domain.Deposit, reorg bool) {
	if credit == nil || credit.To != row.ToAddress || credit.Asset != row.Asset {
		return nil, true
	}
	if credit.AmountRaw != row.AmountRaw {
		return credit, false
	}
	return nil, false
}

func ShouldCredit(previous, next domain.Status, creditOn config.CreditOn) bool {
	if previous == domain.StatusReorged {
		return false
	}
	if next != domain.Status(creditOn) && next != domain.StatusFinalized {
		return false
	}
	if creditOn == config.CreditOnConfirmed {
		return previous == domain.StatusSeen
	}
	return previous == domain.StatusSeen || previous == domain.StatusConfirmed
}

func Run(ctx context.Context, cfg *config.Config, db *store.DB, poll time.Duration) {
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		for _, chain := range cfg.Enabled() {
			var err error
			if chain.Family == config.FamilyEVM {
				err = confirmEVM(ctx, cfg, db, chain)
			} else {
				err = confirmSolana(ctx, cfg, db, chain)
			}
			if err != nil {
				applog.Error("confirm.error", "chain", chain.ID, "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func confirmEVM(ctx context.Context, cfg *config.Config, db *store.DB, chain config.Chain) error {
	err := confirmEVMChain(ctx, cfg, db, chain)
	return finishCredits(ctx, cfg, db, chain.ID, err)
}

func confirmEVMChain(ctx context.Context, cfg *config.Config, db *store.DB, chain config.Chain) error {
	client := evm.NewClient(chain.RPCURL)
	head, err := client.BlockNumber(ctx)
	if err != nil {
		return err
	}
	open, err := db.ListOpenDeposits(ctx, chain.ID)
	if err != nil || len(open) == 0 {
		return err
	}
	hashCache := map[int64]*string{}
	unavailable := map[int64]struct{}{}
	for _, row := range open {
		if _, skip := unavailable[row.BlockNumber]; skip {
			continue
		}
		if _, ok := hashCache[row.BlockNumber]; !ok {
			block, err := client.GetBlock(ctx, uint64(row.BlockNumber), false)
			if err != nil {
				unavailable[row.BlockNumber] = struct{}{}
				applog.Warn("confirm.block.unavailable", "chain", chain.ID, "block", row.BlockNumber, "error", err)
				continue
			}
			h := block.Hash
			hashCache[row.BlockNumber] = &h
		}
		next := DecideStatus(row.Status, head, uint64(row.BlockNumber), row.BlockHash, hashCache[row.BlockNumber], chain.Confirmations, chain.FinalizedConfirmations)
		if err := applyStatus(ctx, cfg, db, row, next); err != nil {
			return err
		}
	}
	return nil
}

func confirmSolana(ctx context.Context, cfg *config.Config, db *store.DB, chain config.Chain) error {
	err := confirmSolanaChain(ctx, cfg, db, chain)
	return finishCredits(ctx, cfg, db, chain.ID, err)
}

func confirmSolanaChain(ctx context.Context, cfg *config.Config, db *store.DB, chain config.Chain) error {
	if chain.RPCURL == "" {
		return nil
	}
	client := solana.NewClient(chain.RPCURL)
	open, err := db.ListOpenDeposits(ctx, chain.ID)
	if err != nil || len(open) == 0 {
		return err
	}
	sigs := make([]string, len(open))
	for i, row := range open {
		sigs[i] = row.TxHash
	}
	statuses, err := client.SignatureStatuses(ctx, sigs)
	if err != nil {
		return err
	}
	type fetchedTx struct {
		view *solana.TxView
		err  error
	}
	txBySig := map[string]fetchedTx{}
	for i, row := range open {
		fetched, ok := txBySig[row.TxHash]
		if !ok {
			view, err := client.Transaction(ctx, row.TxHash)
			fetched = fetchedTx{view: view, err: err}
			txBySig[row.TxHash] = fetched
		}
		if fetched.err != nil {
			applog.Warn("confirm.solana.tx", "signature", row.TxHash, "error", fetched.err)
			continue
		}
		var credit *domain.Deposit
		if fetched.view != nil {
			credit = solana.CreditFor(chain.ID, *fetched.view, row.ToAddress, row.Asset)
		}
		corrected, reorg := solanaAmountGate(row, credit)
		if reorg {
			if err := applyStatus(ctx, cfg, db, row, domain.StatusReorged); err != nil {
				return err
			}
			continue
		}
		if corrected != nil {
			if _, _, err := db.UpsertDeposit(ctx, *corrected); err != nil {
				return err
			}
			applog.Info("confirm.solana.amount", "id", row.ID, "signature", row.TxHash, "stored", row.AmountRaw, "amount", corrected.AmountRaw)
			continue
		}
		var st *solana.SigStatus
		if i < len(statuses) {
			st = statuses[i]
		}
		next := DecideSolanaStatus(row.Status, uint64(row.BlockNumber), st)
		if err := applyStatus(ctx, cfg, db, row, next); err != nil {
			return err
		}
	}
	return nil
}

func applyStatus(ctx context.Context, cfg *config.Config, db *store.DB, row domain.DepositRow, next domain.Status) error {
	if next == row.Status {
		return nil
	}
	credit := ShouldCredit(row.Status, next, cfg.CreditOn)
	wasCredited := row.CreditedAt != nil
	updated, err := db.UpdateDepositStatus(ctx, row.ID, next)
	if err != nil || updated == nil {
		return err
	}
	applog.Info("deposit.status", "id", row.ID, "chain", row.Chain, "from", row.Status, "to", next, "credit_due", credit)
	if next == domain.StatusReorged && wasCredited {
		if err := notify.Deposit(ctx, cfg.CreditWebhookURL, "deposit.reorged", *updated); err != nil {
			applog.Warn("notify.reorg", "id", row.ID, "error", err)
		}
	}
	return nil
}

func creditStatuses(creditOn config.CreditOn) []string {
	if creditOn == config.CreditOnFinalized {
		return []string{string(domain.StatusFinalized)}
	}
	return []string{string(domain.StatusConfirmed), string(domain.StatusFinalized)}
}

func finishCredits(ctx context.Context, cfg *config.Config, db *store.DB, chain string, chainErr error) error {
	if err := retryCredits(ctx, cfg, db, chain); err != nil {
		applog.Error("notify.credit.list", "chain", chain, "error", err)
		if chainErr == nil {
			return err
		}
	}
	return chainErr
}

func retryCredits(ctx context.Context, cfg *config.Config, db *store.DB, chain string) error {
	rows, err := db.ListUncredited(ctx, chain, creditStatuses(cfg.CreditOn))
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := deliverCredit(ctx, cfg.CreditWebhookURL, row, db.MarkCredited); err != nil {
			applog.Warn("notify.credit", "id", row.ID, "chain", chain, "error", err)
			continue
		}
		applog.Info("deposit.credited", "id", row.ID, "chain", chain)
	}
	return nil
}

// deliverCredit posts deposit.credited and marks the row only after success.
// An empty webhook URL marks the row without a request.
func deliverCredit(ctx context.Context, webhookURL string, row domain.DepositRow, mark func(context.Context, string) error) error {
	if webhookURL != "" {
		if err := notify.Deposit(ctx, webhookURL, "deposit.credited", row); err != nil {
			return err
		}
	}
	return mark(ctx, row.ID)
}
