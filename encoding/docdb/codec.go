package docdb

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"reflect"
)

// GzipCodec compresses byte records larger than 8 KiB.
type GzipCodec struct{}

func (GzipCodec) Encode(data []byte) ([]byte, error) {
	if len(data) <= 8192 {
		return append([]byte{0}, data...), nil
	}
	var buf bytes.Buffer
	buf.WriteByte(1)
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (GzipCodec) Decode(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("docdb: empty Gzip record")
	}
	if data[0] == 0 {
		return data[1:], nil
	}
	if data[0] != 1 {
		return nil, errors.New("docdb: invalid Gzip marker")
	}
	r, err := gzip.NewReader(bytes.NewReader(data[1:]))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

// Codec transforms serialized records. Decode must reverse Encode exactly.
// Codec methods must not call methods on the same database.
type Codec interface {
	Encode([]byte) ([]byte, error)
	Decode([]byte) ([]byte, error)
}

// WithCodec registers and selects a named codec for new AOF and compacted records.
// Supply the same codec on every subsequent Open that needs to read its records.
func WithCodec(name string, codec Codec) Option {
	return func(db *DB) { registerCodec(db, name, codec); db.codecName = name }
}

func registerCodec(db *DB, name string, codec Codec) {
	if db.codecErr != nil {
		return
	}
	if name == "" || len(name) > 255 || codec == nil {
		db.codecErr = errors.New("docdb: invalid codec")
		return
	}
	value := reflect.ValueOf(codec)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Map, reflect.Pointer, reflect.Slice:
		if value.IsNil() {
			db.codecErr = errors.New("docdb: invalid codec")
			return
		}
	}
	if db.codecs == nil {
		db.codecs = map[string]Codec{}
	}
	if _, ok := db.codecs[name]; ok {
		db.codecErr = fmt.Errorf("docdb: duplicate codec %q", name)
		return
	}
	db.codecs[name] = codec
}

var recordMagic = [4]byte{'D', 'D', 'B', 2}

type codecRecord struct {
	Batch    *aofBatch
	Snapshot *snapshot
}

func (db *DB) customRecord(record codecRecord) ([]byte, error) {
	encoded, err := recordEncode(record)
	if err != nil {
		return nil, err
	}
	name := db.codecName
	if name != "" {
		var err error
		encoded, err = db.codecs[name].Encode(encoded)
		if err != nil {
			return nil, fmt.Errorf("docdb: codec %q encode: %w", name, err)
		}
	}
	b := make([]byte, headerSize+2+len(name)+len(encoded))
	p := b[headerSize:]
	p[0], p[1] = 0, byte(len(name))
	copy(p[2:], name)
	copy(p[2+len(name):], encoded)
	copy(b, recordMagic[:])
	binary.BigEndian.PutUint64(b[4:12], uint64(len(p)))
	binary.BigEndian.PutUint32(b[12:16], crc32.ChecksumIEEE(p))
	binary.BigEndian.PutUint32(b[16:20], crc32.ChecksumIEEE(b[:16]))
	return b, nil
}
func (db *DB) decodeRecord(payload []byte) (codecRecord, error) {
	var record codecRecord
	if len(payload) < 2 {
		return record, errors.New("docdb: invalid codec record")
	}
	if payload[0] != 0 {
		return record, errors.New("docdb: unsupported record format")
	}
	n := int(payload[1])
	if len(payload) < 2+n {
		return record, errors.New("docdb: invalid codec record")
	}
	name := string(payload[2 : 2+n])
	payload = payload[2+n:]
	if name != "" {
		codec, ok := db.codecs[name]
		if !ok {
			return record, fmt.Errorf("docdb: codec %q not registered", name)
		}
		var err error
		payload, err = codec.Decode(payload)
		if err != nil {
			return record, fmt.Errorf("docdb: codec %q decode: %w", name, err)
		}
	}
	return recordDecode(payload)
}
