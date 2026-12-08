package docdb

import "errors"

// Exported sentinel errors identify docdb failures via errors.Is.
var (
	ErrHardLinkedDatabaseFilesUnsupported                  = &DocdbError{msg: "docdb: hard-linked database files are unsupported"}                // hard-linked database files are unsupported
	ErrOpExistsRequiresABoolean                            = &DocdbError{msg: "docdb: $exists requires a boolean"}                                // $exists requires a boolean
	ErrOpGroupRequiresANonemptySliceString                 = &DocdbError{msg: "docdb: $group requires a nonempty []string"}                       // $group requires a nonempty []string
	ErrOpNotRequiresAnOperatorObject                       = &DocdbError{msg: "docdb: $not requires an operator object"}                          // $not requires an operator object
	ErrOpRegexRequiresAStringOrCompiledRegularExpression   = &DocdbError{msg: "docdb: $regex requires a string or compiled regular expression"}   // $regex requires a string or compiled regular expression
	ErrOpSelectRequiresANonemptySliceSelectField           = &DocdbError{msg: "docdb: $select requires a nonempty []SelectField"}                 // $select requires a nonempty []SelectField
	ErrOpSortRequiresANonemptySliceSortField               = &DocdbError{msg: "docdb: $sort requires a nonempty []SortField"}                     // $sort requires a nonempty []SortField
	ErrOpTypeRequiresAString                               = &DocdbError{msg: "docdb: $type requires a string"}                                   // $type requires a string
	ErrAutoSchemaRequiresAStructOrPointerToStruct          = &DocdbError{msg: "docdb: AutoSchema requires a struct or pointer to struct"}         // AutoSchema requires a struct or pointer to struct
	ErrCreateAcceptsAddIndexesOnly                         = &DocdbError{msg: "docdb: Create accepts Add indexes only"}                           // Create accepts Add indexes only
	ErrCreateAcceptsAddOnly                                = &DocdbError{msg: "docdb: Create accepts Add only"}                                   // Create accepts Add only
	ErrFindRequiresSliceStructSlicePointerStructOrSliceMap = &DocdbError{msg: "docdb: Find requires []struct, []*struct or []Map"}                // Find requires []struct, []*struct or []Map
	ErrFindRequiresANonNilPointer                          = &DocdbError{msg: "docdb: Find requires a non-nil pointer"}                           // Find requires a non-nil pointer
	ErrFindRequiresAPointerToASliceStructMapOrScalar       = &DocdbError{msg: "docdb: Find requires a pointer to a slice, struct, Map or scalar"} // Find requires a pointer to a slice, struct, Map or scalar
	ErrPluckRequiresANonNilPointerToASlice                 = &DocdbError{msg: "docdb: Pluck requires a non-nil pointer to a slice"}               // Pluck requires a non-nil pointer to a slice
	ErrIDMustBeANonemptyUTF8String                         = &DocdbError{msg: "docdb: _id must be a nonempty UTF-8 string"}                       // _id must be a nonempty UTF-8 string
	ErrIDMustBeAString                                     = &DocdbError{msg: "docdb: _id must be a string"}                                      // _id must be a string
	ErrIDMustBeRequiredNonNullString                       = &DocdbError{msg: "docdb: _id must be required non-null string"}                      // _id must be required non-null string
	ErrBackupDestinationIsTheDatabaseFile                  = &DocdbError{msg: "docdb: backup destination is the database file"}                   // backup destination is the database file
	ErrCannotAddRequiredFieldWithData                      = &DocdbError{msg: "docdb: cannot add required field with data"}                       // cannot add required field with data
	ErrCannotChangeTypeWithData                            = &DocdbError{msg: "docdb: cannot change type with data"}                              // cannot change type with data
	ErrCannotUnsetRequiredField                            = &DocdbError{msg: "docdb: cannot unset required field"}                               // cannot unset required field
	ErrClosed                                              = &DocdbError{msg: "docdb: closed"}                                                    // closed
	ErrCollectionAlreadyExists                             = &DocdbError{msg: "docdb: collection already exists"}                                 // collection already exists
	ErrCollectionNotCreated                                = &DocdbError{msg: "docdb: collection not created"}                                    // collection not created
	ErrDatabaseFileChangedWhileOpening                     = &DocdbError{msg: "docdb: database file changed while opening"}                       // database file changed while opening
	ErrDocumentMustBeMapOrStruct                           = &DocdbError{msg: "docdb: document must be Map or struct"}                            // document must be Map or struct
	ErrNotFound                                            = &DocdbError{msg: "docdb: document not found"}                                        // document not found
	ErrDuplicateLogOperation                               = &DocdbError{msg: "docdb: duplicate log operation"}                                   // duplicate log operation
	ErrDuplicateOrImmutableField                           = &DocdbError{msg: "docdb: duplicate or immutable field"}                              // duplicate or immutable field
	ErrDuplicateOrUnknownIndexField                        = &DocdbError{msg: "docdb: duplicate or unknown index field"}                          // duplicate or unknown index field
	ErrDuplicateSnapshotID                                 = &DocdbError{msg: "docdb: duplicate snapshot ID"}                                     // duplicate snapshot ID
	ErrEmptyAlter                                          = &DocdbError{msg: "docdb: empty Alter"}                                               // empty Alter
	ErrEmptyGzipRecord                                     = &DocdbError{msg: "docdb: empty Gzip record"}                                         // empty Gzip record
	ErrEmptyRecord                                         = &DocdbError{msg: "docdb: empty record"}                                              // empty record
	ErrEmptyUpdate                                         = &DocdbError{msg: "docdb: empty update"}                                              // empty update
	ErrExclusiveFileAccessIsUnsupportedOnThisPlatform      = &DocdbError{msg: "docdb: exclusive file access is unsupported on this platform"}     // exclusive file access is unsupported on this platform
	ErrExpressionMapKeysMustBeStrings                      = &DocdbError{msg: "docdb: expression map keys must be strings"}                       // expression map keys must be strings
	ErrExpressionNestingTooDeepOrCyclic                    = &DocdbError{msg: "docdb: expression nesting too deep or cyclic"}                     // expression nesting too deep or cyclic
	ErrFieldAlreadyExists                                  = &DocdbError{msg: "docdb: field already exists"}                                      // field already exists
	ErrFieldMissing                                        = &DocdbError{msg: "docdb: field missing"}                                             // field missing
	ErrFloatingPointOverflow                               = &DocdbError{msg: "docdb: floating point overflow"}                                   // floating point overflow
	ErrGroupedQueryRequiresSelection                       = &DocdbError{msg: "docdb: grouped query requires selection"}                          // grouped query requires selection
	ErrImmutableIDIndex                                    = &DocdbError{msg: "docdb: immutable _id index"}                                       // immutable _id index
	ErrIncrementRequiresNumericField                       = &DocdbError{msg: "docdb: increment requires numeric field"}                          // increment requires numeric field
	ErrIndexIDOverflow                                     = &DocdbError{msg: "docdb: index ID overflow"}                                         // index ID overflow
	ErrIndexExists                                         = &DocdbError{msg: "docdb: index exists"}                                              // index exists
	ErrIndexMissing                                        = &DocdbError{msg: "docdb: index missing"}                                             // index missing
	ErrInexactFloatingPointConversion                      = &DocdbError{msg: "docdb: inexact floating point conversion"}                         // inexact floating point conversion
	ErrInexactIntegerArithmetic                            = &DocdbError{msg: "docdb: inexact integer arithmetic"}                                // inexact integer arithmetic
	ErrIntOverflow                                         = &DocdbError{msg: "docdb: int overflow"}                                              // int overflow
	ErrIntegerOverflowOrInexactConversion                  = &DocdbError{msg: "docdb: integer overflow or inexact conversion"}                    // integer overflow or inexact conversion
	ErrIntegerOverflow                                     = &DocdbError{msg: "docdb: integer overflow"}                                          // integer overflow
	ErrInvalidGzipMarker                                   = &DocdbError{msg: "docdb: invalid Gzip marker"}                                       // invalid Gzip marker
	ErrInvalidBool                                         = &DocdbError{msg: "docdb: invalid bool"}                                              // invalid bool
	ErrInvalidCodecRecord                                  = &DocdbError{msg: "docdb: invalid codec record"}                                      // invalid codec record
	ErrInvalidCodec                                        = &DocdbError{msg: "docdb: invalid codec"}                                             // invalid codec
	ErrInvalidCollectionName                               = &DocdbError{msg: "docdb: invalid collection name"}                                   // invalid collection name
	ErrInvalidCount                                        = &DocdbError{msg: "docdb: invalid count"}                                             // invalid count
	ErrInvalidCustomOperator                               = &DocdbError{msg: "docdb: invalid custom operator"}                                   // invalid custom operator
	ErrInvalidDocumentView                                 = &DocdbError{msg: "docdb: invalid document view"}                                     // invalid document view
	ErrInvalidFieldOperation                               = &DocdbError{msg: "docdb: invalid field operation"}                                   // invalid field operation
	ErrInvalidFieldState                                   = &DocdbError{msg: "docdb: invalid field state"}                                       // invalid field state
	ErrInvalidIncrement                                    = &DocdbError{msg: "docdb: invalid increment"}                                         // invalid increment
	ErrInvalidIndexOperation                               = &DocdbError{msg: "docdb: invalid index operation"}                                   // invalid index operation
	ErrInvalidIndexType                                    = &DocdbError{msg: "docdb: invalid index type"}                                        // invalid index type
	ErrInvalidLogDelete                                    = &DocdbError{msg: "docdb: invalid log delete"}                                        // invalid log delete
	ErrInvalidLogRowOperation                              = &DocdbError{msg: "docdb: invalid log row operation"}                                 // invalid log row operation
	ErrInvalidLogicalFilter                                = &DocdbError{msg: "docdb: invalid logical filter"}                                    // invalid logical filter
	ErrInvalidNull                                         = &DocdbError{msg: "docdb: invalid null"}                                              // invalid null
	ErrInvalidOperationFlags                               = &DocdbError{msg: "docdb: invalid operation flags"}                                   // invalid operation flags
	ErrInvalidPaddingState                                 = &DocdbError{msg: "docdb: invalid padding state"}                                     // invalid padding state
	ErrInvalidRecordCount                                  = &DocdbError{msg: "docdb: invalid record count"}                                      // invalid record count
	ErrInvalidRecordLength                                 = &DocdbError{msg: "docdb: invalid record length"}                                     // invalid record length
	ErrInvalidRecordType                                   = &DocdbError{msg: "docdb: invalid record type"}                                       // invalid record type
	ErrInvalidRecord                                       = &DocdbError{msg: "docdb: invalid record"}                                            // invalid record
	ErrInvalidSchemaLog                                    = &DocdbError{msg: "docdb: invalid schema log"}                                        // invalid schema log
	ErrInvalidSnapshot                                     = &DocdbError{msg: "docdb: invalid snapshot"}                                          // invalid snapshot
	ErrInvalidSortField                                    = &DocdbError{msg: "docdb: invalid sort field"}                                        // invalid sort field
	ErrInvalidType                                         = &DocdbError{msg: "docdb: invalid type"}                                              // invalid type
	ErrInvalidUpdateField                                  = &DocdbError{msg: "docdb: invalid update field"}                                      // invalid update field
	ErrInvalidVariableOffset                               = &DocdbError{msg: "docdb: invalid variable offset"}                                   // invalid variable offset
	ErrLayoutTooLarge                                      = &DocdbError{msg: "docdb: layout too large"}                                          // layout too large
	ErrLogRowIDMismatch                                    = &DocdbError{msg: "docdb: log row ID mismatch"}                                       // log row ID mismatch
	ErrMissingIDDefinition                                 = &DocdbError{msg: "docdb: missing _id definition"}                                    // missing _id definition
	ErrMissingOperationFlags                               = &DocdbError{msg: "docdb: missing operation flags"}                                   // missing operation flags
	ErrMissingRequiredValue                                = &DocdbError{msg: "docdb: missing required value"}                                    // missing required value
	ErrMixedNumericSumTypes                                = &DocdbError{msg: "docdb: mixed numeric sum types"}                                   // mixed numeric sum types
	ErrMixedSchemaAndDataBatch                             = &DocdbError{msg: "docdb: mixed schema and data batch"}                               // mixed schema and data batch
	ErrNegativeCount                                       = &DocdbError{msg: "docdb: negative count"}                                            // negative count
	ErrNegativePagination                                  = &DocdbError{msg: "docdb: negative pagination"}                                       // negative pagination
	ErrNilBackupWriter                                     = &DocdbError{msg: "docdb: nil backup writer"}                                         // nil backup writer
	ErrNilCallback                                         = &DocdbError{msg: "docdb: nil callback"}                                              // nil callback
	ErrNilContext                                          = &DocdbError{msg: "docdb: nil context"}                                               // nil context
	ErrNilDocument                                         = &DocdbError{msg: "docdb: nil document"}                                              // nil document
	ErrNilOption                                           = &DocdbError{msg: "docdb: nil option"}                                                // nil option
	ErrNilRegularExpression                                = &DocdbError{msg: "docdb: nil regular expression"}                                    // nil regular expression
	ErrNoDocuments                                         = &DocdbError{msg: "docdb: no documents"}                                              // no documents
	ErrNonFiniteNumber                                     = &DocdbError{msg: "docdb: non-finite number"}                                         // non-finite number
	ErrNonFiniteRow                                        = &DocdbError{msg: "docdb: non-finite row"}                                            // non-finite row
	ErrNonNumericOperand                                   = &DocdbError{msg: "docdb: non-numeric operand"}                                       // non-numeric operand
	ErrNonNumericTarget                                    = &DocdbError{msg: "docdb: non-numeric target"}                                        // non-numeric target
	ErrNoncompactVariableRow                               = &DocdbError{msg: "docdb: noncompact variable row"}                                   // noncompact variable row
	ErrRemoveIndexBeforeField                              = &DocdbError{msg: "docdb: remove index before field"}                                 // remove index before field
	ErrRowIDMismatch                                       = &DocdbError{msg: "docdb: row _id mismatch"}                                          // row _id mismatch
	ErrRowTooLarge                                         = &DocdbError{msg: "docdb: row too large"}                                             // row too large
	ErrScalarResultRequiresExactlyOneSelectedField         = &DocdbError{msg: "docdb: scalar result requires exactly one selected field"}         // scalar result requires exactly one selected field
	ErrSchemaManagementInTransaction                       = &DocdbError{msg: "docdb: schema management in transaction"}                          // schema management in transaction
	ErrShortRecord                                         = &DocdbError{msg: "docdb: short record"}                                              // short record
	ErrShortRow                                            = &DocdbError{msg: "docdb: short row"}                                                 // short row
	ErrThresholdMustBeIn01                                 = &DocdbError{msg: "docdb: threshold must be in (0, 1)"}                               // threshold must be in (0, 1)
	ErrTrailingRecordData                                  = &DocdbError{msg: "docdb: trailing record data"}                                      // trailing record data
	ErrTrailingRowBytes                                    = &DocdbError{msg: "docdb: trailing row bytes"}                                        // trailing row bytes
	ErrTransactionClosed                                   = &DocdbError{msg: "docdb: transaction closed"}                                        // transaction closed
	ErrTransactionIsManagedByCallback                      = &DocdbError{msg: "docdb: transaction is managed by callback"}                        // transaction is managed by callback
	ErrUintOverflow                                        = &DocdbError{msg: "docdb: uint overflow"}                                             // uint overflow
	ErrUnknownIndexField                                   = &DocdbError{msg: "docdb: unknown index field"}                                       // unknown index field
	ErrUnknownLogCollectionOrID                            = &DocdbError{msg: "docdb: unknown log collection or ID"}                              // unknown log collection or ID
	ErrUnsignedOverflowOrInexactConversion                 = &DocdbError{msg: "docdb: unsigned overflow or inexact conversion"}                   // unsigned overflow or inexact conversion
	ErrUnsignedOverflow                                    = &DocdbError{msg: "docdb: unsigned overflow"}                                         // unsigned overflow
	ErrUnsupportedPluckElementType                         = &DocdbError{msg: "docdb: unsupported Pluck element type"}                            // unsupported Pluck element type
	ErrUnsupportedPointerType                              = &DocdbError{msg: "docdb: unsupported pointer type"}                                  // unsupported pointer type
	ErrUnsupportedRecordFormat                             = &DocdbError{msg: "docdb: unsupported record format"}                                 // unsupported record format
	ErrUnsupportedUpdateOperator                           = &DocdbError{msg: "docdb: unsupported update operator"}                               // unsupported update operator
	ErrUpdateRequiresOneOperator                           = &DocdbError{msg: "docdb: update requires one operator"}                              // update requires one operator
	ErrWriteFailedReopenDatabase                           = &DocdbError{msg: "docdb: write failed; reopen database"}                             // write failed; reopen database
	ErrOperatorRequiresNonemptyArray                       = &DocdbError{msg: "docdb: operator requires a nonempty array"}                        // operator requires a nonempty array
	ErrOperatorRequiresArray                               = &DocdbError{msg: "docdb: operator requires an array"}                                // operator requires an array
	ErrOperatorRequiresNumericValues                       = &DocdbError{msg: "docdb: operator requires numeric values"}                          // operator requires numeric values
	ErrCannotConvert                                       = &DocdbError{msg: "docdb: cannot convert value"}                                      // cannot convert value
	ErrCodecDecode                                         = &DocdbError{msg: "docdb: codec decode failed"}                                       // codec decode failed
	ErrCodecEncode                                         = &DocdbError{msg: "docdb: codec encode failed"}                                       // codec encode failed
	ErrCodecNotRegistered                                  = &DocdbError{msg: "docdb: codec not registered"}                                      // codec not registered
	ErrCorruptHeader                                       = &DocdbError{msg: "docdb: corrupt header"}                                            // corrupt header
	ErrCorruptRecord                                       = &DocdbError{msg: "docdb: corrupt record"}                                            // corrupt record
	ErrDecodeField                                         = &DocdbError{msg: "docdb: field decoding failed"}                                     // field decoding failed
	ErrDuplicateID                                         = &DocdbError{msg: "docdb: duplicate _id"}                                             // duplicate _id
	ErrDuplicateCodec                                      = &DocdbError{msg: "docdb: duplicate codec"}                                           // duplicate codec
	ErrDuplicateGroupField                                 = &DocdbError{msg: "docdb: duplicate group field"}                                     // duplicate group field
	ErrDuplicateUniqueField                                = &DocdbError{msg: "docdb: duplicate unique field"}                                    // duplicate unique field
	ErrFieldNotNullable                                    = &DocdbError{msg: "docdb: field is not nullable"}                                     // field is not nullable
	ErrFieldMustBeGrouped                                  = &DocdbError{msg: "docdb: field must be grouped"}                                     // field must be grouped
	ErrFieldValue                                          = &DocdbError{msg: "docdb: invalid field value"}                                       // invalid field value
	ErrIncompatibleExistingField                           = &DocdbError{msg: "docdb: incompatible existing field"}                               // incompatible existing field
	ErrInvalidRegex                                        = &DocdbError{msg: "docdb: invalid $regex"}                                            // invalid $regex
	ErrInvalidOption                                       = &DocdbError{msg: "docdb: invalid option"}                                            // invalid option
	ErrInvalidFieldType                                    = &DocdbError{msg: "docdb: invalid field type"}                                        // invalid field type
	ErrInvalidOrDuplicateField                             = &DocdbError{msg: "docdb: invalid or duplicate field"}                                // invalid or duplicate field
	ErrInvalidOrDuplicateOutputField                       = &DocdbError{msg: "docdb: invalid or duplicate output field"}                         // invalid or duplicate output field
	ErrInvalidTag                                          = &DocdbError{msg: "docdb: invalid tag"}                                               // invalid tag
	ErrInvalidDuplicateOrUnsupportedField                  = &DocdbError{msg: "docdb: invalid, duplicate or unsupported field"}                   // invalid, duplicate or unsupported field
	ErrLockDatabase                                        = &DocdbError{msg: "docdb: cannot lock database"}                                      // cannot lock database
	ErrOperatorAlreadyRegistered                           = &DocdbError{msg: "docdb: operator already registered"}                               // operator already registered
	ErrRequiredField                                       = &DocdbError{msg: "docdb: required field missing"}                                    // required field missing
	ErrReservedOperator                                    = &DocdbError{msg: "docdb: reserved operator"}                                         // reserved operator
	ErrUnknownField                                        = &DocdbError{msg: "docdb: unknown field"}                                             // unknown field
	ErrUnknownOutputField                                  = &DocdbError{msg: "docdb: unknown output field"}                                      // unknown output field
	ErrUnsupportedTypeOperator                             = &DocdbError{msg: "docdb: unsupported $type"}                                         // unsupported $type
	ErrUnsupportedAggregate                                = &DocdbError{msg: "docdb: unsupported aggregate"}                                     // unsupported aggregate
	ErrUnsupportedExpressionType                           = &DocdbError{msg: "docdb: unsupported expression type"}                               // unsupported expression type
	ErrUnsupportedOperator                                 = &DocdbError{msg: "docdb: unsupported operator"}                                      // unsupported operator
)

// DocdbError is an error produced by docdb. Unwrap exposes its underlying cause.
type DocdbError struct {
	msg string
	err error
}

func (e *DocdbError) Error() string { return e.msg }
func (e *DocdbError) Unwrap() error { return e.err }

// withError retains the original message and underlying cause.
func withError(kind, err error) error {
	return &DocdbError{msg: err.Error(), err: errors.Join(kind, err)}
}
