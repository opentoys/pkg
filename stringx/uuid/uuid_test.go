package uuid

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/opentoys/pkg/encoding/base64"
)

func checkUUID(t *testing.T, raw []byte, version byte) {
	t.Helper()
	if len(raw) != 16 {
		t.Fatalf("length = %d", len(raw))
	}
	if raw[6]>>4 != version || raw[8]&0xc0 != 0x80 {
		t.Fatalf("version/variant: %x", raw)
	}
}

func TestStringFormatting(t *testing.T) {
	raw := uuid{0x00, 0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef, 0x10, 0x32, 0x54, 0x76, 0x98, 0xba, 0xdc}
	const want = "00012345-6789-abcd-ef10-32547698badc"
	if got := raw.String(); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	for _, tc := range []struct {
		name     string
		generate func() string
		version  byte
	}{{"v4", NewString, 4}, {"v7", Newv7String, 7}} {
		t.Run(tc.name, func(t *testing.T) {
			s := tc.generate()
			if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' || s != strings.ToLower(s) {
				t.Fatalf("invalid format %q", s)
			}
			decoded, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
			if err != nil {
				t.Fatal(err)
			}
			checkUUID(t, decoded, tc.version)
		})
	}
}

func TestEncodeHexAllBytes(t *testing.T) {
	src := make([]byte, 256)
	for i := range src {
		src[i] = byte(i)
	}
	dst := make([]byte, len(src)*2)
	encodeHex(dst, src)
	if string(dst) != hex.EncodeToString(src) {
		t.Fatal("hex encoding mismatch")
	}
	encodeHex(nil, nil)
}

func TestNewVersion4(t *testing.T) {
	seen := make(map[string]struct{}, 1000)
	for i := 0; i < 1000; i++ {
		v := New()
		checkUUID(t, v, 4)
		s := v.String()
		if _, ok := seen[s]; ok {
			t.Fatalf("duplicate %s", s)
		}
		seen[s] = struct{}{}
	}
}

func TestVersion7TimestampAndOrder(t *testing.T) {
	before := time.Now().UnixMilli()
	prev := Newv7()
	after := time.Now().UnixMilli()
	ms := int64(prev[0])<<40 | int64(prev[1])<<32 | int64(prev[2])<<24 | int64(prev[3])<<16 | int64(prev[4])<<8 | int64(prev[5])
	if ms < before || ms > after {
		t.Fatalf("timestamp %d outside [%d,%d]", ms, before, after)
	}
	checkUUID(t, prev, 7)
	for i := 0; i < 1000; i++ {
		next := Newv7()
		checkUUID(t, next, 7)
		if bytes.Compare(prev, next) >= 0 {
			t.Fatalf("not increasing: %s >= %s", prev, next)
		}
		prev = next
	}
}

func TestVersion7SequenceBoundaries(t *testing.T) {
	v7Mu.Lock()
	last, seq := v7LastMs, v7RandSeq
	v7Mu.Unlock()
	defer func() { v7Mu.Lock(); v7LastMs, v7RandSeq = last, seq; v7Mu.Unlock() }()
	for _, tc := range []struct {
		name string
		seq  uint64
	}{
		{"bit 6", 1<<6 - 2}, {"bit 14", 1<<14 - 2}, {"bit 22", 1<<22 - 2},
		{"bit 30", 1<<30 - 2}, {"bit 38", 1<<38 - 2}, {"variant bit rollover", 1<<46 - 2},
		{"bit 52", 1<<52 - 2}, {"version bit rollover", 1<<60 - 2}, {"sequence overflow", math.MaxUint64 - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v7Mu.Lock()
			future := time.Now().UnixMilli() + 60_000
			v7LastMs = future
			v7RandSeq = tc.seq
			v7Mu.Unlock()
			a, b := Newv7(), Newv7()
			checkUUID(t, a, 7)
			checkUUID(t, b, 7)
			if bytes.Compare(a, b) >= 0 {
				t.Fatalf("not increasing: %s >= %s", a, b)
			}
			timestamp := func(u uuid) int64 {
				var n int64
				for _, b := range u[:6] {
					n = n<<8 | int64(b)
				}
				return n
			}
			if timestamp(a) != future {
				t.Fatal("clock rollback not handled", timestamp(a), future)
			}
			want := future
			if tc.seq == math.MaxUint64-1 {
				want++
			}
			if timestamp(b) != want {
				t.Fatal("incorrect overflow timestamp", timestamp(b), want)
			}
		})
	}
}

func TestShortStringEncodingAndOrder(t *testing.T) {
	prev := ""
	for i := 0; i < 1000; i++ {
		s := NewShortString()
		if len(s) != 22 {
			t.Fatal(s)
		}
		raw, err := base64.OrderEncoding.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		checkUUID(t, raw, 7)
		if base64.OrderEncoding.EncodeToString(raw) != s {
			t.Fatal("non-canonical encoding", s)
		}
		if prev != "" && prev >= s {
			t.Fatalf("not increasing: %q >= %q", prev, s)
		}
		prev = s
	}
}

func TestConcurrentGeneration(t *testing.T) {
	for _, tc := range []struct {
		name     string
		generate func() uuid
		version  byte
	}{{"v4", New, 4}, {"v7", Newv7, 7}} {
		t.Run(tc.name, func(t *testing.T) {
			const workers = 12
			const each = 200
			values := make(chan uuid, workers*each)
			var wg sync.WaitGroup
			for i := 0; i < workers; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for j := 0; j < each; j++ {
						values <- tc.generate()
					}
				}()
			}
			wg.Wait()
			close(values)
			seen := make(map[string]bool, workers*each)
			for v := range values {
				checkUUID(t, v, tc.version)
				s := string(v)
				if seen[s] {
					t.Fatalf("duplicate %x", v)
				}
				seen[s] = true
			}
		})
	}
}

type failingRandomReader struct{}

func (failingRandomReader) Read([]byte) (int, error) { return 0, errors.New("entropy unavailable") }

func TestRandomFailureDoesNotProduceUUID(t *testing.T) {
	if mode := os.Getenv("UUID_TEST_RANDOM_FAILURE"); mode != "" {
		rand.Reader = failingRandomReader{}
		if mode == "v4" {
			New()
		} else {
			v7LastMs = 0
			Newv7()
		}
		return
	}
	for _, mode := range []string{"v4", "v7"} {
		t.Run(mode, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestRandomFailureDoesNotProduceUUID$")
			cmd.Env = append(os.Environ(), "UUID_TEST_RANDOM_FAILURE="+mode)
			output, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(output), "entropy unavailable") {
				t.Fatalf("error=%v output=%s", err, output)
			}
		})
	}
}

func BenchmarkNew(b *testing.B) {
	for i := 0; i < b.N; i++ {
		NewString()
	}
}
func BenchmarkNewv7(b *testing.B) {
	for i := 0; i < b.N; i++ {
		Newv7String()
	}
}
