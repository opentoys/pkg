package docdb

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
