// Package ego implements a small EJS-inspired bytecode virtual machine using only the Go
// standard library. Templates must be trusted application code.
package ego

import (
	"fmt"
	"go/ast"
	"go/token"
	"io"
	"io/fs"
	"math"
	"reflect"
	"strconv"
	"strings"
	"sync"
)

// FuncMap registers ordinary Go functions: func(...) T or func(...) (T,error),
// or a Native/Native0..3 adapter.
type FuncMap map[string]any

// Engine is configured before use. Parse and function registration must not run
// concurrently with Render. Multiple renders can run concurrently. Treat data
// as read-only for the duration of rendering; the lazy loop path reads fields
// directly from the original collection.
type Engine struct {
	funcs         FuncMap
	templates     map[string]*program
	pool          sync.Pool
	hasLocalLinks bool
}

func New(maps ...FuncMap) *Engine {
	e := &Engine{funcs: FuncMap{
		"str": stringify,
		"len": func(v any) (int, error) {
			r := value(v)
			if r.IsValid() {
				switch r.Kind() {
				case reflect.Array, reflect.Slice, reflect.Map, reflect.String:
					return r.Len(), nil
				}
			}
			return 0, fmt.Errorf("len: unsupported type %T", v)
		},
	}, templates: make(map[string]*program)}
	for _, m := range maps {
		for name, fn := range m {
			e.funcs[name] = fn
		}
	}
	return e
}

func (e *Engine) Parse(name, source string) error {
	if name == "" {
		return fmt.Errorf("ego: empty template name")
	}
	nodes, err := compile(source)
	if err != nil {
		return fmt.Errorf("ego: %s: %w", name, err)
	}
	c := compiler{e: e, p: &program{}}
	if err := c.block(nodes, make(map[string]int)); err != nil {
		return fmt.Errorf("ego: %s: %w", name, err)
	}
	c.p.prepareStatic()
	c.p.prepareBorrow()
	e.templates[name] = c.p
	if len(c.p.localIncludes) > 0 {
		e.hasLocalLinks = true
	}
	// Resolve forward references and invalidate callers when a target is
	// re-parsed. Parse must not run concurrently with rendering.
	if e.hasLocalLinks {
		e.linkLocalIncludes()
	}
	return nil
}

