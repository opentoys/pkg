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
	"reflect"
)

// JsonZip compresses JSON records larger than 8 KiB.
type JsonZip struct{}

func (s JsonZip) Marshal(v any) (buf []byte, e error) {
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

func (s JsonZip) Unmarshal(data []byte, v any) (e error) {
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

// Codec serializes database records. Implementations must preserve the JSON
// data model, including float64 numbers and map[string]any objects.
type Codec interface {
	Marshal(any) ([]byte, error)
	Unmarshal([]byte, any) error
}

// WithCodec registers and selects a named codec for new AOF and compacted records.
// Supply the same codec on every subsequent Open that needs to read its records.
func WithCodec(name string, codec Codec) Option {
	return func(db *DB) { registerCodec(db, name, codec); db.codecName = name }
}

// WithCodecDecoder registers a codec for reading records without selecting it for writes.
func WithCodecDecoder(name string, codec Codec) Option {
	return func(db *DB) { registerCodec(db, name, codec) }
}
func registerCodec(db *DB, name string, codec Codec) {
	if db.codecErr != nil {
		return
	}
	if name == "" || len(name) > 255 || name == "json" || codec == nil {
		db.codecErr = errors.New("jsondb: invalid codec")
		return
	}
	value := reflect.ValueOf(codec)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		if value.IsNil() {
			db.codecErr = errors.New("jsondb: invalid codec")
			return
		}
	}
	if db.codecs == nil {
		db.codecs = map[string]Codec{}
	}
	if _, ok := db.codecs[name]; ok {
		db.codecErr = fmt.Errorf("jsondb: duplicate codec %q", name)
		return
	}
	db.codecs[name] = codec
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
	Batch    *aofBatch
	Snapshot *snapshot
}

func (db *DB) customRecord(record codecRecord) ([]byte, error) {
	name := db.codecName
	var encoded []byte
	var err error
	if name == "" {
		name = "json"
		encoded, err = json.Marshal(record)
	} else {
		encoded, err = db.codecs[name].Marshal(record)
	}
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
	if name == "json" {
		err = json.Unmarshal(payload[1+int(payload[0]):], &record)
	} else if codec, ok := db.codecs[name]; ok {
		err = codec.Unmarshal(payload[1+int(payload[0]):], &record)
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
