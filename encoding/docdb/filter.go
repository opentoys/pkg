package docdb

import "regexp"

// SelectField selects a source field or computes an aggregate under Alias.
type SelectField struct {
	Field string
	Alias string
	Op    string
}

// SortField orders an output field using OpAsc or OpDesc.
type SortField struct {
	Field     string
	Direction bool
}

const (
	Op = "$"
	Id = "_id"
)

const (
	OpEq     = "$eq"     // sql: =
	OpNe     = "$ne"     // sql: !=
	OpGt     = "$gt"     // sql: >
	OpGte    = "$gte"    // sql: >=
	OpLt     = "$lt"     // sql: <
	OpLte    = "$lte"    // sql: <=
	OpIn     = "$in"     // sql: in
	OpNin    = "$nin"    // sql: not in
	OpType   = "$type"   // {$type: "string"}
	OpExists = "$exists" // {field: {$exists: true}} // 字段是否存在或不存在
	OpRegex  = "$regex"  // {$regex: "[0-1]{11}"}
	OpSelect = "$select" // 字段投影

	OpInc   = "$inc"
	OpDcr   = "$dcr"
	OpUnset = "$unset"
	OpSet   = "$set"

	OpAnd = "$and"
	OpOr  = "$or"
	OpNot = "$not"
	OpNor = "$nor"

	OpDesc  = false    // order desc
	OpAsc   = true     // order asc
	OpSort  = "$sort"  // []SortField
	OpSkip  = "$skip"  // {$skip:  10}
	OpLimit = "$limit" // {$limit: 10}

	OpGroup = "$group"

	OpMax   = "$max"
	OpMin   = "$min"
	OpAvg   = "$avg"
	OpSum   = "$sum"
	OpCount = "$count"
)

func OpGtef[T any](n T) Map   { return Map{OpGte: n} }
func OpGtf[T any](n T) Map    { return Map{OpGt: n} }
func OpLtf[T any](n T) Map    { return Map{OpLt: n} }
func OpLtef[T any](n T) Map   { return Map{OpLte: n} }
func OpNef[T any](n T) Map    { return Map{OpNe: n} }
func OpEqf[T any](n T) Map    { return Map{OpEq: n} }
func OpInf[T any](n T) Map    { return Map{OpIn: n} }
func OpNotInf[T any](n T) Map { return Map{OpNin: n} }
func OpTypef[T any](n T) Map  { return Map{OpType: n} }
func OpIncf[T any](n T) Map   { return Map{OpInc: n} }
func OpDcrf[T any](n T) Map   { return Map{OpDcr: n} }

func OpRegexf(n *regexp.Regexp) Map { return Map{OpRegex: n} }

func OpCountf(name, alias string) SelectField {
	return SelectField{Field: name, Alias: alias, Op: OpCount}
}
