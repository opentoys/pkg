package jsondb

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
)

// JsonZip compresses JSON records larger than 8 KiB.
type JsonZip struct{}

func (s JsonZip) Encode(v any) (buf []byte, e error) {
	buf, e = json.Marshal(v)
	if e != nil {
		return
	}
	if len(buf) <= 8192 {
		return append([]byte{0}, buf...), nil
	}
	var bs bytes.Buffer
	bs.WriteByte(1)
	gw := gzip.NewWriter(&bs)
	if _, e = gw.Write(buf); e != nil {
		return nil, e
	}
	if e = gw.Close(); e != nil {
		return nil, e
	}
	return bs.Bytes(), nil
}

func (s JsonZip) Decode(data []byte, v any) (e error) {
	if len(data) == 0 {
		return errors.New("jsondb: empty JsonZip record")
	}
	if data[0] == 0 {
		return json.Unmarshal(data[1:], v)
	}
	if data[0] != 1 {
		return errors.New("jsondb: invalid JsonZip marker")
	}
	gr, e := gzip.NewReader(bytes.NewReader(data[1:]))
	if e != nil {
		return
	}
	defer gr.Close()
	buf, e := io.ReadAll(gr)
	if e != nil {
		return
	}
	return json.Unmarshal(buf, v)
}

// DiskCodec serializes database records. Implementations must preserve the JSON
// data model, including float64 numbers and map[string]any objects.
type DiskCodec interface {
	Encode(any) ([]byte, error)
	Decode([]byte, any) error
}

// WithDiskCodec registers and selects a named codec for new AOF and compacted records.
// Register every codec needed to read existing records; the last option selects the writer.
func WithDiskCodec(name string, codec DiskCodec) Option {
	return func(db *DB) {
		if db.codecErr != nil {
			return
		}
		if name == "" || len(name) > 255 || nilCodec(codec) {
			db.codecErr = errors.New("jsondb: invalid codec")
			return
		}
		if db.codecs == nil {
			db.codecs = map[string]DiskCodec{}
		}
		if _, ok := db.codecs[name]; ok {
			db.codecErr = fmt.Errorf("jsondb: duplicate codec %q", name)
			return
		}
		db.codecs[name] = codec
		db.codecName = name
	}
}

func validCodecValue(v any) bool {
	switch v := v.(type) {
	case nil, bool, string:
		return true
	case float64:
		return !math.IsNaN(v) && !math.IsInf(v, 0)
	case []any:
		for _, x := range v {
			if !validCodecValue(x) {
				return false
			}
		}
		return true
	case map[string]any:
		for _, x := range v {
			if !validCodecValue(x) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

var magicV5 = [4]byte{'J', 'D', 'B', 4}

type codecRecord struct {
	Batch    *aofBatch `json:"Batch,omitempty"`
	Snapshot *snapshot `json:"Snapshot,omitempty"`
}

func (db *DB) customRecord(record codecRecord) ([]byte, error) {
	name := db.codecName
	codec, ok := db.codecs[name]
	if !ok || name == "" || nilCodec(codec) {
		return nil, errors.New("jsondb: disk codec is required")
	}
	encoded, err := codec.Encode(record)
	if err != nil {
		return nil, fmt.Errorf("jsondb: codec %q encode: %w", db.codecName, err)
	}
	b := make([]byte, headerSize+1+len(name)+len(encoded))
	p := b[headerSize:]
	p[0] = byte(len(name))
	copy(p[1:], name)
	copy(p[1+len(name):], encoded)
	copy(b, magicV5[:])
	binary.BigEndian.PutUint64(b[4:12], uint64(len(p)))
	binary.BigEndian.PutUint32(b[12:16], crc32.ChecksumIEEE(p))
	binary.BigEndian.PutUint32(b[16:20], crc32.ChecksumIEEE(b[:16]))
	return b, nil
}
func (db *DB) decodeRecord(payload []byte) (codecRecord, error) {
	var record codecRecord
	if len(payload) < 1 || payload[0] == 0 || len(payload) < 1+int(payload[0]) {
		return record, errors.New("jsondb: invalid codec record")
	}
	name := string(payload[1 : 1+int(payload[0])])
	var err error
	if codec, ok := db.codecs[name]; ok {
		err = codec.Decode(payload[1+int(payload[0]):], &record)
	} else {
		return record, fmt.Errorf("jsondb: codec %q not registered", name)
	}
	if err != nil {
		return record, fmt.Errorf("jsondb: codec %q decode: %w", name, err)
	}
	if (record.Batch == nil) == (record.Snapshot == nil) {
		return record, errors.New("jsondb: invalid codec record")
	}
	return record, nil
}
