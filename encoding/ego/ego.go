// Package ego implements a small EJS-inspired bytecode virtual machine using only the Go
// standard library. Templates must be trusted application code.
package ego

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"io"
	"io/fs"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	if err := e.parseTemplate(name, source); err != nil {
		return err
	}
	// Resolve forward references and refresh callers of a replaced template.
	if e.hasLocalLinks {
		e.linkLocalIncludes()
	}
	return nil
}

func (e *Engine) parseTemplate(name, source string) error {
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
	c.p.prepareBufferHint(nodes)
	c.p.prepareBorrow()
	e.templates[name] = c.p
	if len(c.p.localIncludes) > 0 {
		e.hasLocalLinks = true
	}
	return nil
}

func (e *Engine) ParseFS(fsys fs.FS, patterns ...string) error {
	loaded := false
	defer func() {
		// Earlier files remain installed if a later file fails. Refresh their
		// links, including any callers of templates replaced by the batch.
		if loaded && e.hasLocalLinks {
			e.linkLocalIncludes()
		}
	}()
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
			if err = e.parseTemplate(name, string(b)); err != nil {
				return err
			}
			loaded = true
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
	if p.bufferHint != 0 {
		b.Grow(p.bufferHint)
	}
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

// ----- Template compiler -----

type node struct {
	kind      byte
	line      int
	text      string
	expr      ast.Expr
	body, alt []*node
}

const (
	nText byte = iota
	nEscape
	nRaw
	nIf
	nFor
	nLet
)

type frame struct {
	owner  *node
	dst    *[]*node
	inElse bool
}

var (
	ifRE     = regexp.MustCompile("(?s)^if\\s*\\((.*)\\)\\s*\\{$")
	elseIfRE = regexp.MustCompile("(?s)^}\\s*else\\s+if\\s*\\((.*)\\)\\s*\\{$")
	elseRE   = regexp.MustCompile("^}\\s*else\\s*\\{$")
	forRE    = regexp.MustCompile("(?s)^for\\s*\\(\\s*(const|let|var)\\s+([A-Za-z_][A-Za-z0-9_]*)\\s+of\\s+(.+)\\)\\s*\\{$")
	letRE    = regexp.MustCompile("(?s)^(let|const|var)\\s+([A-Za-z_][A-Za-z0-9_]*)\\s*=\\s*(.+)$")
)

func compile(src string) ([]*node, error) {
	var root []*node
	stack := []frame{{dst: &root}}
	line := 1
	for len(src) > 0 {
		i := strings.Index(src, "<%")
		if i < 0 {
			i = len(src)
		}
		top := &stack[len(stack)-1]
		if i > 0 {
			*top.dst = append(*top.dst, &node{kind: nText, text: src[:i], line: line})
			line += strings.Count(src[:i], "\n")
			src = src[i:]
		}
		if len(src) == 0 {
			break
		}
		// <%% emits a literal opening tag.
		if strings.HasPrefix(src, "<%%") {
			*top.dst = append(*top.dst, &node{kind: nText, text: "<%", line: line})
			src = src[3:]
			continue
		}
		k := tagEnd(src[2:])
		if strings.HasPrefix(src, "<%#") {
			k = strings.Index(src[2:], "%>")
		}
		if k < 0 {
			return nil, fmt.Errorf("line %d: unclosed tag", line)
		}
		tag := strings.TrimSpace(src[2 : 2+k])
		n := &node{line: line}
		line += strings.Count(src[:k+4], "\n")
		src = src[k+4:]
		fail := func(msg string) ([]*node, error) {
			return nil, fmt.Errorf("line %d: %s", n.line, msg)
		}
		if tag == "" {
			return fail("empty tag")
		}
		if tag[0] == '#' {
			continue
		}
		var expr string
		switch {
		case tag[0] == '=' || tag[0] == '-':
			n.kind = nEscape
			if tag[0] == '-' {
				n.kind = nRaw
			}
			expr = tag[1:]
		case tag == "}":
			if len(stack) == 1 {
				return fail("unexpected closing brace")
			}
			stack = stack[:len(stack)-1]
			continue
		case tag[0] == '}':
			if elseRE.MatchString(tag) {
				if top.owner == nil || top.owner.kind != nIf || top.inElse {
					return fail("unexpected else")
				}
				top.dst = &top.owner.alt
				top.inElse = true
				continue
			}
			m := elseIfRE.FindStringSubmatch(tag)
			if m == nil {
				return fail("unsupported statement: " + tag)
			}
			if top.owner == nil || top.owner.kind != nIf || top.inElse {
				return fail("unexpected else if")
			}
			n.kind = nIf
			expr = m[1]
			x, err := parseExpr(expr)
			if err != nil {
				return fail(err.Error())
			}
			n.expr = x
			top.owner.alt = append(top.owner.alt, n)
			top.owner, top.dst = n, &n.body
			continue
		case strings.HasPrefix(tag, "if"):
			m := ifRE.FindStringSubmatch(tag)
			if m == nil {
				return fail("unsupported statement: " + tag)
			}
			n.kind, expr = nIf, m[1]
		case strings.HasPrefix(tag, "for"):
			m := forRE.FindStringSubmatch(tag)
			if m == nil {
				return fail("unsupported statement: " + tag)
			}
			n.kind, n.text, expr = nFor, m[2], m[3]
		case strings.HasPrefix(tag, "let"), strings.HasPrefix(tag, "const"), strings.HasPrefix(tag, "var"):
			m := letRE.FindStringSubmatch(tag)
			if m == nil {
				return fail("unsupported statement: " + tag)
			}
			n.kind, n.text, expr = nLet, m[2], strings.TrimSuffix(strings.TrimSpace(m[3]), ";")
		default:
			return fail("unsupported statement: " + tag)
		}
		x, err := parseExpr(expr)
		if err != nil {
			return fail(err.Error())
		}
		n.expr = x
		*top.dst = append(*top.dst, n)
		if n.kind == nIf || n.kind == nFor {
			stack = append(stack, frame{owner: n, dst: &n.body})
		}
	}
	if len(stack) != 1 {
		return nil, fmt.Errorf("line %d: unclosed block", stack[len(stack)-1].owner.line)
	}
	return root, nil
}

func tagEnd(s string) int {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && quote != '`' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' || c == '`' {
			quote = c
		} else if c == '%' && i+1 < len(s) && s[i+1] == '>' {
			return i
		}
	}
	return -1
}

// Normalize single-quoted JS-style strings into Go string literals. Go parser
// provides operator precedence and builds the expression AST; no Go code runs.
func normalizeExpr(s string) (string, error) {
	if !strings.ContainsRune(s, '\'') && !strings.Contains(s, "===") && !strings.Contains(s, "!==") {
		return s, nil
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '\'' || s[i] == '"' || s[i] == '`' {
			start, q := i, s[i]
			i++
			for i < len(s) && s[i] != q {
				if s[i] == '\\' && q != '`' {
					i++
				}
				i++
			}
			if i >= len(s) {
				return "", fmt.Errorf("unclosed string")
			}
			i++
			if q == '\'' {
				// strconv.UnquoteChar permits escaped single quotes and parses
				// the common Go/JS escape sequences.
				t := s[start+1 : i-1]
				var v strings.Builder
				for len(t) > 0 {
					r, multi, rest, err := strconv.UnquoteChar(t, '\'')
					if err != nil {
						return "", err
					}
					if multi {
						v.WriteRune(r)
					} else {
						v.WriteByte(byte(r))
					}
					t = rest
				}
				b.WriteString(strconv.Quote(v.String()))
			} else {
				b.WriteString(s[start:i])
			}
			continue
		}
		if strings.HasPrefix(s[i:], "===") || strings.HasPrefix(s[i:], "!==") {
			b.WriteString(s[i : i+2])
			i += 3
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String(), nil
}

func parseExpr(s string) (ast.Expr, error) {
	normalized, err := normalizeExpr(strings.TrimSpace(s))
	if err != nil {
		return nil, err
	}
	if strings.ContainsAny(normalized, "|$") {
		return parsePipeline(normalized)
	}
	return parseGoExpr(normalized, nil)
}

const pipelineExprName = "$pipe"

type pipelinePart struct {
	start, end   int
	placeholders []int
}

func parsePipeline(source string) (ast.Expr, error) {
	// Go's scanner distinguishes | from || and skips quoted text and comments.
	file := token.NewFileSet().AddFile("", -1, len(source))
	var tokens scanner.Scanner
	tokens.Init(file, []byte(source), nil, 0)
	var parts []pipelinePart
	part := pipelinePart{end: len(source)}
	depth := 0
	for {
		pos, kind, literal := tokens.Scan()
		if kind == token.EOF {
			break
		}
		offset := file.Offset(pos)
		switch kind {
		case token.LPAREN, token.LBRACK, token.LBRACE:
			depth++
		case token.RPAREN, token.RBRACK, token.RBRACE:
			depth--
		case token.OR:
			if depth == 0 {
				part.end = offset
				parts = append(parts, part)
				part = pipelinePart{start: offset + 1, end: len(source)}
			}
		case token.ILLEGAL:
			if literal == "$" {
				part.placeholders = append(part.placeholders, offset-part.start)
			}
		}
	}
	parts = append(parts, part)
	if len(parts[0].placeholders) != 0 {
		return nil, fmt.Errorf("$ can only be used inside a pipeline stage")
	}
	first, err := parseGoExpr(source[parts[0].start:parts[0].end], nil)
	if err != nil || len(parts) == 1 {
		return first, err
	}
	pipe := &ast.CallExpr{Fun: ast.NewIdent(pipelineExprName), Args: []ast.Expr{first}}
	for i, part := range parts[1:] {
		stage, err := parseGoExpr(source[part.start:part.end], part.placeholders)
		if err != nil {
			return nil, fmt.Errorf("pipeline stage %d: %w", i+1, err)
		}
		if _, ok := unparen(stage).(*ast.CallExpr); !ok {
			return nil, fmt.Errorf("pipeline stage %d: expected a function call", i+1)
		}
		pipe.Args = append(pipe.Args, stage)
	}
	return pipe, nil
}

func parseGoExpr(s string, placeholders []int) (ast.Expr, error) {
	var x ast.Expr
	var err error
	if len(placeholders) == 0 {
		x, err = parser.ParseExpr(s)
	} else {
		src := []byte(s)
		positions := make(map[int]bool, len(placeholders))
		for _, offset := range placeholders {
			src[offset] = '_'
			positions[offset] = true
		}
		files := token.NewFileSet()
		x, err = parser.ParseExprFrom(files, "", src, 0)
		if err == nil {
			ast.Inspect(x, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && id.Name == "_" {
					offset := files.PositionFor(id.Pos(), false).Offset
					if positions[offset] {
						id.Name = "$"
						delete(positions, offset)
					}
				}
				return true
			})
			if len(positions) != 0 {
				return nil, fmt.Errorf("$ must be a standalone pipeline operand")
			}
		}
	}
	if err != nil {
		return nil, err
	}
	// Reject unsupported expression AST nodes at compile time.
	valid := true
	ast.Inspect(x, func(n ast.Node) bool {
		switch t := n.(type) {
		case nil, *ast.Ident, *ast.ParenExpr, *ast.IndexExpr:
		case *ast.SelectorExpr:
			if t.Sel.Name == "$" {
				valid = false
			}
		case *ast.BasicLit:
			if t.Kind != token.STRING && t.Kind != token.INT && t.Kind != token.FLOAT {
				valid = false
			}
		case *ast.CallExpr:
			if id, ok := t.Fun.(*ast.Ident); !ok || id.Name == "$" {
				valid = false
			}
		case *ast.UnaryExpr:
			if t.Op != token.NOT && t.Op != token.ADD && t.Op != token.SUB {
				valid = false
			}
		case *ast.BinaryExpr:
			switch t.Op {
			case token.ADD, token.SUB, token.MUL, token.QUO, token.REM, token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ, token.LAND, token.LOR:
			default:
				valid = false
			}
		default:
			valid = false
		}
		return valid
	})
	if !valid {
		return nil, fmt.Errorf("unsupported expression: %s", s)
	}
	return x, nil
}

