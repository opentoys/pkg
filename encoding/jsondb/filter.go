package jsondb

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
	OpExists = "$exists" // {$exists: {filed1: true, filed2: false}} // 字段是否存在或不存在
	OpRegex  = "$regex"  // {$regex: "[0-1]{11}"}
	OpSelect = "$select" // 字段投影

	OpSize    = "$size"    // {tags: {$size: {$gt: 2}}}
	OpInclude = "$include" // {tags: {$include: "xxx"}} / {tags: {$include: {$regex: "[0-9]"}}}

	OpInc   = "$inc"
	OpDcr   = "$dcr"
	OpUnset = "$unset"
	OpSet   = "$set"

	OpAnd = "$and"
	OpOr  = "$or"
	OpNot = "$not"
	OpNor = "$nor"

	OpDesc  = true     // order desc
	OpAsc   = false    // order asc
	OpSort  = "$sort"  // { field1: true, field2: false }
	OpSkip  = "$skip"  // {$skip:  10}
	OpLimit = "$limit" // {$limit: 10}

	OpMatch = "$match"
	OpGroup = "$group"

	OpMax   = "$max"
	OpMin   = "$min"
	OpAvg   = "$avg"
	OpSum   = "$sum"
	OpCount = "$count"
)
