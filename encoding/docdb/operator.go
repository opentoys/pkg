package docdb

import (
	"errors"
	"fmt"
	"strings"
)

// Operator evaluates a custom field predicate. Values are detached copies.
// It must not call methods on the same database while the operation is active.
type Operator func(value any, exists bool, operand any) (bool, error)

// RegisterOperator registers a custom field predicate on this database.
func (db *DB) RegisterOperator(name string, fn Operator) error {
	if len(name) < 2 || !strings.HasPrefix(name, Op) || fn == nil {
		return errors.New("docdb: invalid custom operator")
	}
	switch name {
	case OpEq, OpNe, OpGt, OpGte, OpLt, OpLte, OpIn, OpNin, OpType, OpExists, OpRegex, OpInc, OpDcr, OpUnset, OpSet, OpAnd, OpOr, OpNot, OpNor, OpSelect, OpSort, OpSkip, OpLimit, OpMatch, OpGroup, OpMax, OpMin, OpAvg, OpSum, "$count":
		return fmt.Errorf("docdb: reserved operator %s", name)
	}
	db.operatorMu.Lock()
	defer db.operatorMu.Unlock()
	if db.operators == nil {
		db.operators = map[string]Operator{}
	}
	if _, ok := db.operators[name]; ok {
		return fmt.Errorf("docdb: operator already registered: %s", name)
	}
	db.operators[name] = fn
	return nil
}
func (c *Collection) operatorSnapshot() map[string]Operator {
	db := c.db
	if c.tx != nil {
		db = c.tx.db
	}
	db.operatorMu.RLock()
	defer db.operatorMu.RUnlock()
	copy := make(map[string]Operator, len(db.operators))
	for k, v := range db.operators {
		copy[k] = v
	}
	return copy
}
