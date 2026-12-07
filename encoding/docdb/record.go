package docdb

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
)

func appendBytes(dst, value []byte) []byte {
	dst = binary.AppendUvarint(dst, uint64(len(value)))
	return append(dst, value...)
}
func recordEncode(record codecRecord) ([]byte, error) {
	var out []byte
	if record.Batch != nil {
		if record.Batch.Schema != nil {
			if len(record.Batch.Operations) != 0 {
				return nil, errors.New("docdb: mixed schema and data batch")
			}
			data, err := json.Marshal(record.Batch.Schema)
			if err != nil {
				return nil, err
			}
			return appendBytes([]byte{1}, data), nil
		}
		out = binary.AppendUvarint([]byte{2}, uint64(len(record.Batch.Operations)))
		for _, op := range record.Batch.Operations {
			out = appendBytes(out, []byte(op.Collection))
			out = appendBytes(out, []byte(op.ID))
			var flags byte
			if op.Insert {
				flags |= 1
			}
			if op.Delete {
				flags |= 2
			}
			if op.Row != nil {
				flags |= 4
			}
			out = append(out, flags)
			if op.Row != nil {
				out = appendBytes(out, op.Row)
			}
		}
		return out, nil
	}
	if record.Snapshot == nil {
		return nil, errors.New("docdb: invalid record")
	}
	out = binary.AppendUvarint([]byte{3}, uint64(len(record.Snapshot.Collections)))
	for _, c := range record.Snapshot.Collections {
		data, err := json.Marshal(c.Definition)
		if err != nil {
			return nil, err
		}
		out = appendBytes(out, data)
		out = binary.AppendUvarint(out, uint64(len(c.Rows)))
		ids := make([]string, 0, len(c.Rows))
		for id := range c.Rows {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			out = appendBytes(out, []byte(id))
			out = appendBytes(out, c.Rows[id])
		}
	}
	return out, nil
}

type recordReader struct {
	data []byte
	err  error
}

func (r *recordReader) number() uint64 {
	if r.err != nil {
		return 0
	}
	n, size := binary.Uvarint(r.data)
	if size <= 0 {
		r.err = errors.New("docdb: invalid record length")
		return 0
	}
	r.data = r.data[size:]
	return n
}
func (r *recordReader) bytes() []byte {
	n := r.number()
	if r.err != nil {
		return nil
	}
	if n > uint64(len(r.data)) {
		r.err = errors.New("docdb: short record")
		return nil
	}
	b := r.data[:int(n)]
	r.data = r.data[int(n):]
	return b
}
func (r *recordReader) count() int {
	n := r.number()
	if n > uint64(len(r.data)) {
		r.err = errors.New("docdb: invalid record count")
		return 0
	}
	return int(n)
}
func recordDecode(data []byte) (codecRecord, error) {
	var record codecRecord
	if len(data) == 0 {
		return record, errors.New("docdb: empty record")
	}
	kind := data[0]
	r := recordReader{data: data[1:]}
	switch kind {
	case 1:
		record.Batch = &aofBatch{Schema: &schemaChange{}}
		if err := json.Unmarshal(r.bytes(), record.Batch.Schema); err != nil {
			return record, err
		}
	case 2:
		record.Batch = &aofBatch{}
		count := r.count()
		for i := 0; i < count && r.err == nil; i++ {
			op := aofOperation{Collection: string(r.bytes()), ID: string(r.bytes())}
			if len(r.data) == 0 {
				r.err = errors.New("docdb: missing operation flags")
				break
			}
			flags := r.data[0]
			r.data = r.data[1:]
			if flags&^7 != 0 {
				r.err = errors.New("docdb: invalid operation flags")
				break
			}
			op.Insert, op.Delete = flags&1 != 0, flags&2 != 0
			if flags&4 != 0 {
				op.Row = append([]byte{}, r.bytes()...)
			}
			record.Batch.Operations = append(record.Batch.Operations, op)
		}
	case 3:
		record.Snapshot = &snapshot{}
		count := r.count()
		for i := 0; i < count && r.err == nil; i++ {
			var c snapshotCollection
			if err := json.Unmarshal(r.bytes(), &c.Definition); err != nil {
				return record, err
			}
			c.Rows = map[string][]byte{}
			rows := r.count()
			for j := 0; j < rows && r.err == nil; j++ {
				id := string(r.bytes())
				row := append([]byte{}, r.bytes()...)
				if _, ok := c.Rows[id]; ok {
					r.err = errors.New("docdb: duplicate snapshot ID")
					break
				}
				c.Rows[id] = row
			}
			record.Snapshot.Collections = append(record.Snapshot.Collections, c)
		}
	default:
		return record, errors.New("docdb: invalid record type")
	}
	if r.err != nil {
		return record, r.err
	}
	if len(r.data) != 0 {
		return record, errors.New("docdb: trailing record data")
	}
	return record, nil
}
