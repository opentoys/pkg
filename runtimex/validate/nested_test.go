package validate

import (
	"errors"
	"sync"
	"testing"
)

type nestedItem struct {
	Name string `validate:"required"`
}
type nestedCustom struct{ Value string }

func (n *nestedCustom) Validator() error {
	if n.Value == "bad" {
		return &FieldError{Field: "Value", Rule: "custom"}
	}
	return nil
}
func TestNestedValidation(t *testing.T) {
	type input struct {
		Item     nestedItem
		Ptr      *nestedItem
		Users    []nestedItem `validate:"min=1"`
		Other    []*nestedItem
		Ignored  nestedItem `validate:"-"`
		Optional nestedItem `validate:"omitempty"`
	}
	valid := input{Item: nestedItem{"ok"}, Users: []nestedItem{{"ok"}}, Other: []*nestedItem{nil, {"ok"}}}
	if err := Validate(valid); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name        string
		update      func(*input)
		field, rule string
	}{
		{"struct", func(v *input) { v.Item.Name = "" }, "Item.Name", "required"},
		{"pointer", func(v *input) { v.Ptr = &nestedItem{} }, "Ptr.Name", "required"},
		{"slice", func(v *input) { v.Users = []nestedItem{{"ok"}, {}} }, "Users[1].Name", "required"},
		{"slice pointer", func(v *input) { v.Other = []*nestedItem{nil, {}} }, "Other[1].Name", "required"},
		{"container rule", func(v *input) { v.Users = nil }, "Users", "min"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := valid
			tc.update(&v)
			var field *FieldError
			err := Validate(v)
			if !errors.As(err, &field) || field.Field != tc.field || field.Rule != tc.rule {
				t.Fatalf("error=%v", err)
			}
		})
	}
}
func TestNestedCollectionsAndCycles(t *testing.T) {
	var field *FieldError
	if err := Validate([]nestedItem{{"ok"}, {}}); !errors.As(err, &field) || field.Field != "[1].Name" {
		t.Fatalf("root slice: %v", err)
	}
	if err := Validate([1][]nestedItem{{{}}}); !errors.As(err, &field) || field.Field != "[0][0].Name" {
		t.Fatalf("nested array: %v", err)
	}
	type node struct {
		Name     string `validate:"required"`
		Next     *node
		Children []any
	}
	n := &node{Name: "ok"}
	n.Next = n
	n.Children = []any{n}
	if err := Validate(n); err != nil {
		t.Fatal(err)
	}
	n.Children = append(n.Children, &node{})
	if err := Validate(n); !errors.As(err, &field) || field.Field != "Children[1].Name" {
		t.Fatalf("cycle: %v", err)
	}
}
func TestNestedCustomValidator(t *testing.T) {
	var field *FieldError
	obj := struct{ Child nestedCustom }{Child: nestedCustom{Value: "bad"}}
	if err := Validate(&obj); !errors.As(err, &field) || field.Field != "Child.Value" {
		t.Fatalf("error=%v", err)
	}
}
func TestNestedCustomRule(t *testing.T) {
	failure := errors.New("custom failure")
	v := New()
	if err := v.Register("reject", func(any, string) error { return failure }); err != nil {
		t.Fatal(err)
	}
	input := struct {
		Items []struct {
			Value int `validate:"reject;custom message"`
		}
	}{Items: []struct {
		Value int `validate:"reject;custom message"`
	}{{1}}}
	err := v.Validate(input)
	var field *FieldError
	if !errors.Is(err, failure) || !errors.As(err, &field) || field.Field != "Items[0].Value" || err.Error() != "custom message" {
		t.Fatalf("error=%v", err)
	}
}

type nestedValidatorError struct{ err error }

func (n nestedValidatorError) Validator() error { return n.err }

type nestedValidatorPointer struct{ name string }

func (n *nestedValidatorPointer) Validator() error {
	if n.name == "bad" {
		return errors.New("rejected")
	}
	return nil
}

