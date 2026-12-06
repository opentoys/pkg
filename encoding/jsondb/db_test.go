package jsondb

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestData(t *testing.T) {
	ctx := context.Background()
	db, e := Open(filepath.Join(t.TempDir(), "data.db"), WithCodec("jsonzip", JsonZip{}))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()

	user := db.Collection("users")
	// post := db.Collection("posts")
	// comment := db.Collection("comments")

	user.CreateIndex(ctx, "phone", IndexUnique)
	// user.CreateIndex(ctx, "name", IndexSkipTable)

	fmt.Println(user.Indexes(ctx))

	var users = make([]Map, 0, 10000)
	for k := range 10000 {
		s := strconv.FormatInt(int64(k), 10)
		users = append(users, Map{
			"name":        "hello " + s,
			"phone":       "5234567892m" + s,
			"pwd":         fmt.Sprintf("%x", md5.Sum([]byte(s))),
			"created_on":  time.Now().Format(time.DateTime),
			"modified_on": time.Now().Format(time.DateTime),
		})
	}
	var now = time.Now()
	fmt.Println(user.Insert(ctx, users...))
	fmt.Println(time.Since(now))

	user.Update(ctx, Map{"phone": "523456789 1"}, Map{"name": "asdkjxxxxx"})

	now = time.Now()
	rows, err := user.Aggregate(ctx, []Map{
		{OpMatch: Map{"name": Map{OpGte: "hello 1200"}}},
		{OpGroup: Map{Id: nil, "count": Map{OpCount: Map{}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	count := float64(0)
	if len(rows) > 0 {
		count = rows[0]["count"].(float64)
	}
	fmt.Println("count:", count)
	fmt.Println(time.Since(now))

	now = time.Now()
	// fmt.Println(user.Find(ctx, Map{"phone": "5234567891"}, Select{}))
	fmt.Println(user.Find(ctx, Map{"name": Map{OpGte: "hello 9980"}, OpSort: Map{"name": OpAsc}}))
	fmt.Println(time.Since(now))

}

func TestDatabaseIsolation(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := Open(filepath.Join(dir, "a"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open(filepath.Join(dir, "b"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := a.Collection("items").Insert(ctx, Map{"_id": "same", "value": "a"}); err != nil {
		t.Fatal(err)
	}
	if err := b.Collection("items").Insert(ctx, Map{"_id": "same", "value": "b"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Collection("items").Delete(ctx, nil); err != nil {
		t.Fatal(err)
	}
	docs, err := b.Collection("items").Find(ctx, nil)
	if err != nil || len(docs) != 1 || docs[0]["value"] != "b" {
		t.Fatalf("other database changed: %v %v", docs, err)
	}
}

func TestCustomOperatorErrorsOnNonmatchingDocuments(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("items")
	if err := c.Insert(ctx, Map{"_id": "a", "group": "selected", "value": "ok"}, Map{"_id": "b", "group": "other", "value": "error"}); err != nil {
		t.Fatal(err)
	}
	want := errors.New("operator failure")
	if err := db.RegisterOperator("$check", func(value any, _ bool, _ any) (bool, error) {
		if value == "error" {
			return false, want
		}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	_, err = c.Find(ctx, Map{"group": "selected", "value": Map{"$check": true}})
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want operator error", err)
	}
}

func TestCRUDTransactionAndRecovery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	c := db.Collection("users")
	if e = c.Insert(ctx, Map{"_id": "a", "age": 2, "team": "x"}, Map{"_id": "b", "age": 4, "team": "x"}, Map{"_id": "c", "age": 6, "team": "y"}); e != nil {
		t.Fatal(e)
	}
	if e = c.Insert(ctx, Map{"_id": "d"}, Map{"_id": "a"}); e == nil {
		t.Fatal("duplicate accepted")
	}
	docs, e := c.Find(ctx, Map{"$and": []any{Map{"age": Map{"$gte": 2, "$lt": 6}}, Map{"team": Map{"$in": []any{"x"}}}}, OpSort: Map{"age": false}, OpSkip: 1, OpLimit: 1})
	if e != nil || len(docs) != 1 || docs[0]["_id"] != "a" {
		t.Fatalf("list: %v %v", docs, e)
	}
	if _, e = c.Find(ctx, Map{"age": Map{"$bad": 1}}); e == nil {
		t.Fatal("unsupported filter")
	}
	if n, e := c.Update(ctx, Map{"age": Map{"$gt": 2}}, Map{"age": Map{"$inc": 1}, "active": true}); e != nil || n != 2 {
		t.Fatalf("update %d %v", n, e)
	}
	groups, e := c.Aggregate(ctx, []Map{{"$group": Map{"_id": "$team", "total": Map{"$sum": "$age"}, "count": Map{"$sum": 1}, "mean": Map{"$avg": "$age"}, "min": Map{"$min": "$age"}, "max": Map{"$max": "$age"}}}})
	if e != nil || len(groups) != 2 || groups[0]["total"] != float64(7) || groups[0]["mean"] != float64(3.5) {
		t.Fatalf("aggregate %v %v", groups, e)
	}
	rollback := errors.New("rollback")
	e = db.Transaction(ctx, func(tx *Tx) error {
		if e := tx.Collection("other").Insert(ctx, Map{"_id": "z"}); e != nil {
			return e
		}
		return rollback
	})
	if !errors.Is(e, rollback) {
		t.Fatal(e)
	}
	if d, _ := db.Collection("other").Find(ctx, nil); len(d) != 0 {
		t.Fatal(d)
	}
	e = db.Transaction(ctx, func(tx *Tx) error {
		if e := tx.Collection("other").Insert(ctx, Map{"_id": "z"}); e != nil {
			return e
		}
		_, e := tx.Collection("users").Delete(ctx, Map{"_id": "a"})
		return e
	})
	if e != nil {
		t.Fatal(e)
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	e = db.Transaction(cancelCtx, func(tx *Tx) error {
		if e := tx.Collection("other").Insert(ctx, Map{"_id": "cancel"}); e != nil {
			return e
		}
		cancel()
		return nil
	})
	if !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if e = db.Compact(); e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	db, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	docs, e = db.Collection("users").Find(ctx, nil)
	if e != nil || len(docs) != 2 {
		t.Fatalf("recovery %v %v", docs, e)
	}
	docs, e = db.Collection("other").Find(ctx, nil)
	if e != nil || len(docs) != 1 {
		t.Fatalf("transaction recovery %v %v", docs, e)
	}
}

func TestTailAndCorruption(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, e := Open(path, WithCompactionThreshold(0.99))
	if e != nil {
		t.Fatal(e)
	}
	if e = db.Collection("x").Insert(ctx, Map{"_id": "a"}); e != nil {
		t.Fatal(e)
	}
	first, _ := os.ReadFile(path)
	if e = db.Collection("x").Insert(ctx, Map{"_id": "b"}); e != nil {
		t.Fatal(e)
	}
	db.Close()
	all, _ := os.ReadFile(path)
	if e = os.WriteFile(path, all[:len(all)-3], 0600); e != nil {
		t.Fatal(e)
	}
	db, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	docs, _ := db.Collection("x").Find(ctx, nil)
	if len(docs) != 1 {
		t.Fatal(docs)
	}
	db.Close()
	first[headerSize] ^= 1
	if e = os.WriteFile(path, first, 0600); e != nil {
		t.Fatal(e)
	}
	if db, e = Open(path); e == nil {
		db.Close()
		t.Fatal("corruption accepted")
	}
}

func TestWriteFailureAndAtomicUpdate(t *testing.T) {
	ctx := context.Background()
	db, e := Open(filepath.Join(t.TempDir(), "db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	c := db.Collection("x")
	if e = c.Insert(ctx, Map{"_id": "a", "n": 1}, Map{"_id": "b", "n": "bad"}); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Update(ctx, nil, Map{"n": Map{"$inc": 1}}); e == nil {
		t.Fatal("invalid update accepted")
	}
	d, _ := c.Find(ctx, Map{"_id": "a"})
	if d[0]["n"] != float64(1) {
		t.Fatal(d)
	}
	db.file.Close()
	if e = c.Insert(ctx, Map{"_id": "c"}); e == nil {
		t.Fatal("write succeeded")
	}
	if e = c.Insert(ctx, Map{"_id": "d"}); e == nil {
		t.Fatal("write after failure succeeded")
	}
}

func TestAutomaticCompaction(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	c := db.Collection("items")
	if err = c.Insert(ctx, Map{"_id": "a", "n": 1}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if _, err = c.Update(ctx, nil, Map{"n": Map{"$inc": 1}}); err != nil {
			t.Fatal(err)
		}
	}
	if db.total == db.live {
		t.Fatal("small database was compacted")
	}
	// Write valid snapshots that put the log exactly at the size boundary.
	small := state{"items": {"a": {"_id": "a", "n": float64(5)}}}
	large := state{"items": {"a": {"_id": "a", "padding": ""}}}
	smallRecord, err := aofRecord(changes(large, small, db.indexDefs, db.indexDefs))
	if err != nil {
		t.Fatal(err)
	}
	largeRecord, err := aofRecord(changes(db.data, large, db.indexDefs, db.indexDefs))
	if err != nil {
		t.Fatal(err)
	}
	large["items"]["a"]["padding"] = strings.Repeat("x", int(minCompactionSize-db.total-int64(len(smallRecord))-int64(len(largeRecord))))
	if err = db.commit(large); err != nil {
		t.Fatal(err)
	}
	if err = db.commit(small); err != nil {
		t.Fatal(err)
	}
	if db.total != minCompactionSize {
		t.Fatalf("compacted at size boundary: %d", db.total)
	}
	if err = db.commit(small); err != nil {
		t.Fatal(err)
	}
	if db.total != db.live {
		t.Fatalf("automatic compaction did not run: total=%d live=%d", db.total, db.live)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	docs, err := db.Collection("items").Find(ctx, nil)
	if err != nil || len(docs) != 1 || docs[0]["n"] != float64(5) {
		t.Fatalf("reopen: %v %v", docs, err)
	}
}

func TestExplicitTransaction(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c := tx.Collection("items")
	if err = c.Insert(ctx, Map{"_id": "a"}); err != nil {
		t.Fatal(err)
	}
	if err = tx.Collection("other").Insert(ctx, Map{"_id": "b"}); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err == nil {
		t.Fatal("second commit succeeded")
	}
	if err = tx.Rollback(); err == nil {
		t.Fatal("rollback after commit succeeded")
	}
	if _, err = c.Find(ctx, nil); err == nil {
		t.Fatal("closed transaction still usable")
	}
	tx, err = db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Collection("items").Insert(ctx, Map{"_id": "discard"}); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	tx, err = db.Begin(cancelled)
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Collection("items").Insert(ctx, Map{"_id": "cancel"}); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err = tx.Commit(); !errors.Is(err, context.Canceled) {
		t.Fatalf("commit: %v", err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"items", "other"} {
		docs, e := db.Collection(name).Find(ctx, nil)
		if e != nil || len(docs) != 1 {
			t.Fatalf("%s: %v, %v", name, docs, e)
		}
	}
}

func TestTransactionCallbackOwnsLifecycle(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	expected := errors.New("abort")
	err = db.Transaction(ctx, func(tx *Tx) error {
		if err := tx.Collection("x").Insert(ctx, Map{"_id": "a"}); err != nil {
			return err
		}
		if tx.Commit() == nil || tx.Rollback() == nil {
			t.Fatal("managed transaction ended early")
		}
		return expected
	})
	if !errors.Is(err, expected) {
		t.Fatal(err)
	}
	docs, err := db.Collection("x").Find(ctx, nil)
	if err != nil || len(docs) != 0 {
		t.Fatalf("rollback: %v, %v", docs, err)
	}
}

func TestFieldUpdates(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("x")
	if err = c.Insert(ctx, Map{"_id": "a", "age": 2, "obsolete": true}); err != nil {
		t.Fatal(err)
	}
	n, err := c.Update(ctx, nil, Map{"age": Map{"$inc": 1}, "active": true, "obsolete": Map{"$unset": true}, "nested": Map{"x": 1}, "literal": Map{"$set": Map{"$inc": 3}}})
	if err != nil || n != 1 {
		t.Fatalf("update: %d %v", n, err)
	}
	docs, err := c.Find(ctx, nil)
	if err != nil || docs[0]["age"] != float64(3) || docs[0]["active"] != true || docs[0]["obsolete"] != nil || docs[0]["nested"].(map[string]any)["x"] != float64(1) || docs[0]["literal"].(map[string]any)["$inc"] != float64(3) {
		t.Fatalf("document: %v %v", docs, err)
	}
	for _, update := range []Map{{"n": Map{"$unknown": 1}}, {"n": Map{"$inc": "x"}}, {"n": Map{"$inc": 1, "$set": 2}}, {"_id": "changed"}} {
		if _, err := c.Update(ctx, Map{"_id": "missing"}, update); err == nil {
			t.Fatalf("accepted invalid update: %v", update)
		}
	}
}

func TestAggregatePipeline(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("users")
	if err := c.Insert(ctx, Map{"_id": "a", "team": "x", "age": 20}, Map{"_id": "b", "team": "x", "age": 30}, Map{"_id": "c", "team": "y", "age": 40}, Map{"_id": "d", "team": "y", "age": 10}); err != nil {
		t.Fatal(err)
	}
	rows, err := c.Aggregate(ctx, []Map{
		{"$match": Map{"age": Map{"$gte": 18}}},
		{"$group": Map{"_id": "$team", "count": Map{"$sum": 1}, "total": Map{"$sum": "$age"}, "avg": Map{"$avg": "$age"}, "count2": Map{"$count": Map{}}}},
		{"$match": Map{"count": Map{"$gte": 1}}}, {"$sort": Map{"total": -1}}, {"$skip": 1}, {"$limit": 1},
	})
	if err != nil || len(rows) != 1 || rows[0]["_id"] != "y" || rows[0]["total"] != float64(40) || rows[0]["count2"] != float64(1) {
		t.Fatalf("pipeline: %v %v", rows, err)
	}
	rows, err = c.Aggregate(ctx, []Map{{"$group": Map{"_id": nil, "n": Map{"$sum": 1}}}})
	if err != nil || len(rows) != 1 || rows[0]["n"] != float64(4) {
		t.Fatalf("count: %v %v", rows, err)
	}
	for _, pipeline := range [][]Map{{{"$bad": 1}}, {{"$group": Map{"_id": nil, "n": Map{"$bad": 1}}}}, {{"$sort": Map{"age": 0}}}, {{"$limit": 0}}, {{"$match": Map{"age": Map{"$bad": 1}}}}} {
		if _, err := c.Aggregate(ctx, pipeline); err == nil {
			t.Fatalf("accepted %v", pipeline)
		}
	}
}

func TestNin(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("items")
	if err = c.Insert(ctx, Map{"_id": "a", "status": "active"}, Map{"_id": "b", "status": "disabled"}, Map{"_id": "c"}, Map{"_id": "d", "status": []any{"disabled"}}); err != nil {
		t.Fatal(err)
	}
	rows, err := c.Find(ctx, Map{"status": Map{OpNin: []string{"disabled"}}})
	if err != nil || len(rows) != 3 || rows[0]["_id"] != "a" || rows[1]["_id"] != "c" || rows[2]["_id"] != "d" {
		t.Fatalf("$nin: %v %v", rows, err)
	}
	rows, err = c.Aggregate(ctx, []Map{{"$match": Map{"status": Map{"$nin": []any{}}}}})
	if err != nil || len(rows) != 4 {
		t.Fatalf("empty $nin: %v %v", rows, err)
	}
	if _, err = c.Find(ctx, Map{"status": Map{"$nin": "disabled"}}); err == nil {
		t.Fatal("accepted non-array $nin")
	}
}

func TestFindOperators(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("x")
	if err = c.Insert(ctx, Map{"_id": "a", "age": 21, "name": "Alice"}, Map{"_id": "b", "age": 30, "name": "Bob"}, Map{"_id": "c", "age": 15, "name": "Amy"}); err != nil {
		t.Fatal(err)
	}
	rows, err := c.Find(ctx, Map{"age": Map{OpGt: 18}, "name": Map{OpRegex: "^A", OpType: "string"}, OpSort: Map{"age": false}, OpSkip: 0, OpLimit: 1})
	if err != nil || len(rows) != 1 || rows[0]["_id"] != "a" {
		t.Fatalf("find: %v %v", rows, err)
	}
	rows, err = c.Find(ctx, Map{OpNor: []Map{{"name": "Bob"}}, "age": Map{OpNot: Map{OpLt: 18}}})
	if err != nil || len(rows) != 1 || rows[0]["_id"] != "a" {
		t.Fatalf("logic: %v %v", rows, err)
	}
	for _, q := range []Map{{OpSkip: -1}, {OpLimit: 1.5}, {OpSort: Map{"age": 0}}, {"name": Map{OpRegex: "["}}, {"name": Map{OpType: "date"}}} {
		if _, err := c.Find(ctx, q); err == nil {
			t.Fatalf("accepted %v", q)
		}
	}
	if _, err = c.Update(ctx, Map{"_id": "a"}, Map{"age": Map{OpDcr: 2}}); err != nil {
		t.Fatal(err)
	}
	rows, err = c.Find(ctx, Map{"_id": "a"})
	if err != nil || rows[0]["age"] != float64(19) {
		t.Fatalf("decrement: %v %v", rows, err)
	}
}

func TestFindProjection(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("x")
	if err = c.Insert(ctx, Map{"_id": "a", "name": "Alice", "age": 30, "nested": Map{"x": 1}}, Map{"_id": "b", "name": "Bob", "age": 20}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		projection any
		want       Map
	}{
		{nil, Map{"_id": "a", "name": "Alice", "age": float64(30), "nested": Map{"x": float64(1)}}},
		{Select{}, Map{"_id": "a", "name": "Alice", "age": float64(30), "nested": Map{"x": float64(1)}}},
		{Select{"name": true, "missing": true}, Map{"name": "Alice"}},
		{Select{"age": false, "_id": false}, Map{"name": "Alice", "nested": Map{"x": float64(1)}}},
		{Select{"name": true, "age": false}, Map{"name": "Alice"}},
		{Map{"name": true}, Map{"name": "Alice"}},
		{Map{"age": false, "_id": false}, Map{"name": "Alice", "nested": Map{"x": float64(1)}}},
		{Select{"missing": true}, Map{}},
	} {
		rows, e := c.Find(ctx, Map{"_id": "a", OpSelect: tc.projection})
		if e != nil || len(rows) != 1 || !reflect.DeepEqual(rows[0], tc.want) {
			t.Fatalf("projection %v: %v %v", tc.projection, rows, e)
		}
	}
	for _, projection := range []any{42, "name", []any{}, Map{"name": 1}, Map{"name": nil}} {
		for _, collection := range []*Collection{c, db.Collection("empty")} {
			if _, err := collection.Find(ctx, Map{OpSelect: projection}); err == nil {
				t.Fatalf("accepted invalid projection %v", projection)
			}
		}
	}
	if err := db.RegisterOperator(OpSelect, func(any, bool, any) (bool, error) { return true, nil }); err == nil {
		t.Fatal("registered reserved $select")
	}
	rows, err := c.Find(ctx, Map{OpSort: Map{"age": false}, OpLimit: 1, OpSelect: Select{"name": true}})
	if err != nil || len(rows) != 1 || rows[0]["name"] != "Alice" {
		t.Fatalf("sort before projection: %v %v", rows, err)
	}
	rows[0]["name"] = "changed"
	all, err := c.Find(ctx, Map{"_id": "a"})
	if err != nil || all[0]["name"] != "Alice" {
		t.Fatalf("modified stored document: %v %v", all, err)
	}
}

func TestArrayOperators(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("x")
	if err := c.Insert(ctx, Map{"_id": "a", "tags": []any{"go", "go2"}}, Map{"_id": "b", "tags": []any{}}, Map{"_id": "c", "tags": "go"}, Map{"_id": "d"}, Map{"_id": "e", "tags": []any{Map{"x": 1}}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		filter Map
		ids    []string
	}{
		{Map{"tags": Map{OpSize: 2}}, []string{"a"}},
		{Map{"tags": Map{OpSize: Map{OpGt: 0, OpLte: 1}}}, []string{"e"}},
		{Map{"tags": Map{OpSize: Map{OpNe: 2}}}, []string{"b", "e"}},
		{Map{"tags": Map{OpInclude: "go"}}, []string{"a"}},
		{Map{"tags": Map{OpInclude: Map{OpRegex: "^go[0-9]$"}}}, []string{"a"}},
		{Map{"tags": Map{OpInclude: Map{"x": 1}}}, []string{"e"}},
	} {
		rows, e := c.Find(ctx, tc.filter)
		if e != nil || len(rows) != len(tc.ids) {
			t.Fatalf("%v: %v %v", tc.filter, rows, e)
		}
		for i, id := range tc.ids {
			if rows[i]["_id"] != id {
				t.Fatalf("%v: %v", tc.filter, rows)
			}
		}
	}
	for _, filter := range []Map{{"tags": Map{OpSize: -1}}, {"tags": Map{OpSize: Map{OpGt: 1.5}}}, {"tags": Map{OpSize: Map{OpRegex: "x"}}}, {"tags": Map{OpInclude: Map{OpRegex: "["}}}} {
		if _, e := c.Find(ctx, filter); e == nil {
			t.Fatalf("accepted %v", filter)
		}
	}
	rows, err := c.Aggregate(ctx, []Map{{OpMatch: Map{"tags": Map{OpInclude: "go"}}}})
	if err != nil || len(rows) != 1 {
		t.Fatalf("aggregation: %v %v", rows, err)
	}
}

func TestCustomOperators(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.Collection("items")
	if err = c.Insert(ctx, Map{"_id": "a", "name": "Alice", "tags": []any{"alpha"}}, Map{"_id": "b", "name": "Bob"}, Map{"_id": "c"}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	err = db.RegisterOperator("$prefix", func(value any, exists bool, operand any) (bool, error) {
		calls++
		prefix, ok := operand.(string)
		if !ok {
			return false, errors.New("invalid prefix")
		}
		v, ok := value.(string)
		return exists && ok && strings.HasPrefix(v, prefix), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []struct {
		name string
		fn   Operator
	}{{"prefix", func(any, bool, any) (bool, error) { return true, nil }}, {"$eq", func(any, bool, any) (bool, error) { return true, nil }}, {"$prefix", func(any, bool, any) (bool, error) { return true, nil }}, {"$empty", nil}} {
		if err := db.RegisterOperator(bad.name, bad.fn); err == nil {
			t.Fatalf("registered %s", bad.name)
		}
	}
	rows, err := c.Find(ctx, Map{"name": Map{"$prefix": "Al"}})
	if err != nil || len(rows) != 1 || rows[0]["_id"] != "a" || calls != 3 {
		t.Fatalf("find %v %v calls %d", rows, err, calls)
	}
	rows, err = c.Aggregate(ctx, []Map{{OpMatch: Map{"tags": Map{OpInclude: Map{"$prefix": "al"}}}}})
	if err != nil || len(rows) != 1 {
		t.Fatalf("aggregate %v %v", rows, err)
	}
	err = db.Transaction(ctx, func(tx *Tx) error {
		n, e := tx.Collection("items").Update(ctx, Map{"name": Map{"$prefix": "Bo"}}, Map{"active": true})
		if e != nil {
			return e
		}
		if n != 1 {
			return errors.New("unexpected update count")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Delete(ctx, Map{"name": Map{"$prefix": 123}}); err == nil {
		t.Fatal("missing callback error")
	}
	if err = db.RegisterOperator("$mutate", func(v any, exists bool, arg any) (bool, error) {
		if a, ok := v.([]any); ok {
			a[0] = "changed"
		}
		if a, ok := arg.([]any); ok {
			a[0] = "changed"
		}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	operand := []any{"original"}
	if _, err = c.Find(ctx, Map{"tags": Map{"$mutate": operand}}); err != nil {
		t.Fatal(err)
	}
	rows, err = c.Find(ctx, Map{"_id": "a"})
	if err != nil || rows[0]["tags"].([]any)[0] != "alpha" || operand[0] != "original" {
		t.Fatalf("mutated data: %v %v", rows, err)
	}
}

func TestRegexCache(t *testing.T) {
	m := matcher{}
	filter := Map{"tags": Map{OpInclude: Map{OpRegex: "^go"}}}
	for _, tags := range [][]any{{"go1", "other"}, {"other", "go2"}} {
		ok, err := m.match(Map{"tags": tags}, filter)
		if err != nil || !ok {
			t.Fatalf("match: %v, %v", ok, err)
		}
		if len(m.regexps) != 1 || m.regexps["^go"] == nil {
			t.Fatalf("unexpected regex cache: %v", m.regexps)
		}
	}
	if _, err := m.match(nil, Map{"name": Map{OpRegex: "["}}); err == nil {
		t.Fatal("invalid regex accepted")
	}
}
