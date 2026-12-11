package injects

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

type testDependency struct{ Value int }
type testInterface interface{ testMethod() }
type testImplementation struct{}

func (*testImplementation) testMethod() {}

type otherImplementation struct{}

func (*otherImplementation) testMethod() {}

type testInline struct {
	Dependency *testDependency `inject:""`
}

type missingNamed struct {
	Dep *testDependency `inject:"missing"`
}
type wrongNamed struct {
	Dep *testDependency `inject:"named"`
}
type unexportedDep struct {
	dep *testDependency `inject:""`
}
type inlinePointer struct {
	Dep *testDependency `inject:"inline"`
}
type missingInline struct {
	Dep testInline `inject:""`
}
type nonPrivateMap struct {
	M map[string]int `inject:""`
}
type unsupportedField struct {
	N int `inject:""`
}
type interfaceConsumer struct {
	Service testInterface `inject:""`
}
type privateInterface struct {
	Service testInterface `inject:"private"`
}

type testConsumer struct {
	Shared      *testDependency `inject:""`
	SharedAgain *testDependency `inject:""`
	Private     *testDependency `inject:"private"`
	Named       *testDependency `inject:"named"`
	Service     testInterface   `inject:""`
	Inline      testInline      `inject:"inline"`
	Map         map[string]int  `inject:"private"`
	Existing    *testDependency `inject:""`
}

func TestGraphPopulation(t *testing.T) {
	existing := &testDependency{Value: 99}
	shared := &testDependency{Value: 1}
	named := &testDependency{Value: 2}
	implementation := &testImplementation{}
	consumer := &testConsumer{Existing: existing}
	root := &Object{Value: consumer}
	var g Graph
	if err := g.Provide(root, &Object{Value: shared}, &Object{Value: named, Name: "named"}, &Object{Value: implementation}); err != nil {
		t.Fatal(err)
	}
	if err := g.Populate(); err != nil {
		t.Fatal(err)
	}
	if consumer.Shared != shared || consumer.SharedAgain != shared || consumer.Inline.Dependency != shared || consumer.Named != named || consumer.Service != implementation || consumer.Existing != existing {
		t.Fatalf("unexpected injection: %+v", consumer)
	}
	if consumer.Private == nil || consumer.Private == shared || consumer.Private == named || consumer.Map == nil {
		t.Fatalf("private dependencies not initialized: %+v", consumer)
	}
	consumer.Map["ok"] = 1
	if root.Fields["Shared"].Value != shared || root.Fields["Named"].Value != named || root.Fields["Service"].Value != implementation {
		t.Fatalf("dependency metadata: %v", root.Fields)
	}
	if len(g.Objects()) != 6 {
		t.Fatalf("object count=%d", len(g.Objects()))
	}
}

func TestGraphErrors(t *testing.T) {
	tests := []struct {
		name    string
		objects []*Object
		want    string
	}{
		{"duplicate type", []*Object{{Value: &testDependency{}}, {Value: &testDependency{}}}, "two unnamed"},
		{"duplicate name", []*Object{{Value: 1, Name: "x"}, {Value: 2, Name: "x"}}, "two instances named"},
		{"unnamed scalar", []*Object{{Value: 1}}, "pointer to a struct"},
		{"provided fields", []*Object{{Value: &testDependency{}, Fields: map[string]*Object{}}}, "fields were specified"},
		{"missing named", []*Object{{Value: &missingNamed{}}}, "did not find object named"},
		{"wrong named type", []*Object{{Value: &wrongNamed{}}, {Value: 1, Name: "named"}}, "not assignable"},
		{"unexported field", []*Object{{Value: &unexportedDep{}}}, "unexported field"},
		{"inline nonstruct", []*Object{{Value: &inlinePointer{}}}, "inline requested"},
		{"missing inline", []*Object{{Value: &missingInline{}}}, "requires an explicit"},
		{"map not private", []*Object{{Value: &nonPrivateMap{}}}, "must be named or private"},
		{"unsupported field", []*Object{{Value: &unsupportedField{}}}, "unsupported field"},
		{"missing interface", []*Object{{Value: &interfaceConsumer{}}}, "no assignable value"},
		{"private interface", []*Object{{Value: &privateInterface{}}}, "private inject tag"},
		{"ambiguous interface", []*Object{{Value: &interfaceConsumer{}}, {Value: &testImplementation{}}, {Value: &otherImplementation{}}}, "two assignable values"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var g Graph
			err := g.Provide(tc.objects...)
			if err == nil {
				err = g.Populate()
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error=%v, want %q", err, tc.want)
			}
		})
	}
}

func TestExtract(t *testing.T) {
	for _, tc := range []struct {
		tag     string
		found   bool
		value   string
		invalid bool
	}{
		{`json:"name" inject:"service"`, true, "service", false}, {`inject:""`, true, "", false}, {`json:"name"`, false, "", false}, {`inject:"a\"b"`, true, `a"b`, false}, {`inject:bad`, false, "", true}, {`inject:"unterminated`, false, "", true},
	} {
		found, value, err := Extract("inject", tc.tag)
		if found != tc.found || value != tc.value || (err != nil) != tc.invalid {
			t.Errorf("Extract(%q)=(%v,%q,%v)", tc.tag, found, value, err)
		}
	}
}

type orderedService struct {
	id    int
	order *[]int
	err   error
}

func (s *orderedService) Register() error { *s.order = append(*s.order, s.id); return s.err }
func TestGlobalActionAndFind(t *testing.T) {
	var order []int
	c := NewInjects()
	c.Register(&orderedService{id: 2, order: &order}, &Config{Name: "service.two", Step: AfterServer})
	c.Register(&orderedService{id: 1, order: &order}, &Config{Name: "service.one", Step: AfterConfig})
	c.Register(&testDependency{}, &Config{Name: "other"})
	if got := c.FindObjects("service."); len(got) != 2 {
		t.Fatalf("matched %d services", len(got))
	}
	if err := c.Action(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(order, []int{1, 2}) {
		t.Fatalf("order=%v", order)
	}
	failure := errors.New("registration failed")
	c = NewInjects()
	c.Register(&orderedService{order: &order, err: failure})
	if err := c.Action(); !errors.Is(err, failure) {
		t.Fatalf("error=%v", err)
	}
}