// ----- Values and operations -----

func value(v any) reflect.Value {
	return indirect(reflect.ValueOf(v))
}
func indirect(r reflect.Value) reflect.Value {
	for r.IsValid() && (r.Kind() == reflect.Pointer || r.Kind() == reflect.Interface) {
		if r.IsNil() {
			return reflect.Value{}
		}
		r = r.Elem()
	}
	return r
}

type fieldKey struct {
	typ  reflect.Type
	name string
}
type fieldPath struct {
	index []int
	found bool
}

var fieldCache sync.Map

func member(v any, name string) (any, bool) {
	switch x := v.(type) {
	case map[string]any:
		if val, ok := x[name]; ok {
			return val, true
		}
		if name == "length" {
			return len(x), true
		}
		return nil, false
	case loopInfo:
		switch name {
		case "index":
			return x.index, true
		case "first":
			return x.index == 0, true
		case "last":
			return x.index == x.length-1, true
		case "length":
			return x.length, true
		}
		return nil, false
	}
	r := value(v)
	if !r.IsValid() {
		return nil, false
	}
	if r.Kind() == reflect.Map && r.Type().Key().Kind() == reflect.String {
		m := r.MapIndex(reflect.ValueOf(name).Convert(r.Type().Key()))
		if m.IsValid() {
			return m.Interface(), true
		}
	}
	if r.Kind() == reflect.Struct {
		if f, ok := structField(r, name); ok {
			return f.Interface(), true
		}
	}
	if name == "length" {
		switch r.Kind() {
		case reflect.Array, reflect.Slice, reflect.String, reflect.Map:
			return r.Len(), true
		}
	}
	return nil, false
}

// structField returns the actual field, not an interface-boxed copy.
func structField(r reflect.Value, name string) (reflect.Value, bool) {
	key := fieldKey{r.Type(), name}
	cached, ok := fieldCache.Load(key)
	if !ok {
		f, found := key.typ.FieldByName(name)
		cached = fieldPath{index: f.Index, found: found}
		fieldCache.Store(key, cached)
	}
	path := cached.(fieldPath)
	if path.found {
		f, err := r.FieldByIndexErr(path.index)
		if err == nil && f.IsValid() && f.CanInterface() {
			return f, true
		}
	}
	return reflect.Value{}, false
}

