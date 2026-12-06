package docdb

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"testing"
	"time"
)

func TestIDTimeAndRandomLayout(t *testing.T) {
	// A known random tail checks that all 64 bits are preserved without UUID bit masks.
	original := rand.Reader
	tail := []byte{0xff, 0xee, 0xdd, 0xcc, 0xbb, 0xaa, 0x99, 0x88}
	rand.Reader = bytes.NewReader(tail)
	defer func() { rand.Reader = original }()
	before := time.Now().UnixMilli()
	id, err := newID()
	after := time.Now().UnixMilli()
	must(t, err)
	if len(id) != 32 {
		t.Fatalf("ID length: %d", len(id))
	}
	row, err := hex.DecodeString(id)
	must(t, err)
	stamp := int64(binary.BigEndian.Uint64(row[:8]))
	if stamp < before || stamp > after {
		t.Fatalf("timestamp %d outside [%d,%d]", stamp, before, after)
	}
	if id[16:] != "ffeeddccbbaa9988" {
		t.Fatalf("random tail changed: %s", id)
	}
	if hex.EncodeToString(row) != id {
		t.Fatal("ID is not lowercase hex")
	}
}

func TestGeneratedIDTimeOrder(t *testing.T) {
	first, err := newID()
	must(t, err)
	// Equal-millisecond IDs need not be ordered, so cross the clock boundary first.
	time.Sleep(2 * time.Millisecond)
	second, err := newID()
	must(t, err)
	if first[:16] >= second[:16] || first >= second {
		t.Fatalf("IDs not in time order: %s %s", first, second)
	}
}