func (e *Engine) ParseFS(fsys fs.FS, patterns ...string) error {
	for _, pattern := range patterns {
		names, err := fs.Glob(fsys, pattern)
		if err != nil {
			return err
		}
		if len(names) == 0 {
			return fmt.Errorf("ego: no file matches %q", pattern)
		}
		for _, name := range names {
			b, err := fs.ReadFile(fsys, name)
			if err != nil {
				return err
			}
			if err = e.Parse(name, string(b)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Render buffers the whole page so an expression error cannot emit half a page.
func (e *Engine) Render(w io.Writer, name string, data any) error {
	s, err := e.RenderString(name, data)
	if err != nil {
		return err
	}
	return writeString(w, s)
}

func (e *Engine) RenderString(name string, data any) (string, error) {
	p, ok := e.templates[name]
	if !ok {
		return "", fmt.Errorf("ego: unknown template %q", name)
	}
	if p.static {
		return p.staticText, nil
	}
	var b strings.Builder
	if err := e.executeProgram(&b, name, p, globals{data: data}, 0); err != nil {
		return "", err
	}
	return b.String(), nil
}

// RenderTo streams output directly to w. On error a prefix may have been written.
// Render instead buffers the entire page before writing.
func (e *Engine) RenderTo(w io.Writer, name string, data any) error {
	p, ok := e.templates[name]
	if !ok {
		return fmt.Errorf("ego: unknown template %q", name)
	}
	// Check before constructing globals so a static render never allocates a VM context.
	if p.static {
		return p.writeStatic(w, name)
	}
	return e.executeProgram(w, name, p, globals{data: data}, 0)
}

func (e *Engine) linkLocalIncludes() {
	// All mutations occur during Parse, never during rendering.
	for _, p := range e.templates {
		for i := range p.localIncludes {
			plan := &p.localIncludes[i]
			plan.target = e.templates[plan.name]
		}
	}
	// 1=visiting, 2=safe, 3=unsafe. Missing/cyclic dependencies are unsafe,
	// so forward references and recursion never relax the snapshot rule.
	states := make(map[*program]uint8, len(e.templates))
	var visit func(*program) bool
	visit = func(p *program) bool {
		if p == nil {
			return false
		}
		if state := states[p]; state != 0 {
			return state == 2
		}
		states[p] = 1
		safe := p.borrowBase
		if safe {
			for _, plan := range p.localIncludes {
				if !visit(plan.target) {
					safe = false
					break
				}
			}
		}
		if safe {
			states[p] = 2
		} else {
			states[p] = 3
		}
		return safe
	}
	for _, p := range e.templates {
		p.borrowSafe = visit(p)
	}
	for _, p := range e.templates {
		for _, loop := range p.borrowLoops {
			safe := true
			for _, i := range loop.deps {
				target := p.localIncludes[i].target
				if target == nil || !target.borrowSafe {
					safe = false
					break
				}
			}
			p.code[loop.init].lazy = safe
			p.code[loop.next].lazy = safe
		}
	}
}

func cloneSlots(src map[string]int) map[string]int {
	dst := make(map[string]int, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func unparen(x ast.Expr) ast.Expr {
	for {
		n, ok := x.(*ast.ParenExpr)
		if !ok {
			return x
		}
		x = n.X
	}
}

func isDirectInclude(x ast.Expr) bool {
	switch n := x.(type) {
	case *ast.ParenExpr:
		return isDirectInclude(n.X)
	case *ast.CallExpr:
		id, ok := n.Fun.(*ast.Ident)
		return ok && id.Name == "include"
	}
	return false
}

func literalName(name string) bool {
	switch name {
	case "true", "false", "nil", "null", "undefined":
		return true
	}
	return false
}
func localIndex(env map[string]int, name string) (int, bool) {
	if literalName(name) {
		return 0, false
	}
	i, ok := env[name]
	return i, ok
}

func literal(n *ast.BasicLit) (any, error) {
	switch n.Kind {
	case token.STRING:
		return strconv.Unquote(n.Value)
	case token.INT:
		return strconv.ParseInt(n.Value, 0, 64)
	case token.FLOAT:
		return strconv.ParseFloat(n.Value, 64)
	}
	return nil, fmt.Errorf("unsupported literal %s", n.Value)
}

// Disassemble provides a human-readable listing for development/diagnostics.
func (e *Engine) Disassemble(name string) (string, error) {
	p, ok := e.templates[name]
	if !ok {
		return "", fmt.Errorf("ego: unknown template %q", name)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "locals=%d constants=%d\n", p.locals, len(p.constants))
	for i, ins := range p.code {
		fmt.Fprintf(&b, "%04d  %-9s %d %d %d", i, opNames[ins.op], ins.a, ins.b, ins.c)
		switch ins.op {
		case opConst, opText, opMember:
			fmt.Fprintf(&b, "  ; %q", fmt.Sprint(p.constants[ins.a]))
		case opWriteGlobal, opGlobal:
			fmt.Fprintf(&b, "  ; %s", p.fields[ins.a].name)
		case opWriteGlobalMember, opLoadGlobalField:
			fmt.Fprintf(&b, "  ; %s.%s", p.fields[ins.a].name, p.fields[ins.b].name)
		case opJFalseGlobal:
			fmt.Fprintf(&b, "  ; %s", p.fields[ins.b].name)
		case opIncludeLocalWrite:
			plan := p.localIncludes[ins.a]
			fmt.Fprintf(&b, "  ; %q local=%d borrow=%t", plan.name, plan.slot, plan.target != nil && plan.target.borrowSafe)
		case opCall, opCallNative, opCallNativeWrite:
			fmt.Fprintf(&b, "  ; %s", p.calls[ins.a].name)
		case opWriteMember, opLoadLocalField:
			fmt.Fprintf(&b, "  ; %q specialized", p.fields[ins.b].name)
		case opFor, opNext, opForIncludeLocalWrite:
			fmt.Fprintf(&b, "  ; lazy=%t", ins.lazy)
		case opBinary, opUnary:
			fmt.Fprintf(&b, "  ; %s", token.Token(ins.a))
		}
		fmt.Fprintf(&b, "  (line %d)\n", ins.line)
	}
	return b.String(), nil
}

func (e *Engine) executeProgram(w io.Writer, name string, p *program, g globals, depth int) error {
	m, _ := e.pool.Get().(*machine)
	if m == nil {
		m = &machine{stack: make([]Value, 0, 16)}
	}
	defer func() {
		m.reset()
		if cap(m.stack)+cap(m.locals)+cap(m.iters)+cap(m.args) <= 4096 {
			e.pool.Put(m)
		}
	}()
	return m.run(e, w, name, p, g, depth)
}

// ----- Stack virtual machine -----

// A globals value is embedded in the pooled machine. Inherited includes
// borrow the suspended parent's locals via an immutable compile-time slot map.
// An explicit include data argument starts a new scope, including nil.
type globals struct {
	data    any
	dataRef reflect.Value // explicitly borrowed local, valid only while caller is suspended
	parent  *globals
	owner   *machine
	base    int
	visible map[string]int
}

// Direct output can consume a reflected root struct field without boxing it.
func (g *globals) resolve(name string, plan *fieldPlan) (localSlot, bool) {
	for ; g != nil; g = g.parent {
		if i, ok := g.visible[name]; ok {
			return g.owner.locals[g.base+i], true
		}
		if g.parent == nil {
			if g.dataRef.IsValid() {
				r := indirect(g.dataRef)
				if !r.IsValid() {
					return localSlot{}, false
				}
				if r.Type() == mapAnyType {
					data := r.Interface().(map[string]any)
					if v, ok := data[name]; ok {
						return localSlot{value: v}, true
					}
					if name == "length" {
						return localSlot{typed: IntValue(len(data))}, true
					}
					return localSlot{}, false
				}
				if r.Kind() == reflect.Struct {
					if f, k, ok := resolveField(r, name, plan); ok {
						return localSlot{ref: f, refKind: k}, true
					}
				}
				// String-key maps and primitive length properties can also be
				// resolved without materializing the whole collection.
				if r.Kind() == reflect.Map && r.Type().Key().Kind() == reflect.String {
					f := r.MapIndex(reflect.ValueOf(name).Convert(r.Type().Key()))
					if f.IsValid() {
						return localSlot{ref: f}, true
					}
				}
				if name == "length" {
					switch r.Kind() {
					case reflect.Array, reflect.Slice, reflect.String, reflect.Map:
						return localSlot{value: r.Len()}, true
					}
				}
				// Preserve special member semantics and named/dynamic types
				// in uncommon cases. This fallback may allocate.
				if v, ok := member(g.dataRef.Interface(), name); ok {
					return localSlot{value: v}, true
				}
				return localSlot{}, false
			}
			if data, ok := g.data.(map[string]any); ok {
				if v, found := data[name]; found {
					return localSlot{value: v}, true
				}
				if name == "length" {
					return localSlot{value: len(data)}, true
				}
				return localSlot{}, false
			}
			r := value(g.data)
			if r.IsValid() && r.Kind() == reflect.Struct {
				if f, k, ok := resolveField(r, name, plan); ok {
					return localSlot{ref: f, refKind: k}, true
				}
			}
			if v, ok := member(g.data, name); ok {
				return localSlot{value: v}, true
			}
			return localSlot{}, false
		}
	}
	return localSlot{}, false
}

type loopInfo struct{ index, length int }
type iterator struct {
	seq   reflect.Value
	index int
}

// localSlot holds lazy reflect values and loop metadata without interface boxing.
// Normal let variables and the eager snapshot fallback use value.
type localSlot struct {
	value   any
	typed   Value
	ref     reflect.Value
	refKind valueKind
	meta    loopInfo
}

func (s *localSlot) get() any {
	if s.ref.IsValid() {
		return s.ref.Interface()
	}
	if s.meta.length > 0 {
		return s.meta
	}
	if s.typed.kind != valueNull {
		return s.typed.Interface()
	}
	return s.value
}
func (s *localSlot) asValue() Value {
	if s.ref.IsValid() {
		if s.refKind != valueNull {
			return valueFromRefKind(s.ref, s.refKind)
		}
		return valueFromRef(s.ref)
	}
	if s.meta.length > 0 {
		return ValueOf(s.meta)
	}
	if s.typed.kind != valueNull {
		return s.typed
	}
	return ValueOf(s.value)
}

// Arithmetic and comparisons on ordinary numeric values avoid any boxing.
// Preserve the old implementation for named types, strings mixed with numbers
// and other dynamic values, including the original equality/conversion rules.
func binaryTyped(op token.Token, a, b Value) (Value, error) {
	if a.kind != valueObject && b.kind != valueObject {
		x, xok := a.number()
		y, yok := b.number()
		if xok && yok {
			switch op {
			case token.EQL:
				return BoolValue(x == y), nil
			case token.NEQ:
				return BoolValue(x != y), nil
			case token.ADD:
				return FloatValue(x + y), nil
			case token.SUB:
				return FloatValue(x - y), nil
			case token.MUL:
				return FloatValue(x * y), nil
			case token.QUO:
				if y == 0 {
					return Value{}, fmt.Errorf("division by zero")
				}
				return FloatValue(x / y), nil
			case token.REM:
				if y == 0 {
					return Value{}, fmt.Errorf("remainder by zero")
				}
				return FloatValue(math.Mod(x, y)), nil
			case token.LSS:
				return BoolValue(x < y), nil
			case token.LEQ:
				return BoolValue(x <= y), nil
			case token.GTR:
				return BoolValue(x > y), nil
			case token.GEQ:
				return BoolValue(x >= y), nil
			}
		}
		if a.kind == valueString && b.kind == valueString {
			switch op {
			case token.ADD:
				return StringValue(a.str + b.str), nil
			case token.EQL:
				return BoolValue(a.str == b.str), nil
			case token.NEQ:
				return BoolValue(a.str != b.str), nil
			case token.LSS:
				return BoolValue(a.str < b.str), nil
			case token.LEQ:
				return BoolValue(a.str <= b.str), nil
			case token.GTR:
				return BoolValue(a.str > b.str), nil
			case token.GEQ:
				return BoolValue(a.str >= b.str), nil
			}
		}
		if op == token.EQL || op == token.NEQ {
			eq := a.kind == b.kind && a.bits == b.bits && a.str == b.str
			if op == token.NEQ {
				eq = !eq
			}
			return BoolValue(eq), nil
		}
	}
	v, err := binary(op, a.Interface(), b.Interface())
	return ValueOf(v), err
}

func (s *localSlot) memberValue(plan *fieldPlan) (Value, bool) {
	key := plan.name
	if s.meta.length > 0 {
		switch key {
		case "index":
			return IntValue(s.meta.index), true
		case "length":
			return IntValue(s.meta.length), true
		case "first":
			return BoolValue(s.meta.index == 0), true
		case "last":
			return BoolValue(s.meta.index == s.meta.length-1), true
		}
	}
	r := s.ref
	if !r.IsValid() {
		r = reflect.ValueOf(s.get())
	}
	r = indirect(r)
	if r.IsValid() && r.Kind() == reflect.Struct {
		if f, k, ok := plan.lookup(r); ok {
			return valueFromRefKind(f, k), true
		}
	}
	v, ok := member(s.get(), key)
	return ValueOf(v), ok
}
