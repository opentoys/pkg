// Package csv encodes and decodes CSV records using struct field names or csv tags.
package csv

import (
	"bufio"
	"bytes"
	"encoding"
	stdcsv "encoding/csv"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"sync"
)

func Marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := NewEncoder(&buf).Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func Unmarshal(buf []byte, v any) error { return NewDecoder(bytes.NewReader(buf)).Decode(v) }

type field struct {
	name  string
	index int
}
type structInfo struct {
	fields []field
	byName map[string]int
	err    error
}

var structCache sync.Map // map[reflect.Type]*structInfo
var textMarshalerType = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()

func fieldsOf(t reflect.Type) *structInfo {
	if cached, ok := structCache.Load(t); ok {
		return cached.(*structInfo)
	}
	info := &structInfo{byName: make(map[string]int)}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name := strings.Split(f.Tag.Get("csv"), ",")[0]
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		if _, ok := info.byName[name]; ok {
			info.err = fmt.Errorf("csv: duplicate column %q", name)
			break
		}
		info.byName[name] = i
		info.fields = append(info.fields, field{name, i})
	}
	actual, _ := structCache.LoadOrStore(t, info)
	return actual.(*structInfo)
}

const utf8BOM = "\xef\xbb\xbf"

type encoder struct {
	w       io.Writer
	bom     bool
	started bool
}

func NewEncoder(w io.Writer) *encoder { return &encoder{w: w} }

// SetBOM controls whether a UTF-8 BOM is written at the start of the output.
// It is disabled by default and must be enabled before the first Encode.
func (s *encoder) SetBOM(enabled bool) { s.bom = enabled }

func (s *encoder) Encode(v any) error {
	value := reflect.ValueOf(v)
	if !value.IsValid() {
		return fmt.Errorf("csv: expected struct or slice of structs")
	}
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return fmt.Errorf("csv: nil input")
		}
		value = value.Elem()
	}
	t := value.Type()
	many := value.Kind() == reflect.Slice || value.Kind() == reflect.Array
	if many {
		t = t.Elem()
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
	}
	if t.Kind() != reflect.Struct {
		return fmt.Errorf("csv: expected struct or slice of structs, got %s", value.Type())
	}
	info := fieldsOf(t)
	if info.err != nil {
		return info.err
	}
	if len(info.fields) == 0 {
		return fmt.Errorf("csv: struct %s has no exported fields", t)
	}
	if s.bom && !s.started {
		n, err := io.WriteString(s.w, utf8BOM)
		if err != nil {
			return err
		}
		if n != len(utf8BOM) {
			return io.ErrShortWrite
		}
	}
	s.started = true
	writer := stdcsv.NewWriter(s.w)
	header := make([]string, len(info.fields))
	for i, f := range info.fields {
		header[i] = f.name
	}
	if err := writer.Write(header); err != nil {
		return err
	}
	count := 1
	if many {
		count = value.Len()
	}
	for i := 0; i < count; i++ {
		row := value
		if many {
			row = value.Index(i)
		}
		for row.Kind() == reflect.Pointer {
			if row.IsNil() {
				return fmt.Errorf("csv: row %d is nil", i+1)
			}
			row = row.Elem()
		}
		record := make([]string, len(info.fields))
		for j, f := range info.fields {
			text, err := formatValue(row.Field(f.index))
			if err != nil {
				return fmt.Errorf("csv: row %d field %s: %w", i+1, f.name, err)
			}
			record[j] = text
		}
		if err := writer.Write(record); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

func formatValue(v reflect.Value) (string, error) {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return "", nil
		}
		if v.CanInterface() {
			if m, ok := v.Interface().(encoding.TextMarshaler); ok {
				b, err := m.MarshalText()
				return string(b), err
			}
		}
		v = v.Elem()
	}
	if v.CanInterface() {
		if m, ok := v.Interface().(encoding.TextMarshaler); ok {
			b, err := m.MarshalText()
			return string(b), err
		}
	}
	if !v.CanAddr() && reflect.PointerTo(v.Type()).Implements(textMarshalerType) {
		copy := reflect.New(v.Type())
		copy.Elem().Set(v)
		if m, ok := copy.Interface().(encoding.TextMarshaler); ok {
			b, err := m.MarshalText()
			return string(b), err
		}
	} else if v.CanAddr() && v.Addr().CanInterface() {
		if m, ok := v.Addr().Interface().(encoding.TextMarshaler); ok {
			b, err := m.MarshalText()
			return string(b), err
		}
	}
	switch v.Kind() {
	case reflect.String:
		return v.String(), nil
	case reflect.Bool:
		return strconv.FormatBool(v.Bool()), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(v.Uint(), 10), nil
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(v.Float(), 'g', -1, v.Type().Bits()), nil
	default:
		return "", fmt.Errorf("unsupported type %s", v.Type())
	}
}

