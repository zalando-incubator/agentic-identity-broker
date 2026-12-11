package activity

import (
	"encoding/base64"
	"encoding/binary"
	"math"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

const (
	cursorVersion       byte = 0x01
	cursorInstantOffset      = 1
	cursorIDOffset           = cursorInstantOffset + 8
	cursorBytes              = cursorIDOffset + len(id.DomainEventID{})
)

var (
	cursorEncoding = base64.RawURLEncoding.Strict()
	cursorLength   = cursorEncoding.EncodedLen(cursorBytes)
)

// position is a point in the ledger order (occurred_at, id).
type position struct {
	OccurredAt time.Time
	ID         id.DomainEventID
}

func (p position) encode() string {
	raw := make([]byte, 0, cursorBytes)
	raw = append(raw, cursorVersion)
	raw = binary.BigEndian.AppendUint64(raw, uint64(p.OccurredAt.UnixMicro()))
	raw = append(raw, p.ID[:]...)
	return cursorEncoding.EncodeToString(raw)
}

// parseCursor accepts only a value that encode produces.
func parseCursor(value string) (position, bool) {
	if len(value) != cursorLength {
		return position{}, false
	}
	// The decoder skips line breaks. The length check after it rejects a value that has one.
	raw, err := cursorEncoding.DecodeString(value)
	if err != nil || len(raw) != cursorBytes || raw[0] != cursorVersion {
		return position{}, false
	}
	micros := binary.BigEndian.Uint64(raw[cursorInstantOffset:cursorIDOffset])
	if micros > math.MaxInt64 {
		return position{}, false
	}
	parsed := position{OccurredAt: time.UnixMicro(int64(micros)).UTC()}
	copy(parsed.ID[:], raw[cursorIDOffset:])
	return parsed, true
}
