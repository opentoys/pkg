// Package jsondb implements a single-file JSON document database.
package jsondb

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sync"
)

type Select = map[string]bool
type Map = map[string]any
type state map[string]map[string]Map
type Option func(*DB)

// WithCompactionThreshold sets the obsolete-record ratio for automatic compaction
// when the database file exceeds 32 MiB. The default is 0.5.
func WithCompactionThreshold(v float64) Option { return func(db *DB) { db.threshold = v } }

type DB struct {
	mu             sync.RWMutex
	operatorMu     sync.RWMutex
	operators      map[string]Operator
	file           *os.File
	path           string
	data           state
	indexDefs      map[string][]Index
	indexData      map[string]*collectionIndexes
	codecs         map[string]Codec
	codecName      string
	codecErr       error
	threshold      float64
	total, live    int64
	failed, closed bool
}

type Tx struct {
	db      *DB
	data    state
	ctx     context.Context
	active  bool
	managed bool
}

type Collection struct {
	db   *DB
	tx   *Tx
	name string
}

const headerSize = 20
const minCompactionSize = 32 << 20

var magic = [4]byte{'J', 'D', 'B', 1}
var magicV2 = [4]byte{'J', 'D', 'B', 2}

type snapshot struct {
	Data    state              `json:"data"`
	Indexes map[string][]Index `json:"indexes"`
}

