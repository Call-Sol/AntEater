package logindex

import "strings"

// StableLogIndex is FNV-1a 32-bit, used as a synthetic log index on Solana.
func StableLogIndex(parts ...string) int {
	s := strings.Join(parts, ":")
	hash := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		hash ^= uint32(s[i])
		hash *= 16777619
	}
	return int(hash % 2_000_000_000)
}
