package jsondb

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
)

type aofOperation struct {
	Collection string   `json:"collection"`
	ID         string   `json:"id,omitempty"`
	Insert     Map      `json:"insert,omitempty"`
	Set        Map      `json:"set,omitempty"`
	Unset      []string `json:"unset,omitempty"`
	Delete     bool     `json:"delete,omitempty"`
}

type aofBatch struct {
	Operations     []aofOperation     `json:"ops"`
	IndexesChanged bool               `json:"indexes_changed,omitempty"`
	Indexes        map[string][]Index `json:"indexes,omitempty"`
}

func changes(old, next state, oldDefs, nextDefs map[string][]Index) aofBatch {
	var batch aofBatch
	if !reflect.DeepEqual(oldDefs, nextDefs) {
		batch.IndexesChanged = true
		batch.Indexes = nextDefs
	}
	names := make([]string, 0, len(next))
	for name := range next {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		docs := next[name]
		before, existed := old[name]
		if !existed && len(docs) == 0 {
			batch.Operations = append(batch.Operations, aofOperation{Collection: name})
		}
		ids := make([]string, 0, len(docs))
		for id := range docs {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			d := docs[id]
			prev, exists := before[id]
			if !exists {
				batch.Operations = append(batch.Operations, aofOperation{Collection: name, ID: id, Insert: d})
				continue
			}
			op := aofOperation{Collection: name, ID: id}
			for k, v := range d {
				if oldValue, ok := prev[k]; !ok || !reflect.DeepEqual(oldValue, v) {
					if op.Set == nil {
						op.Set = Map{}
					}
					op.Set[k] = v
				}
			}
			for k := range prev {
				if _, ok := d[k]; !ok {
					op.Unset = append(op.Unset, k)
				}
			}
			if len(op.Set) != 0 || len(op.Unset) != 0 {
				sort.Strings(op.Unset)
				batch.Operations = append(batch.Operations, op)
			}
		}
		for id := range before {
			if _, ok := docs[id]; !ok {
				batch.Operations = append(batch.Operations, aofOperation{Collection: name, ID: id, Delete: true})
			}
		}
	}
	return batch
}

func (db *DB) applyByteBatch(batch aofBatch) error {
	for _, op := range batch.Operations {
		if op.Collection == "" {
			return errors.New("jsondb: invalid AOF collection")
		}
		docs := db.data[op.Collection]
		if op.ID == "" {
			if op.Insert != nil || op.Delete || len(op.Set) != 0 || len(op.Unset) != 0 || docs != nil {
				return errors.New("jsondb: invalid AOF collection creation")
			}
			db.data[op.Collection] = map[string][]byte{}
			continue
		}
		if op.Insert != nil {
			if op.Delete || len(op.Set) != 0 || len(op.Unset) != 0 || op.Insert[Id] != op.ID {
				return errors.New("jsondb: invalid AOF insert")
			}
			if _, exists := docs[op.ID]; exists {
				return errors.New("jsondb: duplicate AOF insert")
			}
			encoded, err := db.encodeDocument(op.Insert)
			if err != nil {
				return err
			}
			if docs == nil {
				docs = map[string][]byte{}
				db.data[op.Collection] = docs
			}
			docs[op.ID] = encoded
			continue
		}
		data, exists := docs[op.ID]
		if !exists {
			return fmt.Errorf("jsondb: AOF document %q missing", op.ID)
		}
		if op.Delete {
			if len(op.Set) != 0 || len(op.Unset) != 0 {
				return errors.New("jsondb: invalid AOF delete")
			}
			delete(docs, op.ID)
			continue
		}
		if len(op.Set) == 0 && len(op.Unset) == 0 {
			return errors.New("jsondb: empty AOF update")
		}
		for key := range op.Set {
			if key == Id {
				return errors.New("jsondb: invalid AOF update")
			}
		}
		for _, key := range op.Unset {
			if key == Id {
				return errors.New("jsondb: invalid AOF update")
			}
		}
		data = bytes.Clone(data)
		for key, value := range op.Set {
			next, err := db.memCodec.Set(data, key, value)
			if err != nil {
				return err
			}
			data = next
		}
		for _, key := range op.Unset {
			next, err := db.memCodec.Delete(data, key)
			if err != nil {
				return err
			}
			data = next
		}
		docs[op.ID] = cloneDocumentBytes(data)
	}
	return nil
}

func estimatedLiveAfter(live int64, old, next state, batch aofBatch, oldDefs, nextDefs map[string][]Index) int64 {
	size := func(v any) int64 { b, _ := json.Marshal(v); return int64(len(b)) }
	if live == 0 {
		live = headerSize + 2
	}
	seen := map[string]bool{}
	for _, op := range batch.Operations {
		if old[op.Collection] == nil && !seen[op.Collection] {
			seen[op.Collection] = true
			live += size(op.Collection) + 3
		}
		if op.ID == "" {
			continue
		}
		before, had := old[op.Collection][op.ID]
		after, has := next[op.Collection][op.ID]
		if had {
			live -= size(op.ID) + size(before) + 2
		}
		if has {
			live += size(op.ID) + size(after) + 2
		}
	}
	if batch.IndexesChanged {
		live += size(nextDefs) - size(oldDefs)
	}
	if live < 0 {
		return 0
	}
	return live
}