func index(v, key any) (any, error) {
	r := value(v)
	if !r.IsValid() {
		return nil, fmt.Errorf("cannot index nil")
	}
	switch r.Kind() {
	case reflect.Map:
		k, err := argument(key, r.Type().Key())
		if err != nil {
			return nil, err
		}
		if !k.Comparable() {
			return nil, fmt.Errorf("uncomparable map key")
		}
		m := r.MapIndex(k)
		if m.IsValid() {
			return m.Interface(), nil
		}
		return nil, fmt.Errorf("missing map key %v", key)
	case reflect.Array, reflect.Slice, reflect.String:
		k, err := argument(key, reflect.TypeOf(int(0)))
		if err != nil {
			return nil, err
		}
		i := int(k.Int())
		if i < 0 || i >= r.Len() {
			return nil, fmt.Errorf("index %d out of bounds", i)
		}
		if r.Kind() == reflect.String {
			return string(r.String()[i : i+1]), nil
		}
		return r.Index(i).Interface(), nil
	}
	return nil, fmt.Errorf("cannot index %T", v)
}

func stringify(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	if !value(v).IsValid() {
		return ""
	}
	return fmt.Sprint(v)
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint64:
		return float64(x), true
	case float64:
		return x, true
	case float32:
		return float64(x), true
	}
	r := value(v)
	switch r.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(r.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(r.Uint()), true
	case reflect.Float32, reflect.Float64:
		return r.Float(), true
	}
	return 0, false
}

func truth(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0 && !math.IsNaN(x)
	}
	r := value(v)
	switch r.Kind() {
	case reflect.Invalid:
		return false
	case reflect.Bool:
		return r.Bool()
	case reflect.String:
		return r.Len() != 0
	case reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return !r.IsNil()
	}
	if f, ok := number(v); ok {
		return f != 0 && !math.IsNaN(f)
	}
	return true
}

func binary(op token.Token, a, b any) (any, error) {
	if op == token.LAND {
		return truth(a) && truth(b), nil
	}
	if op == token.LOR {
		return truth(a) || truth(b), nil
	}
	x, xok := number(a)
	y, yok := number(b)
	if op == token.EQL || op == token.NEQ {
		eq := reflect.DeepEqual(a, b)
		if xok && yok {
			eq = x == y
		}
		if op == token.NEQ {
			eq = !eq
		}
		return eq, nil
	}
	if op == token.ADD {
		if _, ok := a.(string); ok {
			return stringify(a) + stringify(b), nil
		}
		if _, ok := b.(string); ok {
			return stringify(a) + stringify(b), nil
		}
	}
	if xok && yok {
		switch op {
		case token.ADD:
			return x + y, nil
		case token.SUB:
			return x - y, nil
		case token.MUL:
			return x * y, nil
		case token.QUO:
			if y == 0 {
				return nil, fmt.Errorf("division by zero")
			}
			return x / y, nil
		case token.REM:
			if y == 0 {
				return nil, fmt.Errorf("remainder by zero")
			}
			return math.Mod(x, y), nil
		case token.LSS:
			return x < y, nil
		case token.LEQ:
			return x <= y, nil
		case token.GTR:
			return x > y, nil
		case token.GEQ:
			return x >= y, nil
		}
	}
	if a, ok := a.(string); ok {
		if b, ok := b.(string); ok {
			switch op {
			case token.LSS:
				return a < b, nil
			case token.LEQ:
				return a <= b, nil
			case token.GTR:
				return a > b, nil
			case token.GEQ:
				return a >= b, nil
			}
		}
	}
	return nil, fmt.Errorf("operator %s not supported for %T and %T", op, a, b)
}

// ----- Go function bridge -----

var errorType = reflect.TypeOf((*error)(nil)).Elem()

func argument(a any, t reflect.Type) (reflect.Value, error) {
	r := reflect.ValueOf(a)
	if !r.IsValid() {
		switch t.Kind() {
		case reflect.Interface, reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
			return reflect.Zero(t), nil
		}
		return reflect.Value{}, fmt.Errorf("nil is not %v", t)
	}
	if r.Type().AssignableTo(t) {
		return r, nil
	}
	// Exact integer conversions avoid round-off when passing IDs to Go helpers.
	dst := reflect.New(t).Elem()
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		var n int64
		ok := true
		switch r.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			n = r.Int()
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			if r.Uint() > uint64(1<<63-1) {
				ok = false
			} else {
				n = int64(r.Uint())
			}
		case reflect.Float32, reflect.Float64:
			f := r.Float()
			if math.Trunc(f) != f || f < -math.Ldexp(1, 63) || f >= math.Ldexp(1, 63) || math.IsNaN(f) {
				ok = false
			} else {
				n = int64(f)
			}
		default:
			ok = false
		}
		if ok && !dst.OverflowInt(n) {
			dst.SetInt(n)
			return dst, nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		var n uint64
		ok := true
		switch r.Kind() {
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			n = r.Uint()
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			if r.Int() < 0 {
				ok = false
			} else {
				n = uint64(r.Int())
			}
		case reflect.Float32, reflect.Float64:
			f := r.Float()
			if math.Trunc(f) != f || f < 0 || f >= math.Ldexp(1, 64) || math.IsNaN(f) {
				ok = false
			} else {
				n = uint64(f)
			}
		default:
			ok = false
		}
		if ok && !dst.OverflowUint(n) {
			dst.SetUint(n)
			return dst, nil
		}
	case reflect.Float32, reflect.Float64:
		if f, ok := number(a); ok && !dst.OverflowFloat(f) {
			dst.SetFloat(f)
			return dst, nil
		}
	case reflect.String:
		if r.Kind() == reflect.String {
			dst.SetString(r.String())
			return dst, nil
		}
	case reflect.Bool:
		if r.Kind() == reflect.Bool {
			dst.SetBool(r.Bool())
			return dst, nil
		}
	}
	return reflect.Value{}, fmt.Errorf("cannot convert %T to %v", a, t)
}

// ----- Bytecode compiler -----

type opcode uint8

const (
	opText opcode = iota
	opConst
	opGlobal
	opLocal
	opStore
	opMember
	opIndex
	opUnary
	opBinary
	opJump
	opJFalse
	opAnd
	opOr
	opBool
	opCall
	opInclude
	opEscape
	opRaw
	opFor
	opNext
	opWriteLocal
	opWriteMember
	opIncludeWrite
	opWriteGlobal
	opWriteGlobalMember
	opIncludeLocalWrite
	opJFalseGlobal
	opJFalseLocal
	opCallNative
	opCallNativeWrite
	opForIncludeLocalWrite
	opLoadLocalField
	opLoadGlobalField
	opCallSpread
)

