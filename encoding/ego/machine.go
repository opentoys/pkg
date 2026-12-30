package ego

import (
	"fmt"
	"go/token"
	"io"
	"math"
	"reflect"
	"strconv"
	"strings"
)

// The typed write path bypasses interface conversion for common primitive
// fields. Named types and other values retain the original stringify semantics.
var (
	mapAnyType  = reflect.TypeOf(map[string]any(nil))
	stringType  = reflect.TypeOf("")
	intType     = reflect.TypeOf(int(0))
	int64Type   = reflect.TypeOf(int64(0))
	uint64Type  = reflect.TypeOf(uint64(0))
	float64Type = reflect.TypeOf(float64(0))
	boolType    = reflect.TypeOf(false)
)

// Equivalent to html.EscapeString for HTML text, but writes the original
// chunks and constant entities instead of allocating a replacement string.
// This is not contextual escaping for JS, CSS or URL attributes.
func writeEscapedString(w io.Writer, s string, escape bool) error {
	if !escape {
		return writeString(w, s)
	}
	i := strings.IndexAny(s, "&'<>\"")
	if i < 0 {
		return writeString(w, s)
	}
	for i >= 0 {
		if i > 0 {
			if err := writeString(w, s[:i]); err != nil {
				return err
			}
		}
		entity := ""
		switch s[i] {
		case '&':
			entity = "&amp;"
		case '\'':
			entity = "&#39;"
		case '<':
			entity = "&lt;"
		case '>':
			entity = "&gt;"
		case '"':
			entity = "&#34;"
		}
		if err := writeString(w, entity); err != nil {
			return err
		}
		s = s[i+1:]
		i = strings.IndexAny(s, "&'<>\"")
	}
	if len(s) > 0 {
		return writeString(w, s)
	}
	return nil
}

func writeString(w io.Writer, s string) error {
	n, err := io.WriteString(w, s)
	if err == nil && n != len(s) {
		return io.ErrShortWrite
	}
	return err
}

type callFrame struct {
	scope                          globals
	localBase, stackBase, iterBase int
}
type machine struct {
	frames    [33]callFrame
	stack     []Value
	locals    []localSlot
	iters     []iterator
	args      []reflect.Value
	numberBuf [64]byte
}

func clearValues(a []Value) { clear(a) }

func (m *machine) pop() Value {
	i := len(m.stack) - 1
	v := m.stack[i]
	m.stack[i] = Value{}
	m.stack = m.stack[:i]
	return v
}
func (m *machine) push(v Value) { m.stack = append(m.stack, v) }
func (m *machine) dropArgs(start int) {
	clearValues(m.stack[start:])
	m.stack = m.stack[:start]
}
func (m *machine) replaceArgs(start int, v Value) {
	m.dropArgs(start)
	m.push(v)
}
func (m *machine) reset() {
	// Do not retain input data or references to a parent's pooled machine.
	clearValues(m.stack)
	for i := range m.locals {
		m.locals[i] = localSlot{}
	}
	for i := range m.iters {
		m.iters[i] = iterator{}
	}
	for i := range m.args {
		m.args[i] = reflect.Value{}
	}
	m.stack = m.stack[:0]
	m.locals = m.locals[:0]
	m.iters = m.iters[:0]
	m.args = m.args[:0]
}
func (m *machine) setLoop(base int, ins instruction, it *iterator) {
	if ins.b >= 0 {
		r := it.seq.Index(it.index)
		if ins.lazy {
			m.locals[base+ins.b] = localSlot{ref: r}
		} else {
			m.locals[base+ins.b] = localSlot{value: r.Interface()}
		}
	}
	if ins.c >= 0 {
		m.locals[base+ins.c] = localSlot{meta: loopInfo{it.index, it.seq.Len()}}
	}
}

