package solana

import (
	"math/big"
	"strconv"

	"whale/internal/config"
	"whale/internal/domain"
	"whale/internal/logindex"
)

type TokenBalance struct {
	AccountIndex int
	Mint         string
	Owner        string
	Amount       string
}

type TxView struct {
	Signature         string
	Slot              uint64
	AccountKeys       []string
	PreBalances       []uint64
	PostBalances      []uint64
	Fee               uint64
	PreTokenBalances  []TokenBalance
	PostTokenBalances []TokenBalance
}

func DepositsFromTx(chain string, tx TxView, watched, mints map[string]struct{}) []domain.Deposit {
	out := nativeCredits(chain, tx, watched)
	out = append(out, splCredits(chain, tx, watched, mints)...)
	return out
}

// CreditFor returns the chain balance delta for one recipient and asset.
// The watched set is not consulted: confirmation uses this to check a stored row.
func CreditFor(chain string, tx TxView, to, asset string) *domain.Deposit {
	if to == "" || asset == "" {
		return nil
	}
	watched := map[string]struct{}{to: {}}
	var found []domain.Deposit
	if asset == config.NativeAsset {
		found = nativeCredits(chain, tx, watched)
	} else {
		found = splCredits(chain, tx, watched, map[string]struct{}{asset: {}})
	}
	for i := range found {
		if found[i].To == to && found[i].Asset == asset {
			return &found[i]
		}
	}
	return nil
}

func nativeCredits(chain string, tx TxView, watched map[string]struct{}) []domain.Deposit {
	var out []domain.Deposit
	for i, address := range tx.AccountKeys {
		if _, ok := watched[address]; !ok {
			continue
		}
		pre, post := uint64(0), uint64(0)
		if i < len(tx.PreBalances) {
			pre = tx.PreBalances[i]
		}
		if i < len(tx.PostBalances) {
			post = tx.PostBalances[i]
		}
		var fee uint64
		if i == 0 {
			fee = tx.Fee
		}
		if post+fee <= pre {
			continue
		}
		delta := post + fee - pre
		out = append(out, domain.Deposit{
			Chain:       chain,
			TxHash:      tx.Signature,
			LogIndex:    logindex.StableLogIndex("native", address),
			From:        nativeSender(tx, i),
			To:          address,
			Asset:       config.NativeAsset,
			AmountRaw:   strconv.FormatUint(delta, 10),
			BlockNumber: tx.Slot,
			BlockHash:   "slot:" + strconv.FormatUint(tx.Slot, 10),
		})
	}
	return out
}

func nativeSender(tx TxView, toIndex int) string {
	for i, address := range tx.AccountKeys {
		if i == toIndex {
			continue
		}
		pre, post := uint64(0), uint64(0)
		if i < len(tx.PreBalances) {
			pre = tx.PreBalances[i]
		}
		if i < len(tx.PostBalances) {
			post = tx.PostBalances[i]
		}
		var fee uint64
		if i == 0 {
			fee = tx.Fee
		}
		adj := post + fee
		if adj < pre {
			return address
		}
	}
	if len(tx.AccountKeys) > 0 {
		return tx.AccountKeys[0]
	}
	return ""
}

func splCredits(chain string, tx TxView, watched, mints map[string]struct{}) []domain.Deposit {
	pre := sumTokenBalances(tx.PreTokenBalances)
	post := sumTokenBalances(tx.PostTokenBalances)
	var out []domain.Deposit
	for key, postAmt := range post {
		owner, mint, ok := splitOwnerMint(key)
		if !ok {
			continue
		}
		if _, ok := watched[owner]; !ok {
			continue
		}
		if _, ok := mints[mint]; !ok {
			continue
		}
		preAmt := big.NewInt(0)
		if p, ok := pre[key]; ok {
			preAmt = p.amount
		}
		delta := new(big.Int).Sub(postAmt.amount, preAmt)
		if delta.Sign() <= 0 {
			continue
		}
		out = append(out, domain.Deposit{
			Chain:       chain,
			TxHash:      tx.Signature,
			LogIndex:    logindex.StableLogIndex("spl", owner, mint),
			From:        tokenSender(tx, mint, owner),
			To:          owner,
			Asset:       mint,
			AmountRaw:   delta.String(),
			BlockNumber: tx.Slot,
			BlockHash:   "slot:" + strconv.FormatUint(tx.Slot, 10),
		})
	}
	return out
}

type summed struct {
	amount       *big.Int
	accountIndex int
}

func sumTokenBalances(balances []TokenBalance) map[string]summed {
	out := map[string]summed{}
	for _, b := range balances {
		key := b.Owner + "|" + b.Mint
		n := new(big.Int)
		if _, ok := n.SetString(b.Amount, 10); !ok {
			n = big.NewInt(0)
		}
		if prev, ok := out[key]; ok {
			n.Add(n, prev.amount)
			idx := prev.accountIndex
			if b.AccountIndex < idx {
				idx = b.AccountIndex
			}
			out[key] = summed{amount: n, accountIndex: idx}
		} else {
			out[key] = summed{amount: n, accountIndex: b.AccountIndex}
		}
	}
	return out
}

func tokenSender(tx TxView, mint, toOwner string) string {
	pre := map[string]*big.Int{}
	post := map[string]*big.Int{}
	for _, b := range tx.PreTokenBalances {
		if b.Mint != mint {
			continue
		}
		n := new(big.Int)
		n.SetString(b.Amount, 10)
		if prev, ok := pre[b.Owner]; ok {
			pre[b.Owner] = prev.Add(prev, n)
		} else {
			pre[b.Owner] = n
		}
	}
	for _, b := range tx.PostTokenBalances {
		if b.Mint != mint {
			continue
		}
		n := new(big.Int)
		n.SetString(b.Amount, 10)
		if prev, ok := post[b.Owner]; ok {
			post[b.Owner] = prev.Add(prev, n)
		} else {
			post[b.Owner] = n
		}
	}
	for owner, before := range pre {
		if owner == toOwner {
			continue
		}
		after := post[owner]
		if after == nil {
			after = big.NewInt(0)
		}
		if after.Cmp(before) < 0 {
			return owner
		}
	}
	if len(tx.AccountKeys) > 0 {
		return tx.AccountKeys[0]
	}
	return ""
}

func splitOwnerMint(key string) (string, string, bool) {
	for i := 0; i < len(key); i++ {
		if key[i] == '|' {
			return key[:i], key[i+1:], true
		}
	}
	return "", "", false
}
