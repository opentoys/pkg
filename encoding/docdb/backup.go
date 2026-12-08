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

// writeBackup requires the database lock to be held by the caller.
func (db *DB) writeBackup(ctx context.Context, w io.Writer) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	data, err := db.customRecord(codecRecord{Snapshot: db.snapshot()})
	if err != nil {
		return 0, err
	}
	if err := writeSnapshot(ctx, w, data); err != nil {
		return 0, err
	}
	return len(data), nil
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