func (m *machine) run(e *Engine, w io.Writer, name string, p *program, g globals, depth int) error {
	if depth >= len(m.frames) {
		return fmt.Errorf("ego: maximum include depth exceeded")
	}
	if p == nil {
		return fmt.Errorf("ego: unknown template %q", name)
	}
	if p.static {
		return p.writeStatic(w, name)
	}
	base, stackBase, iterBase := len(m.locals), len(m.stack), len(m.iters)
	frame := &m.frames[depth]
	*frame = callFrame{scope: g, localBase: base, stackBase: stackBase, iterBase: iterBase}
	// Expand the shared locals arena once, retain capacity between children.
	end := base + p.locals
	if end > cap(m.locals) {
		m.locals = append(m.locals, make([]localSlot, p.locals)...)
	} else {
		m.locals = m.locals[:end]
	}
	defer func() {
		clear(m.locals[base:])
		m.locals = m.locals[:base]
		clear(m.stack[stackBase:])
		m.stack = m.stack[:stackBase]
		clear(m.iters[iterBase:])
		m.iters = m.iters[:iterBase]
		*frame = callFrame{}
	}()
	pc := 0
	for pc < len(p.code) {
		ins := p.code[pc]
		pc++
		var err error
		switch ins.op {
		case opText:
			err = writeString(w, p.constants[ins.a].(string))
		case opConst:
			m.push(ValueOf(p.constants[ins.a]))
		case opGlobal:
			plan := p.fields[ins.a]
			key := plan.name
			v, ok := frame.scope.resolve(key, plan)
			if !ok {
				err = fmt.Errorf("undefined variable %q", key)
			} else {
				m.push(v.asValue())
			}
		case opLocal:
			m.push(m.locals[base+ins.a].asValue())
		case opStore:
			m.locals[base+ins.a] = localSlot{typed: m.pop()}
		case opMember:
			key := p.constants[ins.a].(string)
			v, ok := member(m.pop().Interface(), key)
			if !ok {
				err = fmt.Errorf("unknown property %q", key)
			} else {
				m.push(ValueOf(v))
			}
		case opLoadLocalField, opLoadGlobalField:
			var slot localSlot
			if ins.op == opLoadLocalField {
				slot = m.locals[base+ins.a]
			} else {
				root := p.fields[ins.a]
				var ok bool
				slot, ok = frame.scope.resolve(root.name, root)
				if !ok {
					err = fmt.Errorf("undefined variable %q", root.name)
					break
				}
			}
			plan := p.fields[ins.b]
			v, ok := slot.memberValue(plan)
			if !ok {
				err = fmt.Errorf("unknown property %q", plan.name)
			} else {
				m.push(v)
			}
		case opIndex:
			key, v := m.pop(), m.pop()
			var result any
			result, err = index(v.Interface(), key.Interface())
			if err == nil {
				m.push(ValueOf(result))
			}
		case opUnary:
			v := m.pop()
			switch token.Token(ins.a) {
			case token.NOT:
				m.push(BoolValue(!v.truth()))
			default:
				f, ok := v.number()
				if !ok {
					err = fmt.Errorf("unary operator requires number")
				} else {
					if token.Token(ins.a) == token.SUB {
						f = -f
					}
					m.push(FloatValue(f))
				}
			}
		case opBinary:
			b, a := m.pop(), m.pop()
			var v Value
			v, err = binaryTyped(token.Token(ins.a), a, b)
			if err == nil {
				m.push(v)
			}
		case opJump:
			pc = ins.a
		case opJFalse:
			if !m.pop().truth() {
				pc = ins.a
			}
		case opJFalseLocal:
			if !m.locals[base+ins.b].asValue().truth() {
				pc = ins.a
			}
		case opJFalseGlobal:
			plan := p.fields[ins.b]
			v, ok := frame.scope.resolve(plan.name, plan)
			if !ok {
				err = fmt.Errorf("undefined variable %q", plan.name)
			} else if !v.asValue().truth() {
				pc = ins.a
			}
		case opAnd:
			if !m.pop().truth() {
				m.push(BoolValue(false))
				pc = ins.a
			}
		case opOr:
			if m.pop().truth() {
				m.push(BoolValue(true))
				pc = ins.a
			}
		case opBool:
			m.push(BoolValue(m.pop().truth()))
		case opCall:
			start := len(m.stack) - ins.b
			var v any
			v, err = m.call(&p.calls[ins.a], m.stack[start:])
			if err == nil {
				m.replaceArgs(start, ValueOf(v))
			}
		case opCallNative, opCallNativeWrite:
			start := len(m.stack) - ins.b
			var v Value
			v, err = callNative(&p.calls[ins.a], m.stack[start:])
			if err == nil {
				if ins.op == opCallNativeWrite {
					m.dropArgs(start)
					err = m.writeTyped(w, v, ins.c != 0)
				} else {
					m.replaceArgs(start, v)
				}
			}
		case opIncludeLocalWrite:
			plan := &p.localIncludes[ins.a]
			slot := &m.locals[base+plan.slot]
			var child globals
			if slot.ref.IsValid() && plan.target != nil && plan.target.borrowSafe {
				// The caller remains suspended during the synchronous child
				// execution. No interface conversion of the entire row.
				child.dataRef = slot.ref
			} else {
				// A potentially effectful child must keep the original value
				// semantics (its enclosing loop was linked conservatively).
				child.data = slot.get()
			}
			err = m.run(e, w, plan.name, plan.target, child, depth+1)
		case opInclude, opIncludeWrite:
			plan := p.includes[ins.a]
			start := len(m.stack) - plan.argc
			inc, ok := m.stack[start].AsString()
			if !ok {
				err = fmt.Errorf("include name must be string")
				break
			}
			child := globals{parent: &frame.scope, owner: m, base: base, visible: plan.visible}
			if plan.argc == 2 {
				child = globals{data: m.stack[start+1].Interface()}
			}
			if ins.op == opIncludeWrite {
				// Raw include streams directly to the parent writer. Buffered
				// Render/RenderString still commit only on total success.
				err = m.run(e, w, inc, e.templates[inc], child, depth+1)
				if err == nil {
					m.dropArgs(start)
				}
			} else {
				var b strings.Builder
				err = m.run(e, &b, inc, e.templates[inc], child, depth+1)
				if err == nil {
					m.replaceArgs(start, StringValue(b.String()))
				}
			}
		case opEscape:
			err = m.writeTyped(w, m.pop(), true)
		case opRaw:
			err = m.writeTyped(w, m.pop(), false)
		case opWriteLocal:
			err = m.writeLocal(w, &m.locals[base+ins.a], ins.c != 0)
		case opWriteMember:
			err = m.writeMember(w, &m.locals[base+ins.a], p.fields[ins.b], ins.c != 0)
		case opWriteGlobal, opWriteGlobalMember:
			plan := p.fields[ins.a]
			name := plan.name
			slot, ok := frame.scope.resolve(name, plan)
			if !ok {
				err = fmt.Errorf("undefined variable %q", name)
				break
			}
			if ins.op == opWriteGlobal {
				err = m.writeLocal(w, &slot, ins.c != 0)
			} else {
				err = m.writeMember(w, &slot, p.fields[ins.b], ins.c != 0)
			}
		case opForIncludeLocalWrite:
			r := value(m.pop().Interface())
			if !r.IsValid() || (r.Kind() != reflect.Array && r.Kind() != reflect.Slice) {
				err = fmt.Errorf("for...of requires array or slice")
				break
			}
			body := p.code[pc]
			plan := &p.localIncludes[body.a]
			for i := 0; i < r.Len(); i++ {
				elem := r.Index(i)
				var child globals
				if ins.lazy && plan.target != nil && plan.target.borrowSafe {
					child.dataRef = elem
				} else {
					child.data = elem.Interface()
				}
				if err = m.run(e, w, plan.name, plan.target, child, depth+1); err != nil {
					ins.line = body.line
					break
				}
			}
			pc = ins.a
		case opFor:
			r := value(m.pop().Interface())
			if !r.IsValid() || (r.Kind() != reflect.Array && r.Kind() != reflect.Slice) {
				err = fmt.Errorf("for...of requires array or slice")
			} else if r.Len() == 0 {
				pc = ins.a
			} else {
				m.iters = append(m.iters, iterator{seq: r})
				m.setLoop(base, ins, &m.iters[len(m.iters)-1])
			}
		case opNext:
			i := len(m.iters) - 1
			it := &m.iters[i]
			it.index++
			if it.index < it.seq.Len() {
				m.setLoop(base, ins, it)
				pc = ins.a
			} else {
				m.iters[i] = iterator{}
				m.iters = m.iters[:i]
				if ins.b >= 0 {
					m.locals[base+ins.b] = localSlot{}
				}
				if ins.c >= 0 {
					m.locals[base+ins.c] = localSlot{}
				}
			}
		}
		if err != nil {
			return fmt.Errorf("ego: %s: line %d: %w", name, ins.line, err)
		}
	}
	return nil
}