func Open(path string, opts ...Option) (*DB, error) {
	db := &DB{path: path, data: state{}, threshold: 0.5}
	for _, opt := range opts {
		opt(db)
	}
	if db.codecErr != nil {
		return nil, db.codecErr
	}
	if db.threshold <= 0 || db.threshold >= 1 {
		return nil, errors.New("jsondb: threshold must be in (0, 1)")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	db.file = f
	if err = db.replay(); err != nil {
		f.Close()
		return nil, err
	}
	db.indexData, err = buildIndexes(db.data, db.indexDefs)
	if err != nil {
		f.Close()
		return nil, err
	}
	return db, nil
}

func (db *DB) replay() error {
	info, err := db.file.Stat()
	if err != nil {
		return err
	}
	size := info.Size()
	var off int64
	for off < size {
		var h [headerSize]byte
		n, err := db.file.ReadAt(h[:], off)
		if err != nil && err != io.EOF {
			return err
		}
		if n < headerSize {
			return db.truncate(off)
		}
		if (string(h[:4]) != string(magic[:]) && string(h[:4]) != string(magicV2[:]) && string(h[:4]) != string(magicV3[:]) && string(h[:4]) != string(magicV4[:])) || crc32.ChecksumIEEE(h[:16]) != binary.BigEndian.Uint32(h[16:]) {
			return fmt.Errorf("jsondb: corrupt header at %d", off)
		}
		length := binary.BigEndian.Uint64(h[4:12])
		if length > uint64(size-off-headerSize) {
			return db.truncate(off)
		}
		payload := make([]byte, int(length))
		if _, err = db.file.ReadAt(payload, off+headerSize); err != nil {
			return err
		}
		if crc32.ChecksumIEEE(payload) != binary.BigEndian.Uint32(h[12:16]) {
			return fmt.Errorf("jsondb: corrupt record at %d", off)
		}
		if string(h[:4]) == string(magicV4[:]) {
			record, err := db.decodeRecord(payload)
			if err != nil {
				return fmt.Errorf("jsondb: invalid codec record at %d: %w", off, err)
			}
			if record.Snapshot != nil {
				if record.Snapshot.Data == nil {
					return errors.New("jsondb: invalid codec snapshot")
				}
				if err = validateState(record.Snapshot.Data); err != nil {
					return err
				}
				if err = validateIndexes(record.Snapshot.Indexes); err != nil {
					return err
				}
				for _, docs := range record.Snapshot.Data {
					for _, doc := range docs {
						if !validCodecValue(doc) {
							return errors.New("jsondb: codec returned invalid document values")
						}
					}
				}
				db.data, db.indexDefs = record.Snapshot.Data, record.Snapshot.Indexes
			} else {
				if err = db.replayBatch(*record.Batch); err != nil {
					return err
				}
			}
			off += int64(headerSize) + int64(length)
			continue
		}
		if string(h[:4]) == string(magicV3[:]) {
			var batch aofBatch
			if err = json.Unmarshal(payload, &batch); err != nil {
				return fmt.Errorf("jsondb: invalid AOF record at %d: %w", off, err)
			}
			if err = db.replayBatch(batch); err != nil {
				return fmt.Errorf("jsondb: invalid AOF record at %d: %w", off, err)
			}
			off += int64(headerSize) + int64(length)
			continue
		}
		var next state
		var defs map[string][]Index
		if string(h[:4]) == string(magicV2[:]) {
			var snap snapshot
			err = json.Unmarshal(payload, &snap)
			next, defs = snap.Data, snap.Indexes
			if err == nil {
				err = validateIndexes(defs)
			}
		} else {
			err = json.Unmarshal(payload, &next)
		}
		if err != nil || next == nil {
			return fmt.Errorf("jsondb: invalid record at %d", off)
		}
		if err = validateState(next); err != nil {
			return err
		}
		db.data = next
		db.indexDefs = defs
		db.live = int64(headerSize) + int64(length)
		off += db.live
	}
	db.total = off
	if err := db.measureLive(); err != nil {
		return err
	}
	_, err = db.file.Seek(0, io.SeekEnd)
	return err
}

func (db *DB) replayBatch(batch aofBatch) error {
	if batch.IndexesChanged {
		if err := validateIndexes(batch.Indexes); err != nil {
			return err
		}
		db.indexDefs = batch.Indexes
	}
	for _, op := range batch.Operations {
		if op.Insert != nil && !validCodecValue(op.Insert) || op.Set != nil && !validCodecValue(op.Set) {
			return errors.New("jsondb: codec returned invalid document values")
		}
	}
	return applyBatch(db.data, batch)
}

func validateState(s state) error {
	for name, docs := range s {
		if name == "" || docs == nil {
			return errors.New("jsondb: invalid collection")
		}
		for id, d := range docs {
			if id == "" || d == nil || d[Id] != id {
				return errors.New("jsondb: invalid document")
			}
		}
	}
	return nil
}

func (db *DB) truncate(off int64) error {
	if err := db.file.Truncate(off); err != nil {
		return err
	}
	if err := db.file.Sync(); err != nil {
		return err
	}
	db.total = off
	if err := db.measureLive(); err != nil {
		return err
	}
	_, err := db.file.Seek(off, io.SeekStart)
	return err
}

func (db *DB) measureLive() error {
	if db.total == 0 {
		db.live = 0
		return nil
	}
	b, err := makeRecord(db.data, db.indexDefs)
	if err != nil {
		return err
	}
	db.live = int64(len(b))
	if db.live > db.total {
		db.live = db.total
	}
	return nil
}

func makeRecord(s state, defs map[string][]Index) ([]byte, error) {
	var payload any = s
	if len(defs) != 0 {
		payload = snapshot{Data: s, Indexes: defs}
	}
	p, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	b := make([]byte, headerSize+len(p))
	if len(defs) != 0 {
		copy(b, magicV2[:])
	} else {
		copy(b, magic[:])
	}
	binary.BigEndian.PutUint64(b[4:12], uint64(len(p)))
	binary.BigEndian.PutUint32(b[12:16], crc32.ChecksumIEEE(p))
	binary.BigEndian.PutUint32(b[16:20], crc32.ChecksumIEEE(b[:16]))
	copy(b[headerSize:], p)
	return b, nil
}

func (db *DB) commit(s state) error {
	return db.commitIndexes(s, db.indexDefs)
}

func (db *DB) commitIndexes(s state, defs map[string][]Index) error {
	indexes, err := buildIndexes(s, defs)
	if err != nil {
		return err
	}
	batch := changes(db.data, s, db.indexDefs, defs)
	var b []byte
	if db.codecName == "" {
		b, err = aofRecord(batch)
	} else {
		b, err = db.customRecord(codecRecord{Batch: &batch})
	}
	if err != nil {
		return err
	}
	n, err := db.file.Write(b)
	if err == nil && n != len(b) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = db.file.Sync()
	}
	if err != nil {
		db.failed = true
		return err
	}
	live := estimatedLiveAfter(db.live, db.data, s, batch, db.indexDefs, defs)
	db.data = s
	db.indexDefs = defs
	db.indexData = indexes
	db.total += int64(len(b))
	db.live = live
	if db.live > db.total {
		db.live = db.total
	}
	if db.total > minCompactionSize && float64(db.total-db.live)/float64(db.total) >= db.threshold {
		_ = db.compact()
	}
	return nil
}

