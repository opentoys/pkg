// Package docdb implements a single-file schema-defined binary document database.
package docdb

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type Select = map[string]bool
type Map = map[string]any
type state map[string]*collectionState
type Option func(*DB)

// WithCompactionThreshold sets the obsolete-record ratio for automatic compaction
// when the database file exceeds 32 MiB. The default is 0.5.
func WithCompactionThreshold(v float64) Option { return func(db *DB) { db.threshold = v } }

type DB struct {
	mu         contextRWMutex
	registryMu sync.RWMutex
	createMu   contextRWMutex
	commitMu   contextRWMutex
	operatorMu sync.RWMutex
	operators  map[string]Operator
	file       *os.File
	commitFile interface {
		io.Writer
		Sync() error
	}
	path           string
	data           state
	codecs         map[string]Codec
	codecName      string
	codecErr       error
	threshold      float64
	total, live    int64
	failed, closed bool
}

type Tx struct {
	db      *DB
	staged  map[string]map[string][]byte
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

type snapshotCollection struct {
	Definition definition
	Rows       map[string][]byte
}
type snapshot struct{ Collections []snapshotCollection }

func (db *DB) snapshot() *snapshot {
	s := &snapshot{Collections: make([]snapshotCollection, 0, len(db.data))}
	for _, c := range db.data {
		s.Collections = append(s.Collections, snapshotCollection{c.definition, c.rows})
	}
	sort.Slice(s.Collections, func(i, j int) bool { return s.Collections[i].Definition.Name < s.Collections[j].Definition.Name })
	return s
}
func (db *DB) loadSnapshot(s *snapshot) error {
	next := state{}
	for _, v := range s.Collections {
		if next[v.Definition.Name] != nil || v.Rows == nil {
			return errors.New("docdb: invalid snapshot")
		}
		c, err := makeCollection(v.Definition, v.Rows)
		if err != nil {
			return err
		}
		next[c.Name] = c
	}
	db.data = next
	return nil
}

func Open(path string, opts ...Option) (*DB, error) {
	db := &DB{path: path, data: state{}, threshold: 0.5}
	for _, opt := range opts {
		if opt == nil {
			return nil, errors.New("docdb: nil option")
		}
		opt(db)
	}
	if db.codecErr != nil {
		return nil, db.codecErr
	}
	if !(db.threshold > 0 && db.threshold < 1) {
		return nil, errors.New("docdb: threshold must be in (0, 1)")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	probe, err := os.OpenFile(absolute, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		probe.Close()
		return nil, err
	}
	db.path = resolved
	f := probe
	if err = lockDatabase(f); err != nil {
		f.Close()
		return nil, err
	}
	current, err := os.Stat(resolved)
	if err != nil {
		f.Close()
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !os.SameFile(current, opened) {
		f.Close()
		return nil, errors.New("docdb: database file changed while opening")
	}
	db.file = f
	if err = db.replay(); err != nil {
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
		magicBytes := min(n, len(recordMagic))
		if string(h[:magicBytes]) != string(recordMagic[:magicBytes]) {
			return fmt.Errorf("docdb: corrupt header at %d", off)
		}
		if n < headerSize {
			return db.truncate(off)
		}
		if crc32.ChecksumIEEE(h[:16]) != binary.BigEndian.Uint32(h[16:]) {
			return fmt.Errorf("docdb: corrupt header at %d", off)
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
			return fmt.Errorf("docdb: corrupt record at %d", off)
		}
		record, err := db.decodeRecord(payload)
		if err != nil {
			return fmt.Errorf("docdb: invalid codec record at %d: %w", off, err)
		}
		if record.Snapshot != nil {
			if err = db.loadSnapshot(record.Snapshot); err != nil {
				return err
			}
		} else {
			if err = db.replayBatch(*record.Batch); err != nil {
				return err
			}
		}
		off += int64(headerSize) + int64(length)
	}
	db.total = off
	if err := db.measureLive(); err != nil {
		return err
	}
	_, err = db.file.Seek(0, io.SeekEnd)
	return err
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
	b, err := (&DB{}).customRecord(codecRecord{Snapshot: db.snapshot()})
	if err != nil {
		return err
	}
	db.live = int64(len(b))
	if db.live > db.total {
		db.live = db.total
	}
	return nil
}

func (db *DB) check() error {
	if db.closed {
		return errors.New("docdb: closed")
	}
	if db.failed {
		return errors.New("docdb: write failed; reopen database")
	}
	return nil
}

func (db *DB) Collection(name string) *Collection { return &Collection{db: db, name: name} }

func (tx *Tx) Collection(name string) *Collection { return &Collection{tx: tx, name: name} }

// Begin starts an exclusive transaction. The caller must commit or roll it back.
func (db *DB) Begin(ctx context.Context) (*Tx, error) {
	if ctx == nil {
		return nil, errors.New("docdb: nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := db.mu.LockContext(ctx); err != nil {
		return nil, err
	}
	if err := db.check(); err != nil {
		db.mu.Unlock()
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		db.mu.Unlock()
		return nil, err
	}
	return &Tx{db: db, staged: map[string]map[string][]byte{}, ctx: ctx, active: true}, nil
}

// Commit persists all transaction changes and releases the database lock.
func (tx *Tx) Commit() error {
	if tx == nil || !tx.active {
		return errors.New("docdb: transaction closed")
	}
	if tx.managed {
		return errors.New("docdb: transaction is managed by callback")
	}
	defer tx.finish()
	if err := tx.ctx.Err(); err != nil {
		return err
	}
	err := tx.commit()
	if err == nil && tx.db.total > minCompactionSize && float64(tx.db.total-tx.db.live)/float64(tx.db.total) >= tx.db.threshold {
		_ = tx.db.compact()
	}
	return err
}

// Rollback discards transaction changes and releases the database lock.
func (tx *Tx) Rollback() error {
	if tx == nil || !tx.active {
		return errors.New("docdb: transaction closed")
	}
	if tx.managed {
		return errors.New("docdb: transaction is managed by callback")
	}
	tx.finish()
	return nil
}

func (tx *Tx) finish() {
	tx.active = false
	tx.staged = nil
	tx.db.mu.Unlock()
}

func (db *DB) Transaction(ctx context.Context, fn func(*Tx) error) error {
	if fn == nil {
		return errors.New("docdb: nil callback")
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
	b, err := db.customRecord(codecRecord{Snapshot: db.snapshot()})
	if err != nil {
		return err
	}
	dir := filepath.Dir(db.path)
	f, err := os.CreateTemp(dir, ".docdb-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = lockDatabase(f); err != nil {
		f.Close()
		return err
	}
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
	binary.BigEndian.PutUint64(b[:8], uint64(time.Now().UnixMilli()))
	if _, err := rand.Read(b[8:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (db *DB) appendBatch(ctx context.Context, batch aofBatch) (int, error) {
	b, err := db.customRecord(codecRecord{Batch: &batch})
	if err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	f := db.commitFile
	if f == nil {
		f = db.file
	}
	n, err := f.Write(b)
	if err == nil && n != len(b) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = f.Sync()
	}
	if err != nil {
		db.failed = true
		return 0, err
	}
	return len(b), nil
}

func (db *DB) finishWrite(n int, live int64) {
	db.total += int64(n)
	db.live = min(live, db.total)
}
func (db *DB) autoCompact() {
	db.mu.RLock()
	db.commitMu.Lock()
	needed := !db.failed && db.total > minCompactionSize && float64(db.total-db.live)/float64(db.total) >= db.threshold
	db.commitMu.Unlock()
	db.mu.RUnlock()
	if !needed {
		return
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.check() == nil && db.total > minCompactionSize && float64(db.total-db.live)/float64(db.total) >= db.threshold {
		_ = db.compact()
	}
}
