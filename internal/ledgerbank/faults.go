package ledgerbank

import (
	"encoding/binary"
	"hash/fnv"
	"time"
)

type faultKind uint8

const (
	success faultKind = iota
	reject
	drop
	ambiguous
)

func (b *Bank) fault(ref string, attempt int) (faultKind, time.Duration) {
	hash := fnv.New64a()
	var input [16]byte
	binary.LittleEndian.PutUint64(input[:8], b.settings.Seed)
	binary.LittleEndian.PutUint64(input[8:], uint64(attempt))
	_, _ = hash.Write(input[:])
	_, _ = hash.Write([]byte(ref))
	sample := hash.Sum64()
	delay := time.Duration(b.delay.Load())
	if b.settings.Jitter > 0 {
		delay += time.Duration((sample / 100) % uint64(b.settings.Jitter))
	}
	bucket := sample % 100
	switch {
	case bucket < b.settings.RejectPercent:
		return reject, delay
	case bucket < b.settings.RejectPercent+b.settings.DropPercent:
		return drop, delay
	case bucket < b.settings.RejectPercent+b.settings.DropPercent+b.settings.Ambiguous:
		return ambiguous, delay
	default:
		return success, delay
	}
}