func (db *DB) check() error {
	if db.closed {
		return errors.New("jsondb: closed")
	}
	if db.failed {
		return errors.New("jsondb: write failed; reopen database")
	}
	return nil
}

func (db *DB) Collection(name string) *Collection { return &Collection{db: db, name: name} }

func (tx *Tx) Collection(name string) *Collection { return &Collection{tx: tx, name: name} }

// Begin starts an exclusive transaction. The caller must commit or roll it back.
func (db *DB) Begin(ctx context.Context) (*Tx, error) {
	if ctx == nil {
		return nil, errors.New("jsondb: nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	db.mu.Lock()
	if err := db.check(); err != nil {
		db.mu.Unlock()
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		db.mu.Unlock()
		return nil, err
	}
	s, err := cloneState(db.data)
	if err != nil {
		db.mu.Unlock()
		return nil, err
	}
	return &Tx{db: db, data: s, ctx: ctx, active: true}, nil
}

// Commit persists all transaction changes and releases the database lock.
func (tx *Tx) Commit() error {
	if tx == nil || !tx.active {
		return errors.New("jsondb: transaction closed")
	}
	if tx.managed {
		return errors.New("jsondb: transaction is managed by callback")
	}
	defer tx.finish()
	if err := tx.ctx.Err(); err != nil {
		return err
	}
	return tx.db.commit(tx.data)
}

// Rollback discards transaction changes and releases the database lock.
func (tx *Tx) Rollback() error {
	if tx == nil || !tx.active {
		return errors.New("jsondb: transaction closed")
	}
	if tx.managed {
		return errors.New("jsondb: transaction is managed by callback")
	}
	tx.finish()
	return nil
}

func (tx *Tx) finish() {
	tx.active = false
	tx.data = nil
	tx.db.mu.Unlock()
}

func (db *DB) Transaction(ctx context.Context, fn func(*Tx) error) error {
	if fn == nil {
		return errors.New("jsondb: nil callback")
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	tx.managed = true
	defer func() {
		tx.managed = false
		if tx.active {
			_ = tx.Rollback()
		}
	}()
	if err = fn(tx); err != nil {
		return err
	}
	tx.managed = false
	return tx.Commit()
}

func cloneState(s state) (state, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	var out state
	err = json.Unmarshal(b, &out)
	return out, err
}

func (db *DB) Close() error {
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.closed {
		return nil
	}
	db.closed = true
	return db.file.Close()
}

func (db *DB) Compact() error {
	db.mu.Lock()
	defer db.mu.Unlock()
	if err := db.check(); err != nil {
		return err
	}
	return db.compact()
}

func (db *DB) compact() error {
	var b []byte
	var err error
	if db.codecName == "" {
		b, err = makeRecord(db.data, db.indexDefs)
	} else {
		b, err = db.customRecord(codecRecord{Snapshot: &snapshot{Data: db.data, Indexes: db.indexDefs}})
	}
	if err != nil {
		return err
	}
	dir := filepath.Dir(db.path)
	f, err := os.CreateTemp(dir, ".jsondb-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		var n int
		n, err = f.Write(b)
		if err == nil && n != len(b) {
			err = io.ErrShortWrite
		}
	}
	if err == nil {
		err = f.Sync()
	}
	if err != nil {
		f.Close()
		return err
	}
	if err = os.Rename(name, db.path); err != nil {
		f.Close()
		return err
	}
	old := db.file
	db.file = f
	db.total = int64(len(b))
	db.live = db.total
	if err = old.Close(); err != nil {
		db.failed = true
		return err
	}
	d, err := os.Open(dir)
	if err == nil {
		err = d.Sync()
		closeErr := d.Close()
		if err == nil {
			err = closeErr
		}
	}
	if err != nil {
		db.failed = true
	}
	return err
}

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