func (m *machine) writeLocal(w io.Writer, s *localSlot, escape bool) error {
	if s.ref.IsValid() {
		if s.refKind != valueNull {
			return m.writeRefKind(w, s.ref, s.refKind, escape)
		}
		return m.writeRef(w, s.ref, escape)
	}
	return m.writeTyped(w, s.asValue(), escape)
}

func (m *machine) writeMember(w io.Writer, s *localSlot, plan *fieldPlan, escape bool) error {
	key := plan.name
	if s.meta.length > 0 {
		// Loop metadata is already stored as a typed struct in the local slot.
		switch key {
		case "index":
			return m.writeInt(w, int64(s.meta.index))
		case "length":
			return m.writeInt(w, int64(s.meta.length))
		case "first":
			return writeString(w, strconv.FormatBool(s.meta.index == 0))
		case "last":
			return writeString(w, strconv.FormatBool(s.meta.index == s.meta.length-1))
		}
	}
	r := s.ref
	if !r.IsValid() {
		r = reflect.ValueOf(s.get())
	}
	for r.IsValid() && (r.Kind() == reflect.Pointer || r.Kind() == reflect.Interface) {
		if r.IsNil() {
			r = reflect.Value{}
			break
		}
		r = r.Elem()
	}
	if r.IsValid() && r.Kind() == reflect.Struct {
		if f, kind, ok := plan.lookup(r); ok {
			return m.writeRefKind(w, f, kind, escape)
		}
	}
	v, ok := member(s.get(), key)
	if !ok {
		return fmt.Errorf("unknown property %q", key)
	}
	return m.writeValue(w, v, escape)
}

