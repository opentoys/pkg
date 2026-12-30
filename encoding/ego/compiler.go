package ego

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"regexp"
	"strconv"
	"strings"
)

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

func (c *compiler) field(name string) int {
	i := len(c.p.fields)
	c.p.fields = append(c.p.fields, &fieldPlan{name: name})
	return i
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

// Only raw output of a literal-name include with an unmodified local variable
// is specialized. Dynamic names, computed data and escaped includes retain
// their existing evaluation order and string-returning behavior.
func (c *compiler) directLocalInclude(x ast.Expr, env map[string]int) bool {
	n, ok := unparen(x).(*ast.CallExpr)
	if !ok || len(n.Args) != 2 {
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
		case opCall, opCallNative, opCallNativeWrite:
			// A Go helper may mutate collection elements; preserve the prior
			// per-iteration value snapshot on this less common path.
			canDefer = false
		}
	}
	return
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
			call, err := bindCall(name, f, len(n.Args))
			if err != nil {
				return err
			}
			i := len(c.p.calls)
			c.p.calls = append(c.p.calls, call)
			if call.native != nil {
				c.emit(opCallNative, i, len(n.Args), 0)
			} else {
				c.emit(opCall, i, len(n.Args), 0)
			}
		}
	default:
		return fmt.Errorf("unsupported expression %T", x)
	}
	return nil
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
	ifRE     = regexp.MustCompile(`(?s)^ifs*\((.*)\)\s*\{$`)
	elseIfRE = regexp.MustCompile(`(?s)^}\s*else\s+if\s*\((.*)\)\s*\{$`)
	elseRE   = regexp.MustCompile(`^}\s*else\s*\{$`)
	forRE    = regexp.MustCompile(`(?s)^for\s*\(\s*(const|let|var)\s+([A-Za-z_][A-Za-z0-9_]*)\s+of\s+(.+)\)\s*\{$`)
	letRE    = regexp.MustCompile(`(?s)^(let|const|var)\s+([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.+)$`)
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
		case tag == "}":
			if len(stack) == 1 {
				return fail("unexpected closing brace")
			}
			stack = stack[:len(stack)-1]
			continue
		case elseRE.MatchString(tag):
			if top.owner == nil || top.owner.kind != nIf || top.inElse {
				return fail("unexpected else")
			}
			top.dst = &top.owner.alt
			top.inElse = true
			continue
		case elseIfRE.MatchString(tag):
			if top.owner == nil || top.owner.kind != nIf || top.inElse {
				return fail("unexpected else if")
			}
			n.kind = nIf
			expr = elseIfRE.FindStringSubmatch(tag)[1]
			x, err := parseExpr(expr)
			if err != nil {
				return fail(err.Error())
			}
			n.expr = x
			top.owner.alt = append(top.owner.alt, n)
			top.owner, top.dst = n, &n.body
			continue
		case tag[0] == '=' || tag[0] == '-':
			n.kind = nEscape
			if tag[0] == '-' {
				n.kind = nRaw
			}
			expr = tag[1:]
		case ifRE.MatchString(tag):
			n.kind, expr = nIf, ifRE.FindStringSubmatch(tag)[1]
		case forRE.MatchString(tag):
			m := forRE.FindStringSubmatch(tag)
			n.kind, n.text, expr = nFor, m[2], m[3]
		case letRE.MatchString(tag):
			m := letRE.FindStringSubmatch(tag)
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
func parseExpr(s string) (ast.Expr, error) {
	var b strings.Builder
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
				return nil, fmt.Errorf("unclosed string")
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
						return nil, err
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
	x, err := parser.ParseExpr(strings.TrimSpace(b.String()))
	if err != nil {
		return nil, err
	}
	// Reject unsupported expression AST nodes at compile time.
	valid := true
	ast.Inspect(x, func(n ast.Node) bool {
		switch t := n.(type) {
		case nil, *ast.Ident, *ast.ParenExpr, *ast.SelectorExpr, *ast.IndexExpr:
		case *ast.BasicLit:
			if t.Kind != token.STRING && t.Kind != token.INT && t.Kind != token.FLOAT {
				valid = false
			}
		case *ast.CallExpr:
			if _, ok := t.Fun.(*ast.Ident); !ok || t.Ellipsis.IsValid() {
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
)

var opNames = [...]string{
	"TEXT", "CONST", "GLOBAL", "LOCAL", "STORE", "MEMBER", "INDEX", "UNARY",
	"BINARY", "JUMP", "JFALSE", "AND", "OR", "BOOL", "CALL", "INCLUDE",
	"ESCAPE", "RAW", "FOR", "NEXT", "WRITE_LOCAL", "WRITE_MEMBER",
	"INCLUDE_WRITE", "WRITE_GLOBAL", "WRITE_GLOBAL_MEMBER", "INCLUDE_LOCAL_WRITE",
	"JFALSE_GLOBAL", "JFALSE_LOCAL", "CALL_NATIVE", "CALL_NATIVE_WRITE", "FOR_INCLUDE_LOCAL_WRITE",
	"LOAD_LOCAL_FIELD", "LOAD_GLOBAL_FIELD",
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
		case opCall, opCallNative, opCallNativeWrite, opInclude, opIncludeWrite:
			p.borrowBase = false
			p.borrowSafe = false
			return
		}
	}
	p.borrowSafe = len(p.localIncludes) == 0
}