type decoder struct {
	r   io.Reader
	bom bool
}

func NewDecoder(r io.Reader) *decoder { return &decoder{r: r} }

// SetBOM controls whether an optional UTF-8 BOM is removed before decoding.
// It is disabled by default.
func (s *decoder) SetBOM(enabled bool) { s.bom = enabled }
func (s *decoder) Decode(v any) error {
	target := reflect.ValueOf(v)
	if !target.IsValid() || target.Kind() != reflect.Pointer || target.IsNil() {
		return fmt.Errorf("csv: destination must be a non-nil pointer")
	}
	target = target.Elem()
	many := target.Kind() == reflect.Slice
	t := target.Type()
	if many {
		t = t.Elem()
	}
	ptr := t.Kind() == reflect.Pointer
	if ptr {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || (!many && ptr) {
		return fmt.Errorf("csv: destination must be a struct or slice of structs")
	}
	info := fieldsOf(t)
	if info.err != nil {
		return info.err
	}
	if len(info.fields) == 0 {
		return fmt.Errorf("csv: struct %s has no exported fields", t)
	}
	input := s.r
	if s.bom {
		buffered := bufio.NewReader(input)
		if prefix, _ := buffered.Peek(len(utf8BOM)); string(prefix) == utf8BOM {
			_, _ = buffered.Discard(len(utf8BOM))
		}
		input = buffered
	}
	reader := stdcsv.NewReader(input)
	header, err := reader.Read()
	if err != nil {
		return err
	}
	indices := make([]int, len(header))
	seen := make(map[string]bool, len(header))
	for i, name := range header {
		if seen[name] {
			return fmt.Errorf("csv: duplicate column %q", name)
		}
		seen[name] = true
		index, ok := info.byName[name]
		if !ok {
			indices[i] = -1
		} else {
			indices[i] = index
		}
	}
	if many {
		target.Set(reflect.MakeSlice(target.Type(), 0, 0))
	}
	for row := 1; ; row++ {
		record, err := reader.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("csv: row %d: %w", row, err)
		}
		if !many && row > 1 {
			return fmt.Errorf("csv: multiple records for struct")
		}
		elem := reflect.New(t).Elem()
		for i, text := range record {
			if indices[i] < 0 {
				continue
			}
			if err := parseValue(elem.Field(indices[i]), text); err != nil {
				return fmt.Errorf("csv: row %d field %s: %w", row, header[i], err)
			}
		}
		if many {
			if ptr {
				target.Set(reflect.Append(target, elem.Addr()))
			} else {
				target.Set(reflect.Append(target, elem))
			}
		} else {
			target.Set(elem)
		}
	}
}

func parseValue(v reflect.Value, text string) error {
	if v.Kind() == reflect.Pointer {
		if text == "" {
			v.SetZero()
			return nil
		}
		v.Set(reflect.New(v.Type().Elem()))
		return parseValue(v.Elem(), text)
	}
	if v.CanAddr() && v.Addr().CanInterface() {
		if u, ok := v.Addr().Interface().(encoding.TextUnmarshaler); ok {
			return u.UnmarshalText([]byte(text))
		}
	}
	var err error
	switch v.Kind() {
	case reflect.String:
		v.SetString(text)
	case reflect.Bool:
		var x bool
		x, err = strconv.ParseBool(text)
		if err == nil {
			v.SetBool(x)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		var x int64
		x, err = strconv.ParseInt(text, 10, v.Type().Bits())
		if err == nil {
			v.SetInt(x)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		var x uint64
		x, err = strconv.ParseUint(text, 10, v.Type().Bits())
		if err == nil {
			v.SetUint(x)
		}
	case reflect.Float32, reflect.Float64:
		var x float64
		x, err = strconv.ParseFloat(text, v.Type().Bits())
		if err == nil {
			v.SetFloat(x)
		}
	default:
		return fmt.Errorf("unsupported type %s", v.Type())
	}
	return err
}