func (m *machine) writeRef(w io.Writer, r reflect.Value, escape bool) error {
	// Only exact primitive types take this fast path. Custom Stringer types
	// must still use the original stringify implementation.
	switch r.Type() {
	case stringType:
		return writeEscapedString(w, r.String(), escape)
	case intType, int64Type:
		return m.writeInt(w, r.Int())
	case uint64Type:
		return m.writeBytes(w, strconv.AppendUint(m.numberBuf[:0], r.Uint(), 10))
	case float64Type:
		return m.writeBytes(w, strconv.AppendFloat(m.numberBuf[:0], r.Float(), 'g', -1, 64))
	case boolType:
		return writeString(w, strconv.FormatBool(r.Bool()))
	}
	return m.writeValue(w, r.Interface(), escape)
}

func (m *machine) writeValue(w io.Writer, v any, escape bool) error {
	switch x := v.(type) {
	case string:
		return writeEscapedString(w, x, escape)
	case int:
		return m.writeInt(w, int64(x))
	case int64:
		return m.writeInt(w, x)
	case uint64:
		return m.writeBytes(w, strconv.AppendUint(m.numberBuf[:0], x, 10))
	case float64:
		return m.writeBytes(w, strconv.AppendFloat(m.numberBuf[:0], x, 'g', -1, 64))
	case bool:
		return writeString(w, strconv.FormatBool(x))
	default:
		return writeEscapedString(w, stringify(v), escape)
	}
}

func (m *machine) writeInt(w io.Writer, n int64) error {
	return m.writeBytes(w, strconv.AppendInt(m.numberBuf[:0], n, 10))
}

func (m *machine) writeBytes(w io.Writer, b []byte) error {
	n, err := w.Write(b)
	if err == nil && n != len(b) {
		return io.ErrShortWrite
	}
	return err
}

// Call metadata and argument types have already been checked by the compiler.
// Only compatibility helpers use reflect.Call; native calls have their own opcode.
func (m *machine) call(p *callPlan, args []Value) (result any, err error) {
	defer func() {
		if x := recover(); x != nil {
			result = nil
			err = fmt.Errorf("%s: panic: %v", p.name, x)
		}
	}()
	if cap(m.args) < len(args) {
		m.args = make([]reflect.Value, len(args))
	} else {
		m.args = m.args[:len(args)]
	}
	defer func() {
		for i := range m.args {
			m.args[i] = reflect.Value{}
		}
		m.args = m.args[:0]
	}()
	for i, a := range args {
		v, e := argument(a.Interface(), p.params[i])
		if e != nil {
			return nil, fmt.Errorf("%s: argument %d: %w", p.name, i+1, e)
		}
		m.args[i] = v
	}
	out := p.f.Call(m.args)
	if len(out) == 2 && !out[1].IsNil() {
		return nil, out[1].Interface().(error)
	}
	return out[0].Interface(), nil
}

func (m *machine) writeTyped(w io.Writer, v Value, escape bool) error {
	switch v.kind {
	case valueNull:
		return writeEscapedString(w, "", escape)
	case valueString:
		return writeEscapedString(w, v.str, escape)
	case valueInt, valueInt64:
		return m.writeInt(w, int64(v.bits))
	case valueUint64:
		return m.writeBytes(w, strconv.AppendUint(m.numberBuf[:0], v.bits, 10))
	case valueFloat64:
		return m.writeBytes(w, strconv.AppendFloat(m.numberBuf[:0], math.Float64frombits(v.bits), 'g', -1, 64))
	case valueBool:
		return writeString(w, strconv.FormatBool(v.bits != 0))
	default:
		return m.writeValue(w, v.obj, escape)
	}
}

func (m *machine) writeRefKind(w io.Writer, r reflect.Value, kind valueKind, escape bool) error {
	switch kind {
	case valueString:
		return writeEscapedString(w, r.String(), escape)
	case valueInt, valueInt64:
		return m.writeInt(w, r.Int())
	case valueUint64:
		return m.writeBytes(w, strconv.AppendUint(m.numberBuf[:0], r.Uint(), 10))
	case valueFloat64:
		return m.writeBytes(w, strconv.AppendFloat(m.numberBuf[:0], r.Float(), 'g', -1, 64))
	case valueBool:
		return writeString(w, strconv.FormatBool(r.Bool()))
	default:
		return m.writeValue(w, r.Interface(), escape)
	}
}