var opNames = [...]string{
	"TEXT", "CONST", "GLOBAL", "LOCAL", "STORE", "MEMBER", "INDEX", "UNARY",
	"BINARY", "JUMP", "JFALSE", "AND", "OR", "BOOL", "CALL", "INCLUDE",
	"ESCAPE", "RAW", "FOR", "NEXT", "WRITE_LOCAL", "WRITE_MEMBER",
	"INCLUDE_WRITE", "WRITE_GLOBAL", "WRITE_GLOBAL_MEMBER", "INCLUDE_LOCAL_WRITE",
	"JFALSE_GLOBAL", "JFALSE_LOCAL", "CALL_NATIVE", "CALL_NATIVE_WRITE", "FOR_INCLUDE_LOCAL_WRITE",
	"LOAD_LOCAL_FIELD", "LOAD_GLOBAL_FIELD", "CALL_SPREAD",
}

// Operands are constant-pool indexes, local slots, token codes or jump targets.
// Instructions are immutable during rendering. Field access plans have
// separate atomic, immutable-after-publication specialization records.
type instruction struct {
	op      opcode
	a, b, c int
	line    int
	lazy    bool // for/next: defer boxing the loop element until directly needed
}
type program struct {
	code          []instruction
	constants     []any
	calls         []callPlan
	fields        []*fieldPlan
	includes      []includePlan
	localIncludes []localIncludePlan
	borrowLoops   []borrowLoopPlan
	borrowBase    bool
	borrowSafe    bool
	locals        int
	static        bool
	staticText    string
	bufferHint    int
}

const maxBufferHint = 32 << 10

func (p *program) prepareBufferHint(nodes []*node) {
	if p.static {
		return
	}
	// Top-level text has a known size. Conditional text and repeated output
	// remain dynamic, so they are excluded from this initial capacity.
	for _, n := range nodes {
		if n.kind != nText {
			continue
		}
		p.bufferHint += min(len(n.text), maxBufferHint-p.bufferHint)
		if p.bufferHint == maxBufferHint {
			break
		}
	}
	if p.bufferHint < 128 {
		p.bufferHint = 0
	}
}

func (p *program) prepareStatic() {
	for _, ins := range p.code {
		if ins.op != opText {
			return
		}
	}
	p.static = true
	if len(p.code) == 1 {
		p.staticText = p.constants[p.code[0].a].(string)
		return
	}
	var b strings.Builder
	for _, ins := range p.code {
		b.WriteString(p.constants[ins.a].(string))
	}
	p.staticText = b.String()
}

func (p *program) writeStatic(w io.Writer, name string) error {
	if p.staticText == "" {
		return nil
	}
	if err := writeString(w, p.staticText); err != nil {
		line := 1
		if len(p.code) > 0 {
			line = p.code[0].line
		}
		return fmt.Errorf("ego: %s: line %d: %w", name, line, err)
	}
	return nil
}

type includePlan struct {
	argc    int
	visible map[string]int
}

// A literal-name include with a direct local data argument has no operand
// stack arguments. A target pointer is linked after all known Parse calls.
type localIncludePlan struct {
	name   string
	slot   int
	target *program
}
type borrowLoopPlan struct {
	init, next int
	deps       []int // localIncludes indexes in the loop body, including nested loops
}

