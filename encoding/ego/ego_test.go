package ego

import (
	"bytes"
	"errors"
	"fmt"
	htmlstd "html"
	htmltemplate "html/template"
	"io"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	texttemplate "text/template"
)

func TestPipeline(t *testing.T) {
	inputCalls := 0
	engine := New(FuncMap{
		"input": func() int {
			inputCalls++
			return 10
		},
		"add":  Native2(func(a, b int) int { return a + b }),
		"max":  func(a, b int) int { return max(a, b) },
		"pair": func(a, b string) string { return a + ":" + b },
		"sum": func(base int, values ...int) int {
			for _, value := range values {
				base += value
			}
			return base
		},
	})
	source := `<%= input() | add(10, $) | max($, 100) %>;` +
		`<%= 10 | add($, $) %>;` +
		`<%= "a|$" | pair($, 'b|$') %>;` +
		`<%= false || true %>;` +
		`<% let total = numbers | sum(100, $...) %><%= total %>`
	if err := engine.Parse("pipeline", source); err != nil {
		t.Fatal(err)
	}
	got, err := engine.RenderString("pipeline", map[string]any{"numbers": []int{2, 3}})
	if err != nil || got != "100;20;a|$:b|$;true;105" || inputCalls != 1 {
		t.Fatalf("render = %q, %v; input called %d times", got, err, inputCalls)
	}

	for _, source := range []string{
		`<%= $ %>`,
		`<%= $ | add(1, $) %>`,
		`<%= 10 | %>`,
		`<%= 10 | add %>`,
		`<%= 10 | add($name, 1) %>`,
		`<%= 10 | add($, 2) | add($) %>`,
	} {
		if err := engine.Parse("bad-pipeline", source); err == nil {
			t.Errorf("expected a compile error for %s", source)
		}
	}
}

