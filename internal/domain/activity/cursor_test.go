package activity

import (
	"encoding/base64"
	"encoding/binary"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

const exampleCursor = "AQAGYaP8SMlAAaI2RK5IeyyNPk9aa3yNng"

var examplePosition = position{
	OccurredAt: time.Date(2026, time.December, 2, 10, 20, 0, 456000000, time.UTC),
	ID:         id.MustParseDomainEventID("01a23644-ae48-7b2c-8d3e-4f5a6b7c8d9e"),
}

func rawCursor(version byte, micros int64, eventID id.DomainEventID) string {
	raw := make([]byte, 0, 25)
	raw = append(raw, version)
	raw = binary.BigEndian.AppendUint64(raw, uint64(micros))
	raw = append(raw, eventID[:]...)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func TestCursorWireForm(t *testing.T) {
	assert.Equal(t, exampleCursor, examplePosition.encode())
	assert.Equal(t, exampleCursor, rawCursor(1, examplePosition.OccurredAt.UnixMicro(), examplePosition.ID))

	parsed, ok := parseCursor(exampleCursor)
	require.True(t, ok)
	assert.True(t, examplePosition.OccurredAt.Equal(parsed.OccurredAt))
	assert.Equal(t, examplePosition.ID, parsed.ID)
}

func TestCursorRoundTrip(t *testing.T) {
	berlin := time.FixedZone("CET", 3600)
	for name, original := range map[string]position{
		"example":            examplePosition,
		"epoch and zero ID":  {OccurredAt: time.Unix(0, 0)},
		"one microsecond":    {OccurredAt: time.UnixMicro(1), ID: id.NewDomainEventID()},
		"another time zone":  {OccurredAt: time.Date(2026, time.December, 2, 11, 20, 0, 456789000, berlin), ID: id.NewDomainEventID()},
		"largest instant":    {OccurredAt: time.UnixMicro(math.MaxInt64), ID: id.NewDomainEventID()},
		"ID of all one bits": {OccurredAt: time.UnixMicro(1796206800456789), ID: id.DomainEventID{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}},
	} {
		t.Run(name, func(t *testing.T) {
			cursor := original.encode()
			require.Len(t, cursor, 34)
			assert.NotContains(t, cursor, "=")
			parsed, ok := parseCursor(cursor)
			require.True(t, ok)
			assert.True(t, original.OccurredAt.Equal(parsed.OccurredAt))
			assert.Equal(t, time.UTC, parsed.OccurredAt.Location())
			assert.Equal(t, original.ID, parsed.ID)
			assert.Equal(t, cursor, parsed.encode())
		})
	}
}

func TestCursorHoldsWholeMicroseconds(t *testing.T) {
	withRemainder := position{OccurredAt: examplePosition.OccurredAt.Add(999 * time.Nanosecond), ID: examplePosition.ID}
	assert.Equal(t, exampleCursor, withRemainder.encode())

	parsed, ok := parseCursor(withRemainder.encode())
	require.True(t, ok)
	assert.True(t, parsed.OccurredAt.Truncate(time.Microsecond).Equal(parsed.OccurredAt))
	assert.True(t, examplePosition.OccurredAt.Equal(parsed.OccurredAt))
}

func TestParseCursorRejects(t *testing.T) {
	eventID := examplePosition.ID
	micros := examplePosition.OccurredAt.UnixMicro()
	cases := map[string]string{
		"empty":                              "",
		"not base64url":                      "not-a-cursor",
		"standard alphabet plus":             "+" + exampleCursor[1:],
		"standard alphabet slash":            exampleCursor[:10] + "/" + exampleCursor[11:],
		"padding character in place":         exampleCursor[:33] + "=",
		"padded form":                        exampleCursor + "==",
		"line break in place":                exampleCursor[:20] + "\n" + exampleCursor[21:],
		"line break added":                   exampleCursor + "\n",
		"space in place":                     exampleCursor[:20] + " " + exampleCursor[21:],
		"non-ASCII in place":                 exampleCursor[:20] + "é" + exampleCursor[22:],
		"non-canonical trailing bits":        exampleCursor[:33] + "h",
		"version zero":                       rawCursor(0, micros, eventID),
		"version two":                        rawCursor(2, micros, eventID),
		"version 255":                        rawCursor(0xff, micros, eventID),
		"negative microsecond count":         rawCursor(1, -1, eventID),
		"smallest microsecond count":         rawCursor(1, math.MinInt64, eventID),
		"standard encoding of valid bytes":   strings.NewReplacer("-", "+", "_", "/").Replace(rawCursor(1, micros, id.DomainEventID{0xfb, 0xff})),
		"canonical encoding of 24 bytes":     base64.RawURLEncoding.EncodeToString(make([]byte, 24)),
		"canonical encoding of 26 bytes":     base64.RawURLEncoding.EncodeToString(append([]byte{1}, make([]byte, 25)...)),
		"hexadecimal":                        "01000661a3fc48c94001a23644ae487b2c",
		"cursor repeated":                    exampleCursor + exampleCursor,
		"cursor with a query separator":      exampleCursor[:33] + "&",
		"cursor with a percent-encoded tail": exampleCursor[:31] + "%67",
	}
	for length := range 70 {
		if length == 34 {
			continue
		}
		cases["length "+string(rune('0'+length/10))+string(rune('0'+length%10))] = strings.Repeat(exampleCursor, 3)[:length]
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			parsed, ok := parseCursor(value)
			require.False(t, ok)
			assert.Equal(t, position{}, parsed)
		})
	}
}

func TestParseCursorRejectsEveryNonCanonicalLastCharacter(t *testing.T) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	accepted := 0
	for _, last := range alphabet {
		value := exampleCursor[:33] + string(last)
		parsed, ok := parseCursor(value)
		if ok {
			accepted++
			assert.Equal(t, value, parsed.encode())
		}
	}
	assert.Equal(t, 4, accepted, "the last character holds two bits of the ID and four zero bits")
}

func FuzzParseCursor(f *testing.F) {
	for _, seed := range []string{
		exampleCursor,
		"",
		"not-a-cursor",
		exampleCursor + "==",
		exampleCursor[:33] + "h",
		exampleCursor[:20] + "\n" + exampleCursor[21:],
		rawCursor(0, 1, id.DomainEventID{}),
		rawCursor(1, -1, id.DomainEventID{}),
		rawCursor(1, math.MaxInt64, id.DomainEventID{0xff}),
		strings.Repeat("A", 34),
		strings.Repeat("_", 34),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		parsed, ok := parseCursor(value)
		if !ok {
			if parsed != (position{}) {
				t.Fatalf("a rejected cursor gave the position %v", parsed)
			}
			return
		}
		if encoded := parsed.encode(); encoded != value {
			t.Fatalf("accepted %q, which encodes to %q", value, encoded)
		}
		if parsed.OccurredAt.UnixMicro() < 0 || !parsed.OccurredAt.Truncate(time.Microsecond).Equal(parsed.OccurredAt) {
			t.Fatalf("accepted the instant %v", parsed.OccurredAt)
		}
	})
}
