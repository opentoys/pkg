// Package validate validates exported struct fields using validate tags.
package validate

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

type Validater interface {
	Validator() error
}

// Rule returns nil when a value is valid. The argument is the text after '='.
type Rule = func(value any, argument string) error

// Validator holds application-defined rules. Register rules before concurrent use.
type Validator struct{ rules map[string]Rule }

var validate = New()

// New returns a validator with no custom rules.
func New() *Validator { return &Validator{rules: base} }

// Register adds a custom rule; built-in names cannot be replaced.
func (v *Validator) Register(name string, rule Rule) error {
	if name == "" || strings.ContainsAny(name, ",=; ") || rule == nil || builtin(name) {
		return errors.New("validate: invalid rule name or function")
	}
	if v.rules == nil {
		v.rules = make(map[string]Rule)
	}
	if _, ok := v.rules[name]; ok {
		return fmt.Errorf("validate: rule %q already registered", name)
	}
	v.rules[name] = rule
	return nil
}

func Register(name string, rule Rule) error {
	return validate.Register(name, rule)
}

// FieldError identifies a failing field and rule. Unwrap exposes custom errors.
type FieldError struct {
	Field, Rule, Param, Message string
	Err                         error
}

func (e *FieldError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return fmt.Sprintf("validate: %s %s: %v", e.Field, e.Rule, e.Err)
	}
	return fmt.Sprintf("validate: %s failed pass %s", e.Field, e.Rule)
}
func (e *FieldError) Unwrap() error { return e.Err }

type fieldRule struct {
	name, arg, message string
	hasArg             bool
}
type fieldInfo struct {
	index      int
	name       string
	unexported bool
	rules      []fieldRule
}

var fieldsCache sync.Map // map[reflect.Type][]fieldInfo

func fieldsOf(typ reflect.Type) []fieldInfo {
	if cached, ok := fieldsCache.Load(typ); ok {
		return cached.([]fieldInfo)
	}
	var fields []fieldInfo
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		tag, ok := field.Tag.Lookup("validate")
		if tag == "-" || (field.PkgPath != "" && (!ok || tag == "")) {
			continue
		}
		info := fieldInfo{index: i, name: field.Name, unexported: field.PkgPath != ""}
		var items []string
		if ok && tag != "" {
			items = strings.Split(tag, ",")
		}
		for _, item := range items {
			ruleText, message, _ := strings.Cut(item, ";")
			name, arg, hasArg := strings.Cut(ruleText, "=")
			info.rules = append(info.rules, fieldRule{name: name, arg: arg, message: message, hasArg: hasArg})
		}
		fields = append(fields, info)
	}
	cached, _ := fieldsCache.LoadOrStore(typ, fields)
	return cached.([]fieldInfo)
}

// Validate validates a struct or a slice or array of structs.
func Validate(value any) error { return validate.Validate(value) }

// Validate returns the first validation error in field and tag order.
func (v *Validator) Validate(value any) error {
	if custom, ok := value.(Validater); ok {
		return custom.Validator()
	}
	x := reflect.ValueOf(value)
	for x.IsValid() && (x.Kind() == reflect.Pointer || x.Kind() == reflect.Interface) {
		if x.IsNil() {
			return errors.New("validate: expected a non-nil struct or slice")
		}
		x = x.Elem()
	}
	if !x.IsValid() || (x.Kind() != reflect.Struct && x.Kind() != reflect.Slice && x.Kind() != reflect.Array) {
		return errors.New("validate: expected a struct or slice")
	}
	return v.validateValue(reflect.ValueOf(value), "", make(map[visit]bool))
}

type visit struct {
	typ reflect.Type
	ptr uintptr
}