func TestCompileTagDispatch(t *testing.T) {
	const source = `<%# ignored %><%%<% const prefix = 'a' %><% let marker = "===" %><% var raw = "<b>" %><% if (name === prefix) { %><%- raw %><% } else if (name !== marker) { %><% for (const item of items) { %><%= item %><% } %><% } else { %><%= marker %><% } %>`
	engine := New()
	if err := engine.Parse("dispatch", source); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, want string }{
		{"a", "<%<b>"},
		{"other", "<%&lt;x&gt;"},
		{"===", "<%==="},
	} {
		data := map[string]any{"name": tc.name, "items": []string{"<x>"}}
		got, err := engine.RenderString("dispatch", data)
		if err != nil || got != tc.want {
			t.Fatalf("name %q: got %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
	for _, tag := range []string{"iffy (true) {", "format (x) {", "letter = 1", "} other {"} {
		if err := engine.Parse("bad", "<% "+tag+" %>"); err == nil || !strings.Contains(err.Error(), "unsupported statement") {
			t.Errorf("tag %q: expected unsupported statement, got %v", tag, err)
		}
	}
}

func TestParseFSLinksAfterPartialFailure(t *testing.T) {
	engine := New()
	if err := engine.ParseFS(fstest.MapFS{
		"a-page.html": {Data: []byte(`<% let x = row %><%- include("b-row.html", x) %>`)},
		"b-row.html":  {Data: []byte(`old:<%= Name %>`)},
	}, "*.html"); err != nil {
		t.Fatal(err)
	}
	data := map[string]any{"row": map[string]any{"Name": "EGO"}}
	check := func(want string) {
		t.Helper()
		got, err := engine.RenderString("a-page.html", data)
		if err != nil || got != want {
			t.Fatalf("got %q, %v; want %q", got, err, want)
		}
	}
	check("old:EGO")

	err := engine.ParseFS(fstest.MapFS{
		"b-row.html": {Data: []byte(`new:<%= Name %>`)},
		"z-bad.html": {Data: []byte(`<% if (true) { %>`)},
	}, "*.html")
	if err == nil {
		t.Fatal("expected the last template to fail")
	}
	check("new:EGO")
}

func BenchmarkParseFSLocalIncludes(b *testing.B) {
	files := fstest.MapFS{
		"row.html": {Data: []byte(`<%= Name %>`)},
	}
	for i := 0; i < 128; i++ {
		files[fmt.Sprintf("page-%03d.html", i)] = &fstest.MapFile{
			Data: []byte(`<% let x = row %><%- include("row.html", x) %>`),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := New().ParseFS(files, "*.html"); err != nil {
			b.Fatal(err)
		}
	}
}

func TestBufferedCapacityHint(t *testing.T) {
	engine := New()
	prefix := strings.Repeat("x", 256)
	skipped := strings.Repeat("y", 2*maxBufferHint)
	source := prefix + `<% if (show) { %>` + skipped + `<% } %><%= title %>`
	if err := engine.Parse("page", source); err != nil {
		t.Fatal(err)
	}
	if got := engine.templates["page"].bufferHint; got != len(prefix) {
		t.Fatalf("buffer hint = %d, want %d", got, len(prefix))
	}
	var output strings.Builder
	if err := engine.Render(&output, "page", map[string]any{"show": false}); err == nil || output.Len() != 0 {
		t.Fatalf("failed render = %q, %v", output.String(), err)
	}
	if err := engine.Render(&output, "page", map[string]any{"show": false, "title": "<go>"}); err != nil {
		t.Fatal(err)
	}
	if got, want := output.String(), prefix+"&lt;go&gt;"; got != want {
		t.Fatalf("render = %q, want %q", got, want)
	}
	if err := engine.Parse("large", skipped+`<%= title %>`); err != nil {
		t.Fatal(err)
	}
	if got := engine.templates["large"].bufferHint; got != maxBufferHint {
		t.Fatalf("large buffer hint = %d, want %d", got, maxBufferHint)
	}
}

func BenchmarkCallSpread(b *testing.B) {
	sum := func(values ...int) int { return len(values) }
	count := NativeFunc(func(values []Value) (Value, error) {
		return IntValue(len(values)), nil
	})
	for _, tc := range []struct {
		name   string
		fn     any
		values any
	}{
		{"Go/Assignable", sum, make([]int, 128)},
		{"Go/Converted", sum, make([]int64, 128)},
		{"Native/Large", count, make([]int, 128)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			engine := New(FuncMap{"count": tc.fn})
			if err := engine.Parse("spread", `<%= count(values...) %>`); err != nil {
				b.Fatal(err)
			}
			data := map[string]any{"values": tc.values}
			if got, err := engine.RenderString("spread", data); err != nil || got != "128" {
				b.Fatalf("warmup = %q, %v", got, err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := engine.RenderTo(io.Discard, "spread", data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkBufferedCapacityHint(b *testing.B) {
	engine := New()
	source := strings.Repeat(strings.Repeat("x", 160)+`<%= title %>`, 24)
	if err := engine.Parse("page", source); err != nil {
		b.Fatal(err)
	}
	p := engine.templates["page"]
	hint := p.bufferHint
	data := map[string]any{"title": "Go"}
	for _, tc := range []struct {
		name string
		hint int
	}{{"WithHint", hint}, {"WithoutHint", 0}} {
		b.Run(tc.name, func(b *testing.B) {
			p.bufferHint = tc.hint
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := engine.Render(io.Discard, "page", data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestCallSpread(t *testing.T) {
	count := func(args []Value) (Value, error) {
		return IntValue(len(args)), nil
	}
	engine := New(FuncMap{
		"join": func(sep string, parts ...string) string { return strings.Join(parts, sep) },
		"sum": func(nums ...int) int {
			total := 0
			for _, n := range nums {
				total += n
			}
			return total
		},
		"count":    NativeFunc(count),
		"rawCount": count,
		"pair":     Native(2, count),
		"fixed":    func(x int) int { return x },
	})
	data := map[string]any{
		"parts":     []string{"a", "b"},
		"numbers":   []int64{2, 3},
		"empty":     []string(nil),
		"invalid":   [1]int{1},
		"wrongType": []string{"bad"},
	}
	for _, tc := range []struct{ source, want string }{
		{`<%= join("-", parts...) %>`, "a-b"},
		{`<%= join("-", "start", parts...) %>`, "start-a-b"},
		{`<%= join("-", empty...) %>`, ""},
		{`<%= sum(100, numbers...) %>`, "105"},
		{`<%= sum(1, sum(numbers...), numbers...) %>`, "11"},
		{`<%= count(1, numbers...) %>`, "3"},
		{`<%= count() %>`, "0"},
		{`<%= rawCount(empty...) %>`, "0"},
		{`<%= pair(numbers...) %>`, "2"},
	} {
		if err := engine.Parse("spread", tc.source); err != nil {
			t.Fatalf("%s: %v", tc.source, err)
		}
		got, err := engine.RenderString("spread", data)
		if err != nil || got != tc.want {
			t.Fatalf("%s: got %q, %v; want %q", tc.source, got, err, tc.want)
		}
	}
	for _, source := range []string{
		`<%= sum(...numbers) %>`,
		`<%= sum(numbers..., 1) %>`,
		`<%= fixed(numbers...) %>`,
		`<%= join(parts...) %>`,
		`<% let xs = parts %><%- include("row", xs...) %>`,
	} {
		if err := engine.Parse("spread", source); err == nil {
			t.Errorf("expected parse error for %s", source)
		}
	}
	for _, tc := range []struct{ source, message string }{
		{`<%= count(invalid...) %>`, "must be a slice"},
		{`<%= pair(empty...) %>`, "expected 2 arguments after expansion"},
		{`<%= sum(wrongType...) %>`, "argument 1 after expansion"},
	} {
		if err := engine.Parse("spread", tc.source); err != nil {
			t.Fatalf("%s: %v", tc.source, err)
		}
		_, err := engine.RenderString("spread", data)
		if err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("%s: expected %q, got %v", tc.source, tc.message, err)
		}
	}
}

func TestRender(t *testing.T) {
	e := New(FuncMap{
		"upper": strings.ToUpper,
		"trim":  strings.TrimSpace,
		"money": func(v float64, n int) string { return fmt.Sprintf("%.*f", n, v) },
		"join":  func(parts ...string) string { return strings.Join(parts, ",") },
	})
	files := fstest.MapFS{
		"header.html": {Data: []byte("<h1><%= upper(trim(title)) %></h1>")},
		"index.html":  {Data: []byte(`<%# omitted %><%- include("header.html") %><% let total = price * 2 %><%= money(total, 2) %><% if (users.length > 0 && enabled) { %><% for (const user of users) { %>[<%= loop.index %>:<%= user.Name %>]<% } %><% } else if (enabled) { %>empty<% } else { %>disabled<% } %><%= join('a', "b", 'c') %><%- raw %>`)},
	}
	if err := e.ParseFS(files, "*.html"); err != nil {
		t.Fatal(err)
	}
	type User struct{ Name string }
	got, err := e.RenderString("index.html", map[string]any{"title": " hello ", "price": 2.5, "enabled": true, "users": []User{{"<x>"}, {"B"}}, "raw": "<b>ok</b>"})
	if err != nil {
		t.Fatal(err)
	}
	want := "<h1>HELLO</h1>5.00[0:&lt;x&gt;][1:B]a,b,c<b>ok</b>"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestExpression(t *testing.T) {
	e := New(FuncMap{"add": func(a, b int) int { return a + b }})
	err := e.Parse("x", `<%= add(1, add(2, 3)) %>|<%= 2 + 3 * 4 %>|<%= items[1] %>|<%= obj["key"] %>|<%= false && missing %>|<%= "a%>b" %>|<%= 'hello world' %>|<%%= literal %>`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.RenderString("x", map[string]any{"items": []int{10, 20}, "obj": map[string]string{"key": "yes"}})
	if err != nil {
		t.Fatal(err)
	}
	if got != "6|14|20|yes|false|a%&gt;b|hello world|<%= literal %>" {
		t.Fatal(got)
	}
}

func TestElseAndScope(t *testing.T) {
	e := New()
	if err := e.Parse("x", `<% let x = 1 %><% if (n == 0) { %>a<% } else if (n == 1) { %><% let x = 2 %><%= x %><% } else { %>c<% } %><%= x %>`); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"a1", "21", "c1"} {
		got, err := e.RenderString("x", map[string]any{"n": i})
		if err != nil || got != want {
			t.Fatalf("n=%d: got %q, %v", i, got, err)
		}
	}
}

func TestErrors(t *testing.T) {
	e := New(FuncMap{
		"fail":  func() (string, error) { return "", errors.New("failure") },
		"boom":  func() string { panic("oops") },
		"small": func(i int8) int8 { return i },
	})
	for _, src := range []string{"<%= x", "<% } %>", "<% if (true) { %>", "<%= foo.bar() %>", "<%= x + %>"} {
		if err := e.Parse("x", src); err == nil {
			t.Fatalf("expected parse error: %s", src)
		}
	}
	for _, src := range []string{"<%= missing %>", "<%= 1 / 0 %>", "<%= fail() %>", "<%= boom() %>", "<%= small(128) %>", "<%- include('x') %>", "<%= small(1.2) %>"} {
		if err := e.Parse("x", "prefix"+src); err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		if err := e.Render(&b, "x", nil); err == nil || b.Len() != 0 {
			t.Fatalf("expected buffered render error: %s, %v, %q", src, err, b.String())
		}
	}
}

func TestConcurrency(t *testing.T) {
	e := New()
	if err := e.Parse("x", `<% for (const item of items) { %><%= item %><% } %>`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := e.RenderString("x", map[string]any{"items": []string{"a", "b", "c"}})
			if err != nil || got != "abc" {
				t.Errorf("got %q, %v", got, err)
			}
		}()
	}
	wg.Wait()
}

func TestVMBytecode(t *testing.T) {
	e := New(FuncMap{"upper": strings.ToUpper})
	src := `<% let title = "local" %><% for (const row of rows) { %><% for (const item of row) { %><%- include("part") %><% } %><% } %><%= title %>`
	if err := e.Parse("main", src); err != nil {
		t.Fatal(err)
	}
	if err := e.Parse("part", `<%= upper(title) %>:<%= item %>:<%= loop.index %>;`); err != nil {
		t.Fatal(err)
	}
	want := "LOCAL:a:0;LOCAL:b:1;LOCAL:c:0;local"
	for i := 0; i < 3; i++ {
		got, err := e.RenderString("main", map[string]any{"rows": [][]string{{"a", "b"}, {}, {"c"}}})
		if err != nil || got != want {
			t.Fatalf("got %q / %v; want %q", got, err, want)
		}
	}
	listing, err := e.Disassemble("main")
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"STORE", "FOR", "NEXT", "INCLUDE", "LOCAL"} {
		if !strings.Contains(listing, op) {
			t.Fatalf("missing %s in %s", op, listing)
		}
	}
}

func TestVMCompileTimeFunctionBinding(t *testing.T) {
	e := New(FuncMap{"upper": strings.ToUpper})
	for _, s := range []string{`<%= absent(1) %>`, `<%= upper() %>`, `<%= upper(1,2) %>`} {
		if err := e.Parse("x", s); err == nil {
			t.Fatalf("expected compile error: %s", s)
		}
	}
	if err := e.Parse("x", `<%= true || missing %>|<%= false && missing %>|<%= upper("ok") %>`); err != nil {
		t.Fatal(err)
	}
	got, err := e.RenderString("x", nil)
	if err != nil || got != "true|false|OK" {
		t.Fatalf("got %q / %v", got, err)
	}
}

func TestVMStreaming(t *testing.T) {
	e := New()
	if err := e.Parse("x", `hello <%= absent %>`); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := e.RenderTo(&b, "x", nil); err == nil || b.String() != "hello " {
		t.Fatalf("stream: %q / %v", b.String(), err)
	}
	b.Reset()
	if err := e.Render(&b, "x", nil); err == nil || b.Len() != 0 {
		t.Fatalf("buffered: %q / %v", b.String(), err)
	}
}

func TestVMExplicitInclude(t *testing.T) {
	e := New()
	if err := e.Parse("main", `<% let name = "outer" %><%- include("part", user) %>|<%= name %>`); err != nil {
		t.Fatal(err)
	}
	if err := e.Parse("part", `<%= name %>`); err != nil {
		t.Fatal(err)
	}
	got, err := e.RenderString("main", map[string]any{"user": map[string]string{"name": "inner"}})
	if err != nil || got != "inner|outer" {
		t.Fatalf("got %q / %v", got, err)
	}
}

// Benchmark matrix: every render benchmark verifies byte-identical output first.
// Input data and compiled programs are immutable and shared by parallel workers.
type benchUser struct {
	Name  string
	Score int
}

type benchCase struct {
	name, vm, html, text string
	vmPart, stdPart      string
	data                 map[string]any
}

func benchmarkCases() []benchCase {
	users := make([]benchUser, 100)
	for i := range users {
		users[i] = benchUser{Name: "Hello World", Score: i}
	}
	large := make([]benchUser, 1000)
	for i := range large {
		large[i] = benchUser{Name: "Hello World", Score: i}
	}
	data := map[string]any{
		"title": "Demo page", "unsafe": "<script> & content",
		"users": users, "large": large, "enabled": true,
		"price": 19.99, "digits": 2, "user": users[0],
		"numbers": []int{1000, 2000, 3000, 4000, 5000},
	}
	cases := []benchCase{
		{name: "Static", vm: "<main>static content</main>", html: "<main>static content</main>"},
		{name: "Variable", vm: `<h1><%= title %></h1>`, html: `<h1>{{.title}}</h1>`},
		{name: "Escape", vm: `<p><%= unsafe %></p>`, html: `<p>{{.unsafe}}</p>`, text: `<p>{{html .unsafe}}</p>`},
		{name: "Function", vm: `<%= upper(title) %>`, html: `{{upper .title}}`},
		{name: "MultiArgs", vm: `<%= money(price, digits) %>`, html: `{{money .price .digits}}`},
		{name: "NativeAdd", vm: `<%= add(1000, 2000) %>`, html: `{{add 1000 2000}}`},
		{name: "NativeNested", vm: `<%= add(add(1000, 2000), 3000) %>`, html: `{{add (add 1000 2000) 3000}}`},
		{name: "NestedFunction", vm: `<%= upper(trim(title)) %>`, html: `{{upper (trim .title)}}`},
		{name: "Condition", vm: `<% if (enabled) { %>yes<% } else { %>no<% } %>`, html: `{{if .enabled}}yes{{else}}no{{end}}`},
		{name: "Loop100", vm: `<% for (const u of users) { %><li><%= u.Name %>:<%= u.Score %></li><% } %>`, html: `{{range .users}}<li>{{.Name}}:{{.Score}}</li>{{end}}`},
		{name: "LoopMeta", vm: `<% for (const u of users) { %><%= loop.index %>:<%= u.Name %>;<% } %>`, html: `{{range $i, $u := .users}}{{$i}}:{{$u.Name}};{{end}}`},
		{name: "LoopNoItem", vm: `<% for (const u of users) { %>x<% } %>`, html: `{{range .users}}x{{end}}`},
		{name: "LoopDirect", vm: `<% for (const n of numbers) { %><%= n %>;<% } %>`, html: `{{range .numbers}}{{.}};{{end}}`},
		{name: "Loop1000", vm: `<% for (const u of large) { %><li><%= u.Name %>:<%= u.Score %></li><% } %>`, html: `{{range .large}}<li>{{.Name}}:{{.Score}}</li>{{end}}`},
		{name: "Include", vm: `<%- include("part", user) %>`, html: `{{template "part" .user}}`, vmPart: `<li><%= Name %>:<%= Score %></li>`, stdPart: `<li>{{.Name}}:{{.Score}}</li>`},
		{name: "IncludeStatic", vm: `<%- include("part") %>`, html: `{{template "part" .}}`, vmPart: "<p>static partial</p>", stdPart: "<p>static partial</p>"},
		{name: "IncludeInherited", vm: `<% let label = title %><%- include("part") %>`, html: `{{template "part" .title}}`, vmPart: `<p><%= label %></p>`, stdPart: `<p>{{.}}</p>`},
		{name: "IncludeLoop", vm: `<% for (const u of users) { %><%- include("part", u) %><% } %>`, html: `{{range .users}}{{template "part" .}}{{end}}`, vmPart: `<li><%= Name %>:<%= Score %></li>`, stdPart: `<li>{{.Name}}:{{.Score}}</li>`},
		{name: "IncludeLoop1000", vm: `<% for (const u of large) { %><%- include("part", u) %><% } %>`, html: `{{range .large}}{{template "part" .}}{{end}}`, vmPart: `<li><%= Name %>:<%= Score %></li>`, stdPart: `<li>{{.Name}}:{{.Score}}</li>`},
		{name: "Page", vm: `<h1><%= upper(title) %></h1><% if (enabled) { %><ul><% for (const u of users) { %><li><%= u.Name %>:<%= u.Score %></li><% } %></ul><% } %>`, html: `<h1>{{upper .title}}</h1>{{if .enabled}}<ul>{{range .users}}<li>{{.Name}}:{{.Score}}</li>{{end}}</ul>{{end}}`},
	}
	for i := range cases {
		if cases[i].text == "" {
			cases[i].text = cases[i].html
		}
		cases[i].data = data
	}
	return cases
}

func benchFuncs() map[string]any {
	return map[string]any{
		"upper": strings.ToUpper,
		"trim":  strings.TrimSpace,
		"add":   func(a, b int) int { return a + b },
		"money": func(v float64, n int) string {
			return fmt.Sprintf("%.*f", n, v)
		},
	}
}

type benchRenderer struct {
	stream   func(io.Writer) error
	buffered func(io.Writer) error
}

type benchFactory struct {
	name  string
	build func(benchCase) (benchRenderer, error)
}

// Match the VM Render buffering policy instead of comparing it against
// streaming standard-library Execute. Each output uses a fresh buffer.
func bufferRender(stream func(io.Writer) error) func(io.Writer) error {
	return func(w io.Writer) error {
		var buf strings.Builder
		if err := stream(&buf); err != nil {
			return err
		}
		n, err := io.WriteString(w, buf.String())
		if err == nil && n != buf.Len() {
			return io.ErrShortWrite
		}
		return err
	}
}

func benchFactories() []benchFactory {
	return []benchFactory{
		{name: "EJSVM", build: func(tc benchCase) (benchRenderer, error) {
			e := New(FuncMap(benchFuncs()))
			if err := e.Parse("x", tc.vm); err != nil {
				return benchRenderer{}, err
			}
			if tc.vmPart != "" {
				if err := e.Parse("part", tc.vmPart); err != nil {
					return benchRenderer{}, err
				}
			}
			return benchRenderer{
				stream:   func(w io.Writer) error { return e.RenderTo(w, "x", tc.data) },
				buffered: func(w io.Writer) error { return e.Render(w, "x", tc.data) },
			}, nil
		}},
		{name: "HTMLTemplate", build: func(tc benchCase) (benchRenderer, error) {
			t, err := htmltemplate.New("x").Funcs(htmltemplate.FuncMap(benchFuncs())).Parse(tc.html)
			if err != nil {
				return benchRenderer{}, err
			}
			if tc.stdPart != "" {
				if _, err = t.New("part").Parse(tc.stdPart); err != nil {
					return benchRenderer{}, err
				}
			}
			stream := func(w io.Writer) error { return t.ExecuteTemplate(w, "x", tc.data) }
			return benchRenderer{stream: stream, buffered: bufferRender(stream)}, nil
		}},
		{name: "TextTemplate", build: func(tc benchCase) (benchRenderer, error) {
			t, err := texttemplate.New("x").Funcs(texttemplate.FuncMap(benchFuncs())).Parse(tc.text)
			if err != nil {
				return benchRenderer{}, err
			}
			if tc.stdPart != "" {
				if _, err = t.New("part").Parse(tc.stdPart); err != nil {
					return benchRenderer{}, err
				}
			}
			stream := func(w io.Writer) error { return t.ExecuteTemplate(w, "x", tc.data) }
			return benchRenderer{stream: stream, buffered: bufferRender(stream)}, nil
		}},
	}
}

func benchPrepare(tb testing.TB, tc benchCase, factories []benchFactory) ([]benchRenderer, int64) {
	tb.Helper()
	renderers := make([]benchRenderer, len(factories))
	var want string
	for i, f := range factories {
		r, err := f.build(tc)
		if err != nil {
			tb.Fatalf("%s/%s compile: %v", tc.name, f.name, err)
		}
		var out strings.Builder
		if err := r.stream(&out); err != nil {
			tb.Fatalf("%s/%s render: %v", tc.name, f.name, err)
		}
		if i == 0 {
			want = out.String()
		} else if out.String() != want {
			tb.Fatalf("%s/%s: stream differs from VM: got %q, want %q", tc.name, f.name, out.String(), want)
		}
		out.Reset()
		if err := r.buffered(&out); err != nil || out.String() != want {
			tb.Fatalf("%s/%s: buffered output differs: %v; got %q, want %q", tc.name, f.name, err, out.String(), want)
		}
		renderers[i] = r
	}
	return renderers, int64(len(want))
}

// Also run parity checks with ordinary go test, not just benchmarking.
func TestStandardTemplateParity(t *testing.T) {
	factories := benchFactories()
	for _, tc := range benchmarkCases() {
		t.Run(tc.name, func(t *testing.T) {
			benchPrepare(t, tc, factories)
		})
	}
}

// Hot render: Parse and the first Execute (HTML context analysis) are excluded.
func BenchmarkTemplates(b *testing.B) {
	factories := benchFactories()
	for _, tc := range benchmarkCases() {
		b.Run(tc.name, func(b *testing.B) {
			renderers, size := benchPrepare(b, tc, factories)
			for i, f := range factories {
				r := renderers[i]
				b.Run("Stream/"+f.name, func(b *testing.B) {
					b.SetBytes(size)
					b.ReportAllocs()
					b.ResetTimer()
					for j := 0; j < b.N; j++ {
						if err := r.stream(io.Discard); err != nil {
							b.Fatal(err)
						}
					}
				})
				b.Run("Buffered/"+f.name, func(b *testing.B) {
					b.SetBytes(size)
					b.ReportAllocs()
					b.ResetTimer()
					for j := 0; j < b.N; j++ {
						if err := r.buffered(io.Discard); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}

// Parse compares creation, function registration and Parse. ColdRender
// additionally executes once because html/template defers context analysis.
func BenchmarkTemplatesCompile(b *testing.B) {
	factories := benchFactories()
	for _, tc := range benchmarkCases() {
		if tc.name != "Page" && tc.name != "Include" && tc.name != "MultiArgs" {
			continue
		}
		b.Run(tc.name, func(b *testing.B) {
			benchPrepare(b, tc, factories)
			for _, f := range factories {
				b.Run("Parse/"+f.name, func(b *testing.B) {
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						if _, err := f.build(tc); err != nil {
							b.Fatal(err)
						}
					}
				})
				b.Run("ColdRender/"+f.name, func(b *testing.B) {
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						r, err := f.build(tc)
						if err != nil {
							b.Fatal(err)
						}
						if err := r.stream(io.Discard); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}

// Shared precompiled template, independent rendering calls and read-only data.
// io.Discard is safe to share. -cpu controls the number of parallel workers.
func BenchmarkTemplatesParallel(b *testing.B) {
	factories := benchFactories()
	for _, tc := range benchmarkCases() {
		if tc.name != "Page" && tc.name != "Loop100" && tc.name != "Function" {
			continue
		}
		b.Run(tc.name, func(b *testing.B) {
			renderers, size := benchPrepare(b, tc, factories)
			for i, f := range factories {
				r := renderers[i]
				b.Run("Stream/"+f.name, func(b *testing.B) {
					b.ReportAllocs()
					b.SetBytes(size)
					b.ResetTimer()
					b.RunParallel(func(pb *testing.PB) {
						for pb.Next() {
							if err := r.stream(io.Discard); err != nil {
								b.Error(err)
								return
							}
						}
					})
				})
				b.Run("Buffered/"+f.name, func(b *testing.B) {
					b.ReportAllocs()
					b.SetBytes(size)
					b.ResetTimer()
					b.RunParallel(func(pb *testing.PB) {
						for pb.Next() {
							if err := r.buffered(io.Discard); err != nil {
								b.Error(err)
								return
							}
						}
					})
				})
			}
		})
	}
}

// Static rendering must not acquire a VM or construct a render context.
// The input, io.Discard and compiled program are established before measuring.
func TestStaticZeroAllocation(t *testing.T) {
	e := New()
	if err := e.Parse("static", "hello<%# omitted %><%%= test %>"); err != nil {
		t.Fatal(err)
	}
	p := e.templates["static"]
	if !p.static || p.staticText != "hello<%= test %>" {
		t.Fatalf("incorrect static program: %+v", p)
	}
	data := map[string]any{"unused": "value"}
	for _, mode := range []string{"Stream", "Buffered", "String"} {
		t.Run(mode, func(t *testing.T) {
			var err error
			var got string
			n := testing.AllocsPerRun(1000, func() {
				switch mode {
				case "Stream":
					err = e.RenderTo(io.Discard, "static", data)
				case "Buffered":
					err = e.Render(io.Discard, "static", data)
				case "String":
					got, err = e.RenderString("static", data)
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			if mode == "String" && got != p.staticText {
				t.Fatal(got)
			}
			if n != 0 {
				t.Fatalf("expected zero allocations with io.Discard, got %.2f", n)
			}
		})
	}
	if err := e.Parse("empty", "<%# comment only %>"); err != nil {
		t.Fatal(err)
	}
	if got, err := e.RenderString("empty", nil); err != nil || got != "" {
		t.Fatalf("empty: %q, %v", got, err)
	}
}

type shortWriter struct{}

func (shortWriter) Write(b []byte) (int, error) {
	if len(b) > 0 {
		return len(b) - 1, nil
	}
	return 0, nil
}

func TestStaticAndLoopWriterErrors(t *testing.T) {
	e := New()
	if err := e.Parse("s", "hello"); err != nil {
		t.Fatal(err)
	}
	if err := e.RenderTo(shortWriter{}, "s", nil); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("static: %v", err)
	}
	if err := e.Parse("n", `<% for (const x of xs) { %><%= x %><% } %>`); err != nil {
		t.Fatal(err)
	}
	if err := e.RenderTo(shortWriter{}, "n", map[string]any{"xs": []int{1234}}); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("loop: %v", err)
	}
}

func TestLoopSlotsAndFusedOutput(t *testing.T) {
	e := New()
	if err := e.Parse("x", `<% for (const u of users) { %><%= u.Name %>:<%= u.Score %>;<% } %>`); err != nil {
		t.Fatal(err)
	}
	p := e.templates["x"]
	var fields int
	for _, ins := range p.code {
		switch ins.op {
		case opFor, opNext:
			if ins.b < 0 || ins.c != -1 || !ins.lazy {
				t.Fatalf("expected lazy item, no loop metadata: %+v", ins)
			}
		case opWriteMember:
			fields++
		}
	}
	if fields != 2 {
		t.Fatalf("expected two fused member writes, got %d", fields)
	}
	data := map[string]any{"users": []benchUser{{"<A>", -1000}, {"B", 9000}}}
	got, err := e.RenderString("x", data)
	if err != nil || got != "&lt;A&gt;:-1000;B:9000;" {
		t.Fatalf("got %q, %v", got, err)
	}

	if err := e.Parse("meta", `<% for (const u of users) { %><%= loop.index %>/<%= loop.length %>:<%= loop.first %>:<%= loop.last %>;<% } %>`); err != nil {
		t.Fatal(err)
	}
	for _, ins := range e.templates["meta"].code {
		if ins.op == opFor && (ins.b != -1 || ins.c < 0) {
			t.Fatalf("expected only metadata slot: %+v", ins)
		}
	}
	got, err = e.RenderString("meta", data)
	if err != nil || got != "0/2:true:false;1/2:false:true;" {
		t.Fatalf("metadata got %q, %v", got, err)
	}

	if err := e.Parse("unused", `<% for (const u of users) { %>x<% } %>`); err != nil {
		t.Fatal(err)
	}
	for _, ins := range e.templates["unused"].code {
		if ins.op == opFor && (ins.b != -1 || ins.c != -1) {
			t.Fatalf("expected no item or metadata slot: %+v", ins)
		}
	}
	if got, err := e.RenderString("unused", data); err != nil || got != "xx" {
		t.Fatalf("unused: %q, %v", got, err)
	}
}

func TestLoopSnapshotWithFunction(t *testing.T) {
	users := []benchUser{{"before", 1234}}
	e := New(FuncMap{"mutate": func() string { users[0].Name = "after"; return "" }})
	if err := e.Parse("x", `<% for (const u of users) { %><%= mutate() %><%= u.Name %><% } %>`); err != nil {
		t.Fatal(err)
	}
	got, err := e.RenderString("x", map[string]any{"users": users})
	if err != nil || got != "before" {
		t.Fatalf("snapshot: %q, %v", got, err)
	}
}

type specialString string

func (s specialString) String() string { return "<custom:" + string(s) + ">" }

func TestFusedOutputRetainsStringerAndPointers(t *testing.T) {
	type row struct {
		Text specialString
		Num  int64
	}
	rows := []*row{{Text: "x", Num: 9223372036854775807}}
	e := New()
	if err := e.Parse("x", `<% for (const r of rows) { %><%= r.Text %>|<%- r.Text %>|<%= r.Num %><% } %>`); err != nil {
		t.Fatal(err)
	}
	got, err := e.RenderString("x", map[string]any{"rows": rows})
	want := "&lt;custom:x&gt;|<custom:x>|9223372036854775807"
	if err != nil || got != want {
		t.Fatalf("got %q / %v, want %q", got, err, want)
	}
}

func TestNestedLoopMetadataAndLet(t *testing.T) {
	e := New()
	if err := e.Parse("x", `<% for (const row of rows) { %><% let outer = loop %><% for (const x of row) { %><%= outer.index %>:<%= loop.index %>:<%= x %>;<% } %><% } %>`); err != nil {
		t.Fatal(err)
	}
	got, err := e.RenderString("x", map[string]any{"rows": [][]int{{10, 20}, {}, {30}}})
	want := "0:0:10;0:1:20;2:0:30;"
	if err != nil || got != want {
		t.Fatalf("got %q / %v, want %q", got, err, want)
	}
}

// Allocation growth should be bounded by VM setup, not by each primitive field.
// Use a warmed synchronous renderer and a broad threshold to tolerate pool GC.
func TestLoopAllocationGrowth(t *testing.T) {
	e := New()
	if err := e.Parse("x", `<% for (const u of users) { %><%= u.Name %>:<%= u.Score %>;<% } %>`); err != nil {
		t.Fatal(err)
	}
	small := map[string]any{"users": make([]benchUser, 10)}
	large := map[string]any{"users": make([]benchUser, 1000)}
	for i := range large["users"].([]benchUser) {
		large["users"].([]benchUser)[i] = benchUser{Name: "Alice", Score: i + 1000}
	}
	measure := func(data map[string]any) float64 {
		var err error
		n := testing.AllocsPerRun(20, func() { err = e.RenderTo(io.Discard, "x", data) })
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	a, b := measure(small), measure(large)
	t.Logf("10 rows: %.2f allocs; 1000 rows: %.2f allocs", a, b)
	if b-a > 10 {
		t.Fatalf("allocations grow with iteration count: %.2f -> %.2f", a, b)
	}
}

// Plain, escaped and reflected data output, branches and simple loops should
// not allocate once the VM and field cache have warmed up. All input values
// are constructed before measurement and io.Discard is allocation free.
func TestDynamicZeroAllocation(t *testing.T) {
	type fields struct {
		Name string
		Age  int
	}
	root := &fields{Name: "<Alice>", Age: 1234}
	data := map[string]any{"name": "Alice", "unsafe": "<>&\"'中文", "enabled": true,
		"user": root, "users": []benchUser{{Name: "A", Score: 1234}, {Name: "B", Score: 5678}}}
	e := New()
	cases := []struct {
		name, src string
		data      any
	}{
		{"Variable", `<h1><%= name %></h1>`, data},
		{"Escape", `<%= unsafe %>`, data},
		{"Condition", `<% if (enabled) { %>yes<% } else { %>no<% } %>`, data},
		{"StructRoot", `<%= Name %>:<%= Age %>`, root},
		{"StructMember", `<%= user.Name %>:<%= user.Age %>`, data},
		{"Loop", `<% for (const user of users) { %><%= loop.index %>:<%= user.Name %>:<%= user.Score %>;<% } %>`, data},
	}
	for _, tc := range cases {
		if err := e.Parse(tc.name, tc.src); err != nil {
			t.Fatal(err)
		}
		t.Run(tc.name, func(t *testing.T) {
			if err := e.RenderTo(io.Discard, tc.name, tc.data); err != nil {
				t.Fatal(err)
			}
			var err error
			n := testing.AllocsPerRun(100, func() { err = e.RenderTo(io.Discard, tc.name, tc.data) })
			if err != nil {
				t.Fatal(err)
			}
			if n != 0 {
				t.Fatalf("expected 0 allocs/op, got %.2f", n)
			}
		})
	}
}

func TestStreamingEscapeParity(t *testing.T) {
	e := New()
	if err := e.Parse("x", `<%= s %>|<%- s %>`); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"", "plain", "&'<>\"", "a&b<c>d\"e'f", "中文&emoji🙂", string([]byte{0xff, '&', 0x00, '>', 0xfe})} {
		got, err := e.RenderString("x", map[string]any{"s": s})
		want := htmlstd.EscapeString(s) + "|" + s
		if err != nil || got != want {
			t.Fatalf("got %q, %v; want %q", got, err, want)
		}
	}
}

func TestIncludeWriteModes(t *testing.T) {
	e := New(FuncMap{"upper": strings.ToUpper})
	for name, src := range map[string]string{
		"part":       `<b><%= title %></b>`,
		"raw":        `<%- (include("part")) %>`,
		"escaped":    `<%= include("part") %>`,
		"expression": `<% let text = include("part") %><%- upper(text) %>`,
		"concat":     `<%- include("part") + "!" %>`,
		"dynamic":    `<%- include(partName) %>`,
	} {
		if err := e.Parse(name, src); err != nil {
			t.Fatal(err)
		}
	}
	data := map[string]any{"title": "<A>", "partName": "part"}
	wants := map[string]string{
		"raw":        "<b>&lt;A&gt;</b>",
		"escaped":    htmlstd.EscapeString("<b>&lt;A&gt;</b>"),
		"expression": "<B>&LT;A&GT;</B>",
		"concat":     "<b>&lt;A&gt;</b>!",
		"dynamic":    "<b>&lt;A&gt;</b>",
	}
	for name, want := range wants {
		got, err := e.RenderString(name, data)
		if err != nil || got != want {
			t.Fatalf("%s: got %q, %v; want %q", name, got, err, want)
		}
		direct := false
		for _, ins := range e.templates[name].code {
			if ins.op == opIncludeWrite {
				direct = true
			}
		}
		if direct != (name == "raw" || name == "dynamic") {
			t.Fatalf("%s: include opcode incorrect", name)
		}
	}
}

func TestIncludeInheritedScopes(t *testing.T) {
	e := New()
	for name, src := range map[string]string{
		"main":     `<% let title = "outer" %><%- include("child") %>|<%= title %>`,
		"child":    `<%= title %>:<%= root %><% let title = "inner" %>|<%- include("leaf") %>`,
		"leaf":     `<%= title %>:<%= root %>`,
		"isolated": `<%- include("child", obj) %>`,
		"nilScope": `<%- include("leaf", null) %>`,
	} {
		if err := e.Parse(name, src); err != nil {
			t.Fatal(err)
		}
	}
	data := map[string]any{"root": "R", "obj": map[string]any{"root": "I", "title": "explicit"}}
	got, err := e.RenderString("main", data)
	if err != nil || got != "outer:R|inner:R|outer" {
		t.Fatalf("inherited: %q / %v", got, err)
	}
	got, err = e.RenderString("isolated", data)
	if err != nil || got != "explicit:I|inner:I" {
		t.Fatalf("isolated: %q / %v", got, err)
	}
	if _, err = e.RenderString("nilScope", data); err == nil {
		t.Fatal("explicit nil must not inherit root")
	}
	// Rendering a different root after an error must not see previous state.
	got, err = e.RenderString("main", map[string]any{"root": "new"})
	if err != nil || got != "outer:new|inner:new|outer" {
		t.Fatalf("reused: %q / %v", got, err)
	}
}

func TestIncludeWriteErrorsAndDepth(t *testing.T) {
	e := New()
	for name, src := range map[string]string{
		"main":      `parent:<%- include("part") %>`,
		"part":      `child:<%= missing %>`,
		"recursive": `<%- include("recursive") %>`,
		"static":    `<%- include("simple") %>`,
		"simple":    `abc`,
	} {
		if err := e.Parse(name, src); err != nil {
			t.Fatal(err)
		}
	}
	var b bytes.Buffer
	if err := e.RenderTo(&b, "main", nil); err == nil || b.String() != "parent:child:" {
		t.Fatalf("stream prefix: %q, %v", b.String(), err)
	}
	b.Reset()
	if err := e.Render(&b, "main", nil); err == nil || b.Len() != 0 {
		t.Fatalf("buffered prefix: %q, %v", b.String(), err)
	}
	if got, err := e.RenderString("main", nil); err == nil || got != "" {
		t.Fatalf("string: %q, %v", got, err)
	}
	if err := e.RenderTo(io.Discard, "recursive", nil); err == nil || !strings.Contains(err.Error(), "maximum include depth") {
		t.Fatalf("depth: %v", err)
	}
	if err := e.RenderTo(shortWriter{}, "static", nil); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("writer: %v", err)
	}
}

func TestIncludeWriteZeroAllocation(t *testing.T) {
	e := New()
	for name, src := range map[string]string{
		"part":       `<b><%= name %></b>`,
		"staticPart": `<p>static</p>`,
		"static":     `<%- include("staticPart") %>`,
		"explicit":   `<%- include("part", user) %>`,
		"inherited":  `<%- include("part") %>`,
		"local":      `<% let name = "local" %><%- include("part") %>`,
		"nested":     `<%- include("inherited") %>`,
	} {
		if err := e.Parse(name, src); err != nil {
			t.Fatal(err)
		}
	}
	data := map[string]any{"name": "Alice", "user": map[string]any{"name": "Bob"}}
	for _, name := range []string{"static", "explicit", "inherited", "local", "nested"} {
		t.Run(name, func(t *testing.T) {
			if err := e.RenderTo(io.Discard, name, data); err != nil {
				t.Fatal(err)
			}
			var err error
			n := testing.AllocsPerRun(100, func() { err = e.RenderTo(io.Discard, name, data) })
			if err != nil {
				t.Fatal(err)
			}
			if n != 0 {
				t.Fatalf("expected zero allocations, got %.2f", n)
			}
		})
	}
}

func TestConcurrentDirectIncludes(t *testing.T) {
	e := New()
	if err := e.Parse("main", `<% let label = name %><%- include("child") %>`); err != nil {
		t.Fatal(err)
	}
	if err := e.Parse("child", `<%= label %>:<%- include("leaf") %>`); err != nil {
		t.Fatal(err)
	}
	if err := e.Parse("leaf", `<%= name %>`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		name := fmt.Sprintf("user-%d", i)
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				got, err := e.RenderString("main", map[string]any{"name": name})
				if err != nil || got != name+":"+name {
					t.Errorf("got %q / %v", got, err)
					return
				}
			}
		}(name)
	}
	wg.Wait()
}

// Both the parent loop and the child renderer must stay on the borrowed path.
func TestLocalIncludeZeroAllocation(t *testing.T) {
	e := New()
	if err := e.Parse("main", `<% for (const u of users) { %><%- include("row", u) %><% } %>`); err != nil {
		t.Fatal(err)
	}
	if err := e.Parse("row", `<li><%= Name %>:<%= Score %></li>`); err != nil {
		t.Fatal(err)
	}
	code, err := e.Disassemble("main")
	if err != nil || !strings.Contains(code, "INCLUDE_LOCAL_WRITE") || !strings.Contains(code, "borrow=true") || strings.Count(code, "lazy=true") != 2 {
		t.Fatalf("expected borrowed bytecode: %s / %v", code, err)
	}
	for _, n := range []int{1, 100, 1000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			users := make([]benchUser, n)
			var want strings.Builder
			for i := range users {
				users[i] = benchUser{Name: "<A>", Score: i}
				fmt.Fprintf(&want, "<li>&lt;A&gt;:%d</li>", i)
			}
			data := map[string]any{"users": users}
			got, err := e.RenderString("main", data)
			if err != nil || got != want.String() {
				t.Fatalf("output mismatch (length %d): %v", len(got), err)
			}
			if err := e.RenderTo(io.Discard, "main", data); err != nil {
				t.Fatal(err)
			}
			allocs := testing.AllocsPerRun(100, func() { err = e.RenderTo(io.Discard, "main", data) })
			if err != nil {
				t.Fatal(err)
			}
			if allocs != 0 {
				t.Fatalf("expected zero warm streaming allocations, got %.2f", allocs)
			}
		})
	}
}

func TestLocalIncludeReparse(t *testing.T) {
	users := []benchUser{{Name: "before", Score: 7}}
	data := map[string]any{"users": users}
	e := New(FuncMap{"mutate": func() string { users[0].Name = "after"; return "" }})
	if err := e.Parse("main", `<% for (const u of users) { %><%- include("row", (u)) %>|<%= u.Name %><% } %>`); err != nil {
		t.Fatal(err)
	}
	check := func(lazy bool) {
		t.Helper()
		p := e.templates["main"]
		if len(p.localIncludes) != 1 {
			t.Fatal("missing local include plan")
		}
		for _, ins := range p.code {
			if (ins.op == opFor || ins.op == opNext) && ins.lazy != lazy {
				t.Fatalf("loop lazy=%t, want %t", ins.lazy, lazy)
			}
		}
	}
	check(false)
	if err := e.RenderTo(io.Discard, "main", data); err == nil || !strings.Contains(err.Error(), "unknown template") {
		t.Fatalf("missing target: %v", err)
	}
	if err := e.Parse("row", `<%= Name %>`); err != nil {
		t.Fatal(err)
	}
	check(true)
	if err := e.Parse("row", `<%- mutate() %><%= Name %>`); err != nil {
		t.Fatal(err)
	}
	check(false)
	got, err := e.RenderString("main", data)
	if err != nil || got != "before|before" || users[0].Name != "after" {
		t.Fatalf("snapshot: %q / %v / %+v", got, err, users)
	}
	if err := e.Parse("row", `<%= Name %>`); err != nil {
		t.Fatal(err)
	}
	check(true)
	got, err = e.RenderString("main", data)
	if err != nil || got != "after|after" {
		t.Fatalf("relinked: %q / %v", got, err)
	}
}

func TestLocalIncludeTransitive(t *testing.T) {
	e := New(FuncMap{"helper": func() string { return "" }})
	for _, tpl := range []struct{ name, src string }{
		{"main", `<% for (const u of users) { %><%- include("row", u) %><% } %>`},
		{"row", `<% let v = Name %><%- include("leaf", v) %>`},
		{"leaf", `<%= length %>`},
	} {
		if err := e.Parse(tpl.name, tpl.src); err != nil {
			t.Fatal(err)
		}
	}
	p := e.templates["main"]
	if !p.borrowSafe || !p.localIncludes[0].target.borrowSafe {
		t.Fatal("transitive safe targets not linked")
	}
	data := map[string]any{"users": []benchUser{{Name: "abc"}}}
	got, err := e.RenderString("main", data)
	if err != nil || got != "3" {
		t.Fatalf("transitive: %q / %v", got, err)
	}
	if err := e.Parse("leaf", `<%- helper() %><%= length %>`); err != nil {
		t.Fatal(err)
	}
	if p.borrowSafe || p.localIncludes[0].target.borrowSafe {
		t.Fatal("unsafe dependency was not propagated")
	}
	for _, ins := range p.code {
		if (ins.op == opFor || ins.op == opNext) && ins.lazy {
			t.Fatal("unsafe loop still borrowing")
		}
	}
	if err := e.Parse("leaf", `<% let v = length %><%- include("leaf", v) %>`); err != nil {
		t.Fatal(err)
	}
	if e.templates["leaf"].borrowSafe {
		t.Fatal("cycle marked safe")
	}
	if err := e.Parse("recursive", `<% let v = obj %><%- include("recursive", v) %>`); err != nil {
		t.Fatal(err)
	}
	obj := map[string]any{}
	obj["obj"] = obj
	if err := e.RenderTo(io.Discard, "recursive", obj); err == nil || !strings.Contains(err.Error(), "maximum include depth") {
		t.Fatalf("recursive include: %v", err)
	}
}

func TestLocalIncludeModes(t *testing.T) {
	type row struct {
		Name  string
		Child benchUser
	}
	e := New()
	for name, src := range map[string]string{
		"literal":  `<% for (const u of users) { %><%- (include("row", (u))) %><% } %>`,
		"dynamic":  `<% for (const u of users) { %><%- include(part, u) %><% } %>`,
		"computed": `<% for (const u of users) { %><%- include("row", u.Child) %><% } %>`,
		"escaped":  `<% for (const u of users) { %><%= include("row", u) %><% } %>`,
		"local":    `<% let u = user %><%- include("row", u) %>`,
		"row":      `<b><%= Name %></b>`,
		"bad":      `<% for (const u of users) { %>parent:<%- include("badrow", u) %><% } %>`,
		"badrow":   `child:<%= root %>`,
	} {
		if err := e.Parse(name, src); err != nil {
			t.Fatal(err)
		}
	}
	user := row{Name: "<A>", Child: benchUser{Name: "B"}}
	data := map[string]any{"users": []row{user}, "user": user, "part": "row", "root": "not inherited"}
	for name, want := range map[string]string{
		"literal": "<b>&lt;A&gt;</b>", "dynamic": "<b>&lt;A&gt;</b>", "computed": "<b>B</b>",
		"escaped": htmlstd.EscapeString("<b>&lt;A&gt;</b>"), "local": "<b>&lt;A&gt;</b>",
	} {
		got, err := e.RenderString(name, data)
		if err != nil || got != want {
			t.Fatalf("%s: %q / %v", name, got, err)
		}
		if specialized := len(e.templates[name].localIncludes) > 0; specialized != (name == "literal" || name == "local") {
			t.Fatalf("%s: specialization=%t", name, specialized)
		}
	}
	var b bytes.Buffer
	if err := e.RenderTo(&b, "bad", data); err == nil || b.String() != "parent:child:" {
		t.Fatalf("stream: %q / %v", b.String(), err)
	}
	b.Reset()
	if err := e.Render(&b, "bad", data); err == nil || b.Len() != 0 {
		t.Fatalf("buffered: %q / %v", b.String(), err)
	}
	if err := e.RenderTo(shortWriter{}, "literal", data); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("writer: %v", err)
	}
}

func TestLocalIncludeRootTypes(t *testing.T) {
	e := New()
	if err := e.Parse("main", `<% for (const u of users) { %><%- include("row", u) %><% } %>`); err != nil {
		t.Fatal(err)
	}
	if err := e.Parse("row", `<%= Name %>:<%= Score + 1 %>;`); err != nil {
		t.Fatal(err)
	}
	u := benchUser{Name: "A", Score: 1}
	for _, input := range []any{
		[]benchUser{u}, []*benchUser{&u}, []any{u}, []map[string]any{{"Name": "A", "Score": 1}},
	} {
		got, err := e.RenderString("main", map[string]any{"users": input})
		if err != nil || got != "A:2;" {
			t.Fatalf("%T: %q / %v", input, got, err)
		}
	}
	if err := e.RenderTo(io.Discard, "main", map[string]any{"users": []*benchUser{nil}}); err == nil {
		t.Fatal("nil row should report missing member")
	}
}

func TestLocalIncludeConcurrent(t *testing.T) {
	e := New()
	if err := e.Parse("main", `<% for (const u of users) { %><%- include("row", u) %><% } %>`); err != nil {
		t.Fatal(err)
	}
	if err := e.Parse("row", `<%= Name %>:<%= Score %>;`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := fmt.Sprint("user", i)
			data := map[string]any{"users": []benchUser{{Name: name, Score: i}}}
			want := fmt.Sprintf("%s:%d;", name, i)
			for j := 0; j < 50; j++ {
				got, err := e.RenderString("main", data)
				if err != nil || got != want {
					t.Errorf("got %q / %v; want %q", got, err, want)
					return
				}
			}
		}(i)
	}
	wg.Wait()
}

// A suspended frame must survive locals arena expansion, nested calls, loops,
// and a string-producing include while the caller still has operands pending.
func TestSharedVMCallFrames(t *testing.T) {
	e := New(FuncMap{"combine": Native2(func(a, b string) string { return a + b })})
	var child strings.Builder
	for i := 0; i < 96; i++ {
		fmt.Fprintf(&child, "<%% let v%d = %d %%>", i, i)
	}
	child.WriteString(`<%= label %>:<%= loop.index %>:<%= u.Name %>:<%- include("leaf") %>:<%= v95 %>`)
	for _, tpl := range []struct{ name, src string }{
		{"main", `<% let label = "outer" %><% for (const u of users) { %><%= combine("[", include("child")) %>];<%= label %>;<%= u.Score %>|<% } %>`},
		{"child", child.String()},
		{"leaf", `<% let label = "inner" %><%= label %>/<%= v95 %>/<%= u.Name %>`},
	} {
		if err := e.Parse(tpl.name, tpl.src); err != nil {
			t.Fatal(err)
		}
	}
	data := map[string]any{"users": []benchUser{{Name: "A", Score: 1}, {Name: "B", Score: 2}}}
	want := "[outer:0:A:inner/95/A:95];outer;1|[outer:1:B:inner/95/B:95];outer;2|"
	for i := 0; i < 3; i++ {
		got, err := e.RenderString("main", data)
		if err != nil || got != want {
			t.Fatalf("got %q / %v; want %q", got, err, want)
		}
	}
	// Directly exercise the shared machine and verify no frame retains data.
	m := &machine{}
	if err := m.run(e, io.Discard, "main", e.templates["main"], globals{data: data}, 0); err != nil {
		t.Fatal(err)
	}
	if len(m.stack) != 0 || len(m.locals) != 0 || len(m.iters) != 0 {
		t.Fatal("shared arena not unwound")
	}
	for _, f := range m.frames {
		if f.scope.data != nil || f.scope.parent != nil || f.scope.owner != nil || f.scope.dataRef.IsValid() {
			t.Fatal("scope retained")
		}
	}
	if err := m.run(e, shortWriter{}, "main", e.templates["main"], globals{data: data}, 0); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("writer error: %v", err)
	}
	if len(m.stack) != 0 || len(m.locals) != 0 || len(m.iters) != 0 {
		t.Fatal("shared arena not unwound after error")
	}
	if err := m.run(e, io.Discard, "main", e.templates["main"], globals{data: data}, 0); err != nil {
		t.Fatal(err)
	}
}

func TestSpecializedFieldPolymorphic(t *testing.T) {
	type first struct {
		Name  string
		Score int
	}
	type second struct {
		Score int64
		Pad   string
		Name  specialString
	}
	type embedded struct {
		Name  string
		Score int
	}
	type third struct{ *embedded }
	e := New()
	if err := e.Parse("x", `<% for (const u of users) { %><%= u.Name %>:<%= u.Score %>;<% } %>`); err != nil {
		t.Fatal(err)
	}
	data := []struct {
		rows any
		want string
	}{
		{[]first{{"A", 1234}}, "A:1234;"},
		{[]second{{9000, "pad", "B"}}, "&lt;custom:B&gt;:9000;"},
		{[]third{{&embedded{"C", 456}}}, "C:456;"},
		{[]map[string]any{{"Name": "D", "Score": 5}}, "D:5;"},
	}
	for i := 0; i < 3; i++ {
		for _, tc := range data {
			got, err := e.RenderString("x", map[string]any{"users": tc.rows})
			if err != nil || got != tc.want {
				t.Fatalf("%T: %q / %v", tc.rows, got, err)
			}
		}
	}
	for _, fp := range e.templates["x"].fields {
		if fp.name == "Name" || fp.name == "Score" {
			if spec := fp.mono.Load(); spec == nil || !spec.found || spec.typ.Name() != "first" {
				t.Fatalf("unexpected specialization for %s: %+v", fp.name, spec)
			}
		}
	}
	if err := e.RenderTo(io.Discard, "x", map[string]any{"users": []third{{nil}}}); err == nil {
		t.Fatal("nil embedded field must error")
	}
	// Polymorphic concurrent rendering exercises atomic publication and fallback.
	var wg sync.WaitGroup
	for _, tc := range data {
		wg.Add(1)
		go func(rows any, want string) {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				got, err := e.RenderString("x", map[string]any{"users": rows})
				if err != nil || got != want {
					t.Errorf("concurrent %T: %q / %v", rows, got, err)
					return
				}
			}
		}(tc.rows, tc.want)
	}
	wg.Wait()
}
func TestSuperInstructions(t *testing.T) {
	e := New(FuncMap{"add": Native2(func(a, b int) int { return a + b })})
	for name, src := range map[string]string{
		"main": `<% if (enabled) { %><% for (const u of users) { %><%- include("row", u) %><% } %><% } %>`,
		"row":  `<% let v = Score %><% if (v) { %><%= add(v, 1) %>;<% } %>`,
	} {
		if err := e.Parse(name, src); err != nil {
			t.Fatal(err)
		}
	}
	for name, ops := range map[string][]string{
		"main": {"JFALSE_GLOBAL", "FOR_INCLUDE_LOCAL_WRITE"},
		"row":  {"JFALSE_LOCAL", "CALL_NATIVE_WRITE"},
	} {
		listing, err := e.Disassemble(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, op := range ops {
			if !strings.Contains(listing, op) {
				t.Fatalf("missing %s: %s", op, listing)
			}
		}
	}
	data := map[string]any{"enabled": true, "users": []benchUser{{Score: 5}, {Score: 0}, {Score: 6}}}
	got, err := e.RenderString("main", data)
	if err != nil || got != "6;7;" {
		t.Fatalf("got %q / %v", got, err)
	}
	data["enabled"] = false
	if got, err = e.RenderString("main", data); err != nil || got != "" {
		t.Fatalf("false: %q / %v", got, err)
	}
}
func TestNativeAdapters(t *testing.T) {
	boom := errors.New("native failure")
	e := New(FuncMap{
		"zero": Native0(func() int { return 1000 }),
		"add":  Native2(func(a, b int) int { return a + b }),
		"mul":  Native3(func(a, b, c int64) int64 { return a * b * c }),
		"id":   Native1(func(x uint64) uint64 { return x }),
		"text": Native1(strings.TrimSpace),
		"checked": Native1E(func(a int) (int, error) {
			if a < 0 {
				return 0, boom
			}
			return a, nil
		}),
		"panicFn": Native0(func() string { panic("boom") }),
		"nativeRaw": Native(1, func(args []Value) (Value, error) {
			n, ok := args[0].Int64()
			if !ok {
				return Value{}, boom
			}
			return Int64Value(n + 1), nil
		}),
		"variadic": func(args ...string) string { return strings.Join(args, "-") },
		"named":    Native1(func(v specialString) specialString { return v }),
		"optional": Native1(func(p *int) bool { return p == nil }),
	})
	for name, src := range map[string]string{
		"main":  `<%= add(zero(), 700) %>|<%= mul(10, 20, 30) %>|<%= id(big) %>|<%= text(" x ") %>|<%= checked(3) %>|<%= nativeRaw(11) %>|<%= variadic("a","b") %>|<%= named("N") %>|<%= optional(null) %>`,
		"error": `<%= checked(-1) %>`, "panic": `<%= panicFn() %>`, "type": `<%= id(-1) %>`,
		"overflow": `<%= add(big, 1) %>`,
	} {
		if err := e.Parse(name, src); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.RenderString("main", map[string]any{"big": uint64(18446744073709551615)})
	want := "1700|6000|18446744073709551615|x|3|12|a-b|&lt;custom:N&gt;|true"
	if err != nil || got != want {
		t.Fatalf("got %q / %v; want %q", got, err, want)
	}
	if err = e.RenderTo(io.Discard, "error", nil); !errors.Is(err, boom) {
		t.Fatalf("native error: %v", err)
	}
	if err = e.RenderTo(io.Discard, "panic", nil); err == nil || !strings.Contains(err.Error(), "panic") {
		t.Fatalf("native panic: %v", err)
	}
	for _, name := range []string{"type", "overflow"} {
		if err = e.RenderTo(io.Discard, name, map[string]any{"big": uint64(18446744073709551615)}); err == nil {
			t.Fatalf("expected conversion error: %s", name)
		}
	}
	if err = e.Parse("wrong", `<%= add(1) %>`); err == nil {
		t.Fatal("native arity not validated")
	}
	listing, err := e.Disassemble("main")
	if err != nil || !strings.Contains(listing, "CALL_NATIVE_WRITE") || !strings.Contains(listing, "CALL_NATIVE ") {
		t.Fatalf("native bytecode: %s / %v", listing, err)
	}
}
func TestNativeZeroAllocation(t *testing.T) {
	e := New(FuncMap{
		"add":   Native2(func(a, b int) int { return a + b }),
		"mul":   Native2(func(a, b int) int { return a * b }),
		"trim":  Native1(strings.TrimSpace),
		"plain": func(a, b int) int { return a + b },
	})
	data := map[string]any{"x": 1000, "y": 2000, "name": " Alice ", "user": benchUser{Score: 1234}}
	for name, src := range map[string]string{
		"native":     `<%= add(x, y) %>`,
		"nested":     `<%= mul(add(x, y), 10) %>`,
		"string":     `<%= trim(name) %>`,
		"auto":       `<%= plain(x, y) %>`,
		"arithmetic": `<%= add(x + y, 10) %>`,
		"field":      `<%= add(user.Score, 10) %>`,
	} {
		if err := e.Parse(name, src); err != nil {
			t.Fatal(err)
		}
		t.Run(name, func(t *testing.T) {
			var err error
			if err = e.RenderTo(io.Discard, name, data); err != nil {
				t.Fatal(err)
			}
			n := testing.AllocsPerRun(100, func() { err = e.RenderTo(io.Discard, name, data) })
			if err != nil {
				t.Fatal(err)
			}
			if n != 0 {
				t.Fatalf("expected warm primitive native call to allocate zero, got %.2f", n)
			}
		})
	}
}

// Comparison isolates adapter overhead using the same helper implementation.
func BenchmarkNativeFunctions(b *testing.B) {
	type namedInt int
	helper := func(a, b namedInt) namedInt { return a + b }
	// Use an uncommon signature intentionally so the plain case uses reflect.Call.
	for _, tc := range []struct {
		name string
		fn   any
	}{
		{"Reflect", helper},
		{"NativeGeneric", Native2(helper)},
		{"NativePrimitive", Native2(func(a, b int) int { return a + b })},
		{"AutoPrimitive", func(a, b int) int { return a + b }},
	} {
		b.Run(tc.name, func(b *testing.B) {
			e := New(FuncMap{"add": tc.fn})
			if err := e.Parse("x", `<%= add(a,b) %>`); err != nil {
				b.Fatal(err)
			}
			data := map[string]any{"a": 1234, "b": 5678}
			if got, err := e.RenderString("x", data); err != nil || got != "6912" {
				b.Fatalf("got %q / %v", got, err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := e.RenderTo(io.Discard, "x", data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