func TestNestedInterfacesAndPointers(t *testing.T) {
	type input struct{ Value any }
	var nilItem *nestedItem
	for _, value := range []any{nil, nilItem, []any{nil, nilItem}, []int{1, 2}} {
		if err := Validate(input{Value: value}); err != nil {
			t.Errorf("value %T: %v", value, err)
		}
	}
	item := &nestedItem{}
	pointer := &item
	for _, tc := range []struct {
		value any
		path  string
	}{{nestedItem{}, "Value.Name"}, {pointer, "Value.Name"}, {[]any{nestedItem{"ok"}, &nestedItem{}}, "Value[1].Name"}, {[][]*nestedItem{{nil, {}}}, "Value[0][1].Name"}} {
		var field *FieldError
		err := Validate(input{Value: tc.value})
		if !errors.As(err, &field) || field.Field != tc.path {
			t.Errorf("value %T: %v, want %s", tc.value, err, tc.path)
		}
	}
}

func TestNestedOmitEmptyAndSkipped(t *testing.T) {
	type item struct {
		Required string `validate:"required"`
		Other    string
	}
	type input struct {
		Optional    item   `validate:"omitempty"`
		Ignored     []item `validate:"-"`
		OptionalPtr *item  `validate:"omitempty"`
		hidden      item
	}
	v := input{Ignored: []item{{}}}
	if err := Validate(v); err != nil {
		t.Fatal(err)
	}
	v.Optional.Other = "nonzero"
	var field *FieldError
	if err := Validate(v); !errors.As(err, &field) || field.Field != "Optional.Required" {
		t.Fatalf("nonzero struct: %v", err)
	}
	v.Optional = item{}
	v.OptionalPtr = &item{}
	if err := Validate(v); !errors.As(err, &field) || field.Field != "OptionalPtr.Required" {
		t.Fatalf("non-nil pointer: %v", err)
	}
	type unsupported struct {
		Nested struct {
			hidden string `validate:"required"`
		}
	}
	if err := Validate(unsupported{}); err == nil || err.Error() != "validate: field Nested.hidden is unexported" {
		t.Fatalf("unexported: %v", err)
	}
}

func TestNestedValidatorErrors(t *testing.T) {
	sentinel := errors.New("validation failed")
	value := struct{ Children []nestedValidatorError }{Children: []nestedValidatorError{{err: sentinel}}}
	if err := Validate(value); !errors.Is(err, sentinel) || err.Error() != "validate: Children[0]: validation failed" {
		t.Fatalf("error=%v", err)
	}
	fieldErr := &FieldError{Field: "", Rule: "custom", Err: sentinel}
	value.Children[0].err = fieldErr
	var got *FieldError
	err := Validate(value)
	if !errors.As(err, &got) || got.Field != "Children[0]" || !errors.Is(err, sentinel) || fieldErr.Field != "" {
		t.Fatalf("error=%v field=%+v original=%+v", err, got, fieldErr)
	}
	obj := struct{ V nestedValidatorPointer }{V: nestedValidatorPointer{name: "bad"}}
	if err := Validate(&obj); err == nil || err.Error() != "validate: V: rejected" {
		t.Fatalf("pointer receiver: %v", err)
	}
}

func TestNestedSharedValuesAndRecursiveSlices(t *testing.T) {
	shared := &nestedItem{Name: "ok"}
	root := struct{ Items []*nestedItem }{Items: []*nestedItem{shared, shared}}
	if err := Validate(root); err != nil {
		t.Fatal(err)
	}
	var cyclic []any
	cyclic = make([]any, 1)
	cyclic[0] = cyclic
	if err := Validate(cyclic); err != nil {
		t.Fatalf("cyclic slice: %v", err)
	}
	cyclic = append(cyclic, nestedItem{})
	var field *FieldError
	if err := Validate(cyclic); !errors.As(err, &field) || field.Field != "[1].Name" {
		t.Fatalf("cyclic slice error: %v", err)
	}
}

func TestNestedValidationConcurrent(t *testing.T) {
	v := New()
	failure := errors.New("rejected")
	if err := v.Register("reject", func(any, string) error { return failure }); err != nil {
		t.Fatal(err)
	}
	type child struct {
		Value int `validate:"reject"`
	}
	value := struct{ Children []*child }{Children: []*child{{Value: 1}}}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				var field *FieldError
				err := v.Validate(value)
				if !errors.Is(err, failure) || !errors.As(err, &field) || field.Field != "Children[0].Value" {
					t.Errorf("unexpected error: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
}