func (v *Validator) validateValue(value reflect.Value, path string, active map[visit]bool) error {
	for value.IsValid() && (value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface) {
		if value.IsNil() {
			return nil
		}
		if value.Kind() == reflect.Pointer {
			key := visit{value.Type(), value.Pointer()}
			if active[key] {
				return nil
			}
			active[key] = true
			defer delete(active, key)
		}
		if value.CanInterface() {
			if custom, ok := value.Interface().(Validater); ok {
				return nestedError(path, custom.Validator())
			}
		}
		value = value.Elem()
	}
	if !value.IsValid() {
		return nil
	}
	if value.CanInterface() {
		if custom, ok := value.Interface().(Validater); ok {
			return nestedError(path, custom.Validator())
		}
	}
	if value.Kind() == reflect.Struct && value.CanAddr() && value.Addr().CanInterface() {
		if custom, ok := value.Addr().Interface().(Validater); ok {
			return nestedError(path, custom.Validator())
		}
	}
	switch value.Kind() {
	case reflect.Slice, reflect.Array:
		if value.Kind() == reflect.Slice && !value.IsNil() {
			key := visit{value.Type(), value.Pointer()}
			if active[key] {
				return nil
			}
			active[key] = true
			defer delete(active, key)
		}
		for i := 0; i < value.Len(); i++ {
			if err := v.validateValue(value.Index(i), fmt.Sprintf("%s[%d]", path, i), active); err != nil {
				return err
			}
		}
		return nil
	case reflect.Struct:
	default:
		return nil
	}
	for _, field := range fieldsOf(value.Type()) {
		fieldPath := field.name
		if path != "" {
			fieldPath = path + "." + field.name
		}
		if field.unexported {
			return fmt.Errorf("validate: field %s is unexported", fieldPath)
		}
		item := value.Field(field.index)
		skip := false
		for _, rule := range field.rules {
			name, arg, message, hasArg := rule.name, rule.arg, rule.message, rule.hasArg
			if name == "" {
				return &FieldError{Field: fieldPath, Rule: name, Param: arg, Message: message, Err: errors.New("empty rule")}
			}
			if name == "omitempty" {
				if hasArg || message != "" {
					return &FieldError{Field: fieldPath, Rule: name, Param: arg, Message: message, Err: errors.New("omitempty takes no arguments")}
				}
				if item.IsZero() {
					skip = true
					break
				}
				continue
			}
			if builtin(name) {
				valid, err := check(name, arg, hasArg, item)
				if err != nil || !valid {
					return &FieldError{Field: fieldPath, Rule: name, Param: arg, Message: message, Err: err}
				}
				continue
			}
			fn, ok := v.rules[name]
			if !ok {
				return &FieldError{Field: fieldPath, Rule: name, Param: arg, Message: message, Err: errors.New("unknown rule")}
			}
			if err := fn(item.Interface(), arg); err != nil {
				return &FieldError{Field: fieldPath, Rule: name, Param: arg, Message: message, Err: err}
			}
		}
		if !skip {
			if err := v.validateValue(item, fieldPath, active); err != nil {
				return err
			}
		}
	}
	return nil
}

func nestedError(path string, err error) error {
	if err == nil || path == "" {
		return err
	}
	var field *FieldError
	if errors.As(err, &field) {
		copy := *field
		if copy.Field != "" {
			copy.Field = path + "." + copy.Field
		} else {
			copy.Field = path
		}
		return &copy
	}
	return fmt.Errorf("validate: %s: %w", path, err)
}

func builtin(name string) bool {
	switch name {
	case "required", "gt", "gte", "lt", "lte", "min", "max", "oneof":
		return true
	}
	return false
}

var regstore sync.Map
var base = map[string]Rule{
	"regexp": func(value any, argument string) (e error) {
		v, ok := value.(string)
		if !ok {
			return errors.New("only string type use regexp")
		}
		regv, ok := regstore.Load(argument)
		if !ok {
			if regv, e = regexp.Compile(strings.ReplaceAll(argument, "%2C", ",")); e != nil {
				return fmt.Errorf("compile %s error: %w", argument, e)
			}
			regstore.Store(argument, regv)
		}
		if !regv.(*regexp.Regexp).MatchString(v) {
			return errors.New("don't pass")
		}
		return nil
	},
}

func check(name, arg string, hasArg bool, value reflect.Value) (bool, error) {
	if name == "required" {
		if hasArg {
			return false, errors.New("required takes no argument")
		}
		return !value.IsZero(), nil
	}
	if !hasArg || arg == "" {
		return false, errors.New("rule requires an argument")
	}
	for value.Kind() == reflect.Pointer || value.Kind() == reflect.Interface {
		if value.IsNil() {
			return false, nil
		}
		value = value.Elem()
	}
	if name == "oneof" {
		switch value.Kind() {
		case reflect.String, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		default:
			return false, errors.New("oneof requires a scalar value")
		}
		for _, candidate := range strings.Fields(arg) {
			if fmt.Sprint(value.Interface()) == candidate {
				return true, nil
			}
		}
		return false, nil
	}
	bound, ok := new(big.Rat).SetString(arg)
	if !ok {
		return false, errors.New("invalid numeric argument")
	}
	var actual *big.Rat
	switch value.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		actual = new(big.Rat).SetInt64(value.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		actual = new(big.Rat).SetInt(new(big.Int).SetUint64(value.Uint()))
	case reflect.Float32, reflect.Float64:
		f := value.Float()
		if math.IsInf(f, 0) || math.IsNaN(f) {
			return false, nil
		}
		actual = new(big.Rat).SetFloat64(f)
	case reflect.String, reflect.Slice, reflect.Array, reflect.Map:
		n := value.Len()
		if value.Kind() == reflect.String {
			n = utf8.RuneCountInString(value.String())
		}
		actual = new(big.Rat).SetInt64(int64(n))
	default:
		return false, errors.New("rule does not support field type " + strconv.Quote(value.Type().String()))
	}
	cmp := actual.Cmp(bound)
	switch name {
	case "gt":
		return cmp > 0, nil
	case "gte", "min":
		return cmp >= 0, nil
	case "lt":
		return cmp < 0, nil
	case "lte", "max":
		return cmp <= 0, nil
	}
	return false, errors.New("unknown rule")
}
