package docdb

import (
	"context"
	"errors"
	"io"
	"os"
)

// Buckup writes a snapshot of the current in-memory state to w in docdb format.
// The caller owns w and must not use the open database file as the destination.
// Writer methods must not call methods on the same database.
func (db *DB) Buckup(ctx context.Context, w io.Writer) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if w == nil {
		return errors.New("docdb: nil backup writer")
	}
	db.mu.Lock()
	defer db.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if db.closed {
		return errors.New("docdb: closed")
	}
	if f, ok := w.(*os.File); ok {
		if f == nil {
			return errors.New("docdb: nil backup writer")
		}
		src, err := db.file.Stat()
		if err != nil {
			return err
		}
		dst, err := f.Stat()
		if err != nil {
			return err
		}
		if os.SameFile(src, dst) {
			return errors.New("docdb: backup destination is the database file")
		}
	}
	_, err := db.writeBackup(ctx, w)
	return err
}

const (
	backupBatchRows  = 10000
	backupBatchBytes = 1 << 20
)

// writeBackup requires a stable database state, protected by the caller.
func (db *DB) writeBackup(ctx context.Context, w io.Writer) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	current := db.snapshot()
	definitions := &snapshot{Collections: make([]snapshotCollection, len(current.Collections))}
	for i, c := range current.Collections {
		definitions.Collections[i] = snapshotCollection{Definition: c.Definition, Rows: map[string][]byte{}}
	}
	var written int64
	write := func(record codecRecord) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := db.customRecord(record)
		if err != nil {
			return err
		}
		if err := writeSnapshot(ctx, w, data); err != nil {
			return err
		}
		written += int64(len(data))
		return nil
	}
	if err := write(codecRecord{Snapshot: definitions}); err != nil {
		return 0, err
	}
	batch := aofBatch{}
	var batchBytes int64
	flush := func() error {
		if len(batch.Operations) == 0 {
			return nil
		}
		if err := write(codecRecord{Batch: &batch}); err != nil {
			return err
		}
		batch.Operations = nil
		batchBytes = 0
		return nil
	}
	for _, c := range current.Collections {
		for id, row := range c.Rows {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			size := int64(len(c.Definition.Name)) + int64(len(id)) + int64(len(row)) + 32
			if len(batch.Operations) > 0 && (len(batch.Operations) >= backupBatchRows || batchBytes+size > backupBatchBytes) {
				if err := flush(); err != nil {
					return 0, err
				}
			}
			batch.Operations = append(batch.Operations, aofOperation{Collection: c.Definition.Name, ID: id, Row: row, Insert: true})
			batchBytes += size
		}
	}
	if err := flush(); err != nil {
		return 0, err
	}
	return written, nil
}

func writeSnapshot(ctx context.Context, w io.Writer, data []byte) error {
	for len(data) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		part := data
		if len(part) > 32*1024 {
			part = part[:32*1024]
		}
		n, err := w.Write(part)
		if err != nil {
			return err
		}
		if n != len(part) {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return ctx.Err()
}