// This syntactic check is intentionally conservative. A normal include or Go
// helper can observe/mutate data, so it cannot be assumed safe for borrowing.
// Rendering still requires read-only input data (including Stringer methods).
func (p *program) prepareBorrow() {
	p.borrowBase = true
	for _, ins := range p.code {
		switch ins.op {
		case opCall, opCallNative, opCallNativeWrite, opCallSpread, opInclude, opIncludeWrite:
			p.borrowBase = false
			p.borrowSafe = false
			return
		}
	}
	p.borrowSafe = len(p.localIncludes) == 0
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

type callPlan struct {
	name        string
	f           reflect.Value
	params      []reflect.Type
	native      NativeFunc
	spreadArity int
}
type compiler struct {
	e    *Engine
	p    *program
	line int
}

func (c *compiler) emit(op opcode, a, b, d int) int {
	i := len(c.p.code)
	c.p.code = append(c.p.code, instruction{op: op, a: a, b: b, c: d, line: c.line})
	return i
}
func (c *compiler) constant(v any) int {
	i := len(c.p.constants)
	c.p.constants = append(c.p.constants, v)
	return i
}
func (c *compiler) slot() int {
	i := c.p.locals
	c.p.locals++
	return i
}
func cloneSlots(src map[string]int) map[string]int {
	dst := make(map[string]int, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
func (c *compiler) block(nodes []*node, env map[string]int) error {
	for _, n := range nodes {
		c.line = n.line
		if n.kind == nText {
			c.emit(opText, c.constant(n.text), 0, 0)
			continue
		}
		if n.kind == nRaw && c.directLocalInclude(n.expr, env) {
			continue
		}
		if (n.kind == nEscape || n.kind == nRaw) && c.directOutput(n.expr, env, n.kind == nEscape) {
			continue
		}
		if n.kind == nIf {
			jump := -1
			if id, ok := unparen(n.expr).(*ast.Ident); ok && !literalName(id.Name) {
				if slot, ok := localIndex(env, id.Name); ok {
					jump = c.emit(opJFalseLocal, 0, slot, 0)
				} else {
					jump = c.emit(opJFalseGlobal, 0, c.field(id.Name), 0)
				}
			}
			if jump < 0 {
				if err := c.expr(n.expr, env); err != nil {
					return fmt.Errorf("line %d: %w", n.line, err)
				}
				jump = c.emit(opJFalse, 0, 0, 0)
			}
			if err := c.block(n.body, cloneSlots(env)); err != nil {
				return err
			}
			c.line = n.line
			end := c.emit(opJump, 0, 0, 0)
			c.p.code[jump].a = len(c.p.code)
			if err := c.block(n.alt, cloneSlots(env)); err != nil {
				return err
			}
			c.p.code[end].a = len(c.p.code)
			continue
		}
		if err := c.expr(n.expr, env); err != nil {
			return fmt.Errorf("line %d: %w", n.line, err)
		}
		// An include used as the entire raw-output expression can stream into
		// the current writer. Escaped output and all other expressions still
		// require the rendered child string.
		if n.kind == nRaw && isDirectInclude(n.expr) {
			last := len(c.p.code) - 1
			c.p.code[last].op = opIncludeWrite
			continue
		}
		if n.kind == nRaw || n.kind == nEscape {
			last := len(c.p.code) - 1
			if last >= 0 && c.p.code[last].op == opCallNative {
				c.p.code[last].op = opCallNativeWrite
				if n.kind == nEscape {
					c.p.code[last].c = 1
				}
				continue
			}
		}
		switch n.kind {
		case nEscape:
			c.emit(opEscape, 0, 0, 0)
		case nRaw:
			c.emit(opRaw, 0, 0, 0)
		case nLet:
			i := c.slot()
			env[n.text] = i
			c.emit(opStore, i, 0, 0)
		case nFor:
			if n.text == "loop" {
				return fmt.Errorf("line %d: loop is reserved in for...of", n.line)
			}
			child := cloneSlots(env)
			item, meta := c.slot(), c.slot()
			child[n.text], child["loop"] = item, meta
			j := c.emit(opFor, 0, item, meta)
			begin := len(c.p.code)
			if err := c.block(n.body, child); err != nil {
				return err
			}
			// Slot usage is determined from the emitted body. Local slots used
			// only by an implicit include must be kept as well.
			useItem, useMeta, canDefer, deps := c.loopUses(begin, item, meta)
			if !useItem {
				item = -1
			}
			if !useMeta {
				meta = -1
			}
			c.line = n.line
			next := c.emit(opNext, begin, item, meta)
			c.p.code[next].lazy = canDefer
			c.p.code[j].a = len(c.p.code)
			c.p.code[j].b, c.p.code[j].c = item, meta
			c.p.code[j].lazy = canDefer
			if next == begin+1 && c.p.code[begin].op == opIncludeLocalWrite &&
				item >= 0 && meta < 0 && c.p.localIncludes[c.p.code[begin].a].slot == item {
				c.p.code[j].op = opForIncludeLocalWrite
			}
			if canDefer && len(deps) > 0 {
				// Start conservative until the named targets are linked.
				c.p.code[j].lazy = false
				c.p.code[next].lazy = false
				c.p.borrowLoops = append(c.p.borrowLoops, borrowLoopPlan{init: j, next: next, deps: deps})
			}
		}
	}
	return nil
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

// Only raw output of a literal-name include with an unmodified local variable
// is specialized. Dynamic names, computed data and escaped includes retain
// their existing evaluation order and string-returning behavior.
func (c *compiler) directLocalInclude(x ast.Expr, env map[string]int) bool {
	n, ok := unparen(x).(*ast.CallExpr)
	if !ok || n.Ellipsis.IsValid() || len(n.Args) != 2 {
		return false
	}
	fn, ok := n.Fun.(*ast.Ident)
	if !ok || fn.Name != "include" {
		return false
	}
	name, ok := unparen(n.Args[0]).(*ast.BasicLit)
	if !ok || name.Kind != token.STRING {
		return false
	}
	target, err := strconv.Unquote(name.Value)
	if err != nil {
		return false
	}
	id, ok := unparen(n.Args[1]).(*ast.Ident)
	if !ok {
		return false
	}
	slot, ok := localIndex(env, id.Name)
	if !ok {
		return false
	}
	i := len(c.p.localIncludes)
	c.p.localIncludes = append(c.p.localIncludes, localIncludePlan{name: target, slot: slot})
	c.emit(opIncludeLocalWrite, i, 0, 0)
	return true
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

// Direct variable and single-level property output can avoid the operand stack.
func (c *compiler) directOutput(x ast.Expr, env map[string]int, escape bool) bool {
	flag := 0
	if escape {
		flag = 1
	}
	switch n := x.(type) {
	case *ast.ParenExpr:
		return c.directOutput(n.X, env, escape)
	case *ast.Ident:
		if slot, ok := localIndex(env, n.Name); ok {
			c.emit(opWriteLocal, slot, 0, flag)
			return true
		}
		if !literalName(n.Name) {
			c.emit(opWriteGlobal, c.field(n.Name), 0, flag)
			return true
		}
	case *ast.SelectorExpr:
		if id, ok := n.X.(*ast.Ident); ok {
			if slot, ok := localIndex(env, id.Name); ok {
				c.emit(opWriteMember, slot, c.field(n.Sel.Name), flag)
				return true
			}
			if !literalName(id.Name) {
				c.emit(opWriteGlobalMember, c.field(id.Name), c.field(n.Sel.Name), flag)
				return true
			}
		}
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

func (c *compiler) loopUses(begin, item, meta int) (useItem, useMeta, canDefer bool, deps []int) {
	canDefer = true
	used := func(slot int) {
		if slot == item {
			useItem = true
		}
		if slot == meta {
			useMeta = true
		}
	}
	for _, ins := range c.p.code[begin:] {
		switch ins.op {
		case opLocal, opWriteLocal, opWriteMember, opLoadLocalField:
			used(ins.a)
		case opJFalseLocal:
			used(ins.b)
		case opIncludeLocalWrite:
			used(c.p.localIncludes[ins.a].slot)
			deps = append(deps, ins.a)
		case opInclude, opIncludeWrite:
			// Includes may run Go helpers and observe the loop slot by name.
			canDefer = false
			plan := c.p.includes[ins.a]
			if plan.argc == 1 {
				for _, slot := range plan.visible {
					used(slot)
				}
			}
		case opCall, opCallNative, opCallNativeWrite, opCallSpread:
			// A Go helper may mutate collection elements; preserve the prior
			// per-iteration value snapshot on this less common path.
			canDefer = false
		}
	}
	return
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
func (c *compiler) expr(x ast.Expr, env map[string]int) error {
	switch n := x.(type) {
	case *ast.ParenExpr:
		return c.expr(n.X, env)
	case *ast.BasicLit:
		v, err := literal(n)
		if err != nil {
			return err
		}
		c.emit(opConst, c.constant(v), 0, 0)
	case *ast.Ident:
		switch n.Name {
		case "true":
			c.emit(opConst, c.constant(true), 0, 0)
		case "false":
			c.emit(opConst, c.constant(false), 0, 0)
		case "null", "nil", "undefined":
			c.emit(opConst, c.constant(nil), 0, 0)
		default:
			if i, ok := env[n.Name]; ok {
				c.emit(opLocal, i, 0, 0)
			} else {
				c.emit(opGlobal, c.field(n.Name), 0, 0)
			}
		}
	case *ast.SelectorExpr:
		if id, ok := unparen(n.X).(*ast.Ident); ok && !literalName(id.Name) {
			if slot, ok := localIndex(env, id.Name); ok {
				c.emit(opLoadLocalField, slot, c.field(n.Sel.Name), 0)
			} else {
				c.emit(opLoadGlobalField, c.field(id.Name), c.field(n.Sel.Name), 0)
			}
			return nil
		}
		if err := c.expr(n.X, env); err != nil {
			return err
		}
		c.emit(opMember, c.constant(n.Sel.Name), 0, 0)
	case *ast.IndexExpr:
		if err := c.expr(n.X, env); err != nil {
			return err
		}
		if err := c.expr(n.Index, env); err != nil {
			return err
		}
		c.emit(opIndex, 0, 0, 0)
	case *ast.UnaryExpr:
		if err := c.expr(n.X, env); err != nil {
			return err
		}
		c.emit(opUnary, int(n.Op), 0, 0)
	case *ast.BinaryExpr:
		if err := c.expr(n.X, env); err != nil {
			return err
		}
		if n.Op == token.LAND || n.Op == token.LOR {
			op := opAnd
			if n.Op == token.LOR {
				op = opOr
			}
			j := c.emit(op, 0, 0, 0)
			if err := c.expr(n.Y, env); err != nil {
				return err
			}
			c.emit(opBool, 0, 0, 0)
			c.p.code[j].a = len(c.p.code)
		} else {
			if err := c.expr(n.Y, env); err != nil {
				return err
			}
			c.emit(opBinary, int(n.Op), 0, 0)
		}
	case *ast.CallExpr:
		name := n.Fun.(*ast.Ident).Name
		if name == pipelineExprName {
			if err := c.expr(n.Args[0], env); err != nil {
				return err
			}
			stageEnv := cloneSlots(env)
			slot := c.slot()
			stageEnv["$"] = slot
			for _, stage := range n.Args[1:] {
				c.emit(opStore, slot, 0, 0)
				if err := c.expr(stage, stageEnv); err != nil {
					return err
				}
			}
			return nil
		}
		spread := n.Ellipsis.IsValid()
		if spread && name == "include" {
			return fmt.Errorf("include does not accept argument expansion")
		}
		for _, a := range n.Args {
			if err := c.expr(a, env); err != nil {
				return err
			}
		}
		if name == "include" {
			if len(n.Args) < 1 || len(n.Args) > 2 {
				return fmt.Errorf("include(name[, data]) expected")
			}
			i := len(c.p.includes)
			c.p.includes = append(c.p.includes, includePlan{argc: len(n.Args), visible: cloneSlots(env)})
			c.emit(opInclude, i, 0, 0)
		} else {
			f, ok := c.e.funcs[name]
			if !ok {
				return fmt.Errorf("unknown function %q", name)
			}
			call, err := bindCall(name, f, len(n.Args), spread)
			if err != nil {
				return err
			}
			i := len(c.p.calls)
			c.p.calls = append(c.p.calls, call)
			switch {
			case spread:
				c.emit(opCallSpread, i, len(n.Args), 0)
			case call.native != nil:
				c.emit(opCallNative, i, len(n.Args), 0)
			default:
				c.emit(opCall, i, len(n.Args), 0)
			}
		}
	default:
		return fmt.Errorf("unsupported expression %T", x)
	}
	return nil
}
func bindCall(name string, fn any, argc int, spread bool) (callPlan, error) {
	var native NativeFunc
	arity := -1
	switch f := fn.(type) {
	case NativeFunc:
		native = f
	case func([]Value) (Value, error):
		native = NativeFunc(f)
	case nativeBinding:
		native, arity = f.fn, f.arity
		if arity < 0 {
			return callPlan{}, fmt.Errorf("%s: invalid native arity %d", name, arity)
		}
	default:
		if !spread {
			if b, ok := autoNative(fn); ok && b.arity == argc {
				return callPlan{name: name, native: b.fn}, nil
			}
		}
		return bindReflectCall(name, fn, argc, spread)
	}
	if native == nil {
		return callPlan{}, fmt.Errorf("%s: nil native function", name)
	}
	if arity >= 0 && ((!spread && argc != arity) || (spread && argc-1 > arity)) {
		return callPlan{}, fmt.Errorf("%s: expected %d arguments, got %d", name, arity, argc)
	}
	return callPlan{name: name, native: native, spreadArity: arity}, nil
}

func bindReflectCall(name string, fn any, argc int, spread bool) (callPlan, error) {
	f := reflect.ValueOf(fn)
	p := callPlan{name: name, f: f}
	if !f.IsValid() || f.Kind() != reflect.Func || f.IsNil() {
		return p, fmt.Errorf("%s: not a function", name)
	}
	t := f.Type()
	if t.NumOut() < 1 || t.NumOut() > 2 || (t.NumOut() == 2 && t.Out(1) != errorType) {
		return p, fmt.Errorf("%s: expected T or (T,error)", name)
	}
	min := t.NumIn()
	if t.IsVariadic() {
		min--
	}
	if spread {
		if !t.IsVariadic() {
			return p, fmt.Errorf("%s: argument expansion requires a variadic Go function", name)
		}
		if argc-1 < min {
			return p, fmt.Errorf("%s: argument expansion requires %d explicit fixed arguments", name, min)
		}
		p.params = make([]reflect.Type, t.NumIn())
		for i := range p.params {
			p.params[i] = t.In(i)
		}
		return p, nil
	}
	if argc < min || (!t.IsVariadic() && argc != min) {
		return p, fmt.Errorf("%s: wrong argument count %d", name, argc)
	}
	p.params = make([]reflect.Type, argc)
	for i := range p.params {
		if t.IsVariadic() && i >= min {
			p.params[i] = t.In(min).Elem()
		} else {
			p.params[i] = t.In(i)
		}
	}
	return p, nil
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
		case opCall, opCallNative, opCallNativeWrite, opCallSpread:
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
		case opCallSpread:
			start := len(m.stack) - ins.b
			var result Value
			result, err = m.callSpread(&p.calls[ins.a], start)
			if err == nil {
				m.replaceArgs(start, result)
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
			target := e.templates[inc]
			if ins.op == opIncludeWrite {
				// Raw include streams directly to the parent writer. Buffered
				// Render/RenderString still commit only on total success.
				err = m.run(e, w, inc, target, child, depth+1)
				if err == nil {
					m.dropArgs(start)
				}
			} else {
				var b strings.Builder
				if target != nil && target.bufferHint != 0 {
					b.Grow(target.bufferHint)
				}
				err = m.run(e, &b, inc, target, child, depth+1)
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

// ----- Typed operand values and native Go adapters -----

func (m *machine) callSpread(p *callPlan, start int) (Value, error) {
	last := len(m.stack) - 1
	seq := reflect.ValueOf(m.stack[last].Interface())
	if !seq.IsValid() || seq.Kind() != reflect.Slice {
		return Value{}, fmt.Errorf("%s: argument before ... must be a slice", p.name)
	}
	if p.native == nil {
		return m.callReflectSpread(p, m.stack[start:last], seq)
	}
	argc := last - start + seq.Len()
	if p.spreadArity >= 0 && argc != p.spreadArity {
		return Value{}, fmt.Errorf("%s: expected %d arguments after expansion, got %d", p.name, p.spreadArity, argc)
	}
	m.dropArgs(last)
	m.stack = slices.Grow(m.stack, seq.Len())[:last+seq.Len()]
	for i := last; i < len(m.stack); i++ {
		m.stack[i] = valueFromRef(seq.Index(i - last))
	}
	return callNative(p, m.stack[start:])
}

func (m *machine) callReflectSpread(p *callPlan, prefix []Value, seq reflect.Value) (result Value, err error) {
	defer func() {
		if x := recover(); x != nil {
			result, err = Value{}, fmt.Errorf("%s: panic: %v", p.name, x)
		}
	}()
	fixed := len(p.params) - 1
	if cap(m.args) < len(p.params) {
		m.args = make([]reflect.Value, len(p.params))
	} else {
		m.args = m.args[:len(p.params)]
	}
	args := m.args
	defer func() {
		clear(args)
		m.args = m.args[:0]
	}()
	for i := 0; i < fixed; i++ {
		v, err := argument(prefix[i].Interface(), p.params[i])
		if err != nil {
			return Value{}, fmt.Errorf("%s: argument %d: %w", p.name, i+1, err)
		}
		args[i] = v
	}
	sliceType := p.params[fixed]
	tail := seq
	if len(prefix) != fixed || !seq.Type().AssignableTo(sliceType) {
		extra := len(prefix) - fixed
		tail = reflect.MakeSlice(sliceType, extra+seq.Len(), extra+seq.Len())
		for i := 0; i < tail.Len(); i++ {
			var input any
			if i < extra {
				input = prefix[fixed+i].Interface()
			} else {
				input = seq.Index(i - extra).Interface()
			}
			v, err := argument(input, sliceType.Elem())
			if err != nil {
				return Value{}, fmt.Errorf("%s: argument %d after expansion: %w", p.name, fixed+i+1, err)
			}
			tail.Index(i).Set(v)
		}
	}
	args[fixed] = tail
	out := p.f.CallSlice(args)
	if len(out) == 2 && !out[1].IsNil() {
		return Value{}, out[1].Interface().(error)
	}
	return ValueOf(out[0].Interface()), nil
}

type valueKind uint8

const (
	valueNull valueKind = iota
	valueObject
	valueString
	valueInt
	valueInt64
	valueUint64
	valueFloat64
	valueBool
)

// Value stores exact built-in primitive types inline. Named types, pointers,
// collections and other Go values retain their original dynamic type in obj.
type Value struct {
	kind valueKind
	bits uint64
	str  string
	obj  any
}

func IntValue(v int) Value       { return Value{kind: valueInt, bits: uint64(int64(v))} }
func Int64Value(v int64) Value   { return Value{kind: valueInt64, bits: uint64(v)} }
func Uint64Value(v uint64) Value { return Value{kind: valueUint64, bits: v} }
func FloatValue(v float64) Value { return Value{kind: valueFloat64, bits: math.Float64bits(v)} }
func BoolValue(v bool) Value {
	if v {
		return Value{kind: valueBool, bits: 1}
	}
	return Value{kind: valueBool}
}
func StringValue(v string) Value { return Value{kind: valueString, str: v} }

func ValueOf(v any) Value {
	switch x := v.(type) {
	case nil:
		return Value{}
	case string:
		return StringValue(x)
	case int:
		return IntValue(x)
	case int64:
		return Int64Value(x)
	case uint64:
		return Uint64Value(x)
	case float64:
		return FloatValue(x)
	case bool:
		return BoolValue(x)
	default:
		return Value{kind: valueObject, obj: v}
	}
}
func (v Value) Interface() any {
	switch v.kind {
	case valueString:
		return v.str
	case valueInt:
		return int(int64(v.bits))
	case valueInt64:
		return int64(v.bits)
	case valueUint64:
		return v.bits
	case valueFloat64:
		return math.Float64frombits(v.bits)
	case valueBool:
		return v.bits != 0
	case valueObject:
		return v.obj
	default:
		return nil
	}
}
func (v Value) number() (float64, bool) {
	switch v.kind {
	case valueInt, valueInt64:
		return float64(int64(v.bits)), true
	case valueUint64:
		return float64(v.bits), true
	case valueFloat64:
		return math.Float64frombits(v.bits), true
	case valueObject:
		return number(v.obj)
	}
	return 0, false
}
func (v Value) truth() bool {
	switch v.kind {
	case valueNull:
		return false
	case valueString:
		return v.str != ""
	case valueInt, valueInt64, valueUint64, valueBool:
		return v.bits != 0
	case valueFloat64:
		f := math.Float64frombits(v.bits)
		return f != 0 && !math.IsNaN(f)
	default:
		return truth(v.obj)
	}
}
func (v Value) int64() (int64, bool) {
	switch v.kind {
	case valueInt, valueInt64:
		return int64(v.bits), true
	case valueUint64:
		return int64(v.bits), v.bits <= uint64(1<<63-1)
	case valueFloat64:
		f := math.Float64frombits(v.bits)
		if math.Trunc(f) == f && f >= -math.Ldexp(1, 63) && f < math.Ldexp(1, 63) {
			return int64(f), true
		}
	}
	return 0, false
}
func (v Value) uint64() (uint64, bool) {
	switch v.kind {
	case valueUint64:
		return v.bits, true
	case valueInt, valueInt64:
		return v.bits, int64(v.bits) >= 0
	case valueFloat64:
		f := math.Float64frombits(v.bits)
		if math.Trunc(f) == f && f >= 0 && f < math.Ldexp(1, 64) {
			return uint64(f), true
		}
	}
	return 0, false
}

// Typed accessors suitable for direct Native callbacks.
func (v Value) Int64() (int64, bool)     { return v.int64() }
func (v Value) Uint64() (uint64, bool)   { return v.uint64() }
func (v Value) Float64() (float64, bool) { return v.number() }
func (v Value) AsString() (string, bool) { return v.str, v.kind == valueString }
func (v Value) Bool() (bool, bool)       { return v.bits != 0, v.kind == valueBool }

func primitiveKind(t reflect.Type) valueKind {
	switch t {
	case stringType:
		return valueString
	case intType:
		return valueInt
	case int64Type:
		return valueInt64
	case uint64Type:
		return valueUint64
	case float64Type:
		return valueFloat64
	case boolType:
		return valueBool
	}
	return valueObject
}
func valueFromRef(r reflect.Value) Value { return valueFromRefKind(r, primitiveKind(r.Type())) }
func valueFromRefKind(r reflect.Value, kind valueKind) Value {
	switch kind {
	case valueString:
		return StringValue(r.String())
	case valueInt:
		return IntValue(int(r.Int()))
	case valueInt64:
		return Int64Value(r.Int())
	case valueUint64:
		return Uint64Value(r.Uint())
	case valueFloat64:
		return FloatValue(r.Float())
	case valueBool:
		return BoolValue(r.Bool())
	}
	return ValueOf(r.Interface())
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

// NativeFunc receives a borrowed operand slice valid only during the call.
// Do not retain it or mutate it. A callback may return an error or panic;
// both use the existing template error propagation.
type NativeFunc func([]Value) (Value, error)
type nativeBinding struct {
	arity int
	fn    NativeFunc
}

// Native registers an explicit VM-native callback with a fixed arity.
func Native(arity int, fn NativeFunc) any { return nativeBinding{arity: arity, fn: fn} }

func callNative(p *callPlan, args []Value) (result Value, err error) {
	defer func() {
		if x := recover(); x != nil {
			result = Value{}
			err = fmt.Errorf("%s: panic: %v", p.name, x)
		}
	}()
	result, err = p.native(args)
	if err != nil {
		return Value{}, fmt.Errorf("%s: %w", p.name, err)
	}
	return result, nil
}

// Fast typed conversions for common exact primitives. Uncommon types use the
// same conversion rules as ordinary FuncMap functions, without reflect.Call.
func nativeArg[T any](v Value) (T, error) {
	var out T
	switch p := any(&out).(type) {
	case *string:
		if x, ok := v.AsString(); ok {
			*p = x
			return out, nil
		}
	case *int:
		if x, ok := v.int64(); ok && int64(int(x)) == x {
			*p = int(x)
			return out, nil
		}
	case *int64:
		if x, ok := v.int64(); ok {
			*p = x
			return out, nil
		}
	case *uint64:
		if x, ok := v.uint64(); ok {
			*p = x
			return out, nil
		}
	case *float64:
		if x, ok := v.number(); ok {
			*p = x
			return out, nil
		}
	case *bool:
		if x, ok := v.Bool(); ok {
			*p = x
			return out, nil
		}
	case *any:
		*p = v.Interface()
		return out, nil
	}
	return nativeArgFallback[T](v)
}
func nativeArgFallback[T any](v Value) (T, error) {
	var zero T
	r, err := argument(v.Interface(), reflect.TypeOf((*T)(nil)).Elem())
	if err != nil {
		return zero, err
	}
	if r.Kind() == reflect.Interface && r.IsNil() {
		return zero, nil
	}
	return r.Interface().(T), nil
}
func nativeResult[T any](v T) Value {
	switch p := any(&v).(type) {
	case *string:
		return StringValue(*p)
	case *int:
		return IntValue(*p)
	case *int64:
		return Int64Value(*p)
	case *uint64:
		return Uint64Value(*p)
	case *float64:
		return FloatValue(*p)
	case *bool:
		return BoolValue(*p)
	default:
		return ValueOf(v)
	}
}
func Native0[R any](fn func() R) any {
	if fn == nil {
		return nativeBinding{arity: 0}
	}
	return nativeBinding{0, func(_ []Value) (Value, error) { return nativeResult(fn()), nil }}
}
func Native1[A, R any](fn func(A) R) any {
	if fn == nil {
		return nativeBinding{arity: 1}
	}
	return native1E(func(a A) (R, error) { return fn(a), nil })
}
func Native2[A, B, R any](fn func(A, B) R) any {
	if fn == nil {
		return nativeBinding{arity: 2}
	}
	return native2E(func(a A, b B) (R, error) { return fn(a, b), nil })
}
func Native3[A, B, C, R any](fn func(A, B, C) R) any {
	if fn == nil {
		return nativeBinding{arity: 3}
	}
	return native3E(func(a A, b B, c C) (R, error) { return fn(a, b, c), nil })
}
func Native0E[R any](fn func() (R, error)) any {
	if fn == nil {
		return nativeBinding{arity: 0}
	}
	return nativeBinding{0, func(_ []Value) (Value, error) { r, e := fn(); return nativeResult(r), e }}
}
func Native1E[A, R any](fn func(A) (R, error)) any             { return native1E(fn) }
func Native2E[A, B, R any](fn func(A, B) (R, error)) any       { return native2E(fn) }
func Native3E[A, B, C, R any](fn func(A, B, C) (R, error)) any { return native3E(fn) }
func native1E[A, R any](fn func(A) (R, error)) nativeBinding {
	if fn == nil {
		return nativeBinding{arity: 1}
	}
	return nativeBinding{1, func(args []Value) (Value, error) {
		a, e := nativeArg[A](args[0])
		if e != nil {
			return Value{}, fmt.Errorf("argument 1: %w", e)
		}
		r, e := fn(a)
		return nativeResult(r), e
	}}
}
func native2E[A, B, R any](fn func(A, B) (R, error)) nativeBinding {
	if fn == nil {
		return nativeBinding{arity: 2}
	}
	return nativeBinding{2, func(args []Value) (Value, error) {
		a, e := nativeArg[A](args[0])
		if e != nil {
			return Value{}, fmt.Errorf("argument 1: %w", e)
		}
		b, e := nativeArg[B](args[1])
		if e != nil {
			return Value{}, fmt.Errorf("argument 2: %w", e)
		}
		r, e := fn(a, b)
		return nativeResult(r), e
	}}
}
func native3E[A, B, C, R any](fn func(A, B, C) (R, error)) nativeBinding {
	if fn == nil {
		return nativeBinding{arity: 3}
	}
	return nativeBinding{3, func(args []Value) (Value, error) {
		a, e := nativeArg[A](args[0])
		if e != nil {
			return Value{}, fmt.Errorf("argument 1: %w", e)
		}
		b, e := nativeArg[B](args[1])
		if e != nil {
			return Value{}, fmt.Errorf("argument 2: %w", e)
		}
		c, e := nativeArg[C](args[2])
		if e != nil {
			return Value{}, fmt.Errorf("argument 3: %w", e)
		}
		r, e := fn(a, b, c)
		return nativeResult(r), e
	}}
}
func autoNative(fn any) (nativeBinding, bool) {
	var wrapped any
	switch f := fn.(type) {
	case func() string:
		wrapped = Native0(f)
	case func() int:
		wrapped = Native0(f)
	case func() bool:
		wrapped = Native0(f)
	case func(string) string:
		wrapped = Native1(f)
	case func(string) (string, error):
		wrapped = Native1E(f)
	case func(any) string:
		wrapped = Native1(f)
	case func(any) (int, error):
		wrapped = Native1E(f)
	case func(int) int:
		wrapped = Native1(f)
	case func(int, int) int:
		wrapped = Native2(f)
	case func(int, int, int) int:
		wrapped = Native3(f)
	case func(float64, int) string:
		wrapped = Native2(f)
	case func(string, string) string:
		wrapped = Native2(f)
	case func(string) bool:
		wrapped = Native1(f)
	case func(int64, int64) int64:
		wrapped = Native2(f)
	default:
		return nativeBinding{}, false
	}
	b := wrapped.(nativeBinding)
	return b, b.fn != nil
}

// ----- Per-instruction field specialization -----
// Each access site caches its first struct type, immutable index path and
// primitive output kind. Other input types use the normal field lookup;
// never replace a hot site's cache or assume all renders use the same type.
type fieldSpecialization struct {
	typ   reflect.Type
	index []int
	found bool
	kind  valueKind
}
type fieldPlan struct {
	name string
	mono atomic.Pointer[fieldSpecialization]
}

func (c *compiler) field(name string) int {
	i := len(c.p.fields)
	c.p.fields = append(c.p.fields, &fieldPlan{name: name})
	return i
}
func (p *fieldPlan) lookup(r reflect.Value) (reflect.Value, valueKind, bool) {
	t := r.Type()
	spec := p.mono.Load()
	if spec == nil {
		f, ok := t.FieldByName(p.name)
		fresh := &fieldSpecialization{typ: t, index: f.Index, found: ok}
		if ok {
			fresh.kind = primitiveKind(f.Type)
		}
		if p.mono.CompareAndSwap(nil, fresh) {
			spec = fresh
		} else {
			spec = p.mono.Load()
		}
	}
	if spec.typ != t {
		f, ok := structField(r, p.name)
		if !ok {
			return reflect.Value{}, valueNull, false
		}
		return f, primitiveKind(f.Type()), true
	}
	if !spec.found {
		return reflect.Value{}, valueNull, false
	}
	var f reflect.Value
	if len(spec.index) == 1 {
		f = r.Field(spec.index[0])
	} else {
		var err error
		f, err = r.FieldByIndexErr(spec.index)
		if err != nil {
			return reflect.Value{}, valueNull, false
		}
	}
	if !f.IsValid() || !f.CanInterface() {
		return reflect.Value{}, valueNull, false
	}
	return f, spec.kind, true
}
func resolveField(r reflect.Value, name string, p *fieldPlan) (reflect.Value, valueKind, bool) {
	if p != nil {
		return p.lookup(r)
	}
	f, ok := structField(r, name)
	if !ok {
		return reflect.Value{}, valueNull, false
	}
	return f, primitiveKind(f.Type()), true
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
