package validate

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
	"testing"
)

func TestRegexp(t *testing.T) {
	type aaa struct {
		A string `validate:"min=2"`
	}
	type Params struct {
		// Name  string `validate:"regexp=[0-9]{1%2C10};用户名非法"`
		// Age   uint8
		// Phone string `validate:"min=0"`
		Data []*aaa `validate:""`
	}
	validate.Register("regexp", func(value any, argument string) error {
		v, ok := value.(string)
		if !ok {
			return errors.New("only string type use regexp")
		}
		reg := regexp.MustCompile(strings.ReplaceAll(argument, "%2C", ","))
		if !reg.MatchString(v) {
			return errors.New("正则匹配失败")
		}
		return nil
	})
	fmt.Println(validate.Validate(&Params{Data: []*aaa{{"111"}, {}}}))
}

func TestValidate(t *testing.T) {
	type request struct {
		Name string `validate:"required,min=2,max=4"`
		Age  uint64 `validate:"gte=18,lt=100"`
		Role string `validate:"oneof=admin user"`
		Note string `validate:"omitempty,min=3"`
	}
	valid := request{Name: "中文", Age: 18, Role: "admin"}
	if err := Validate(valid); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		value       request
		field, rule string
	}{
		{request{Age: 18, Role: "admin"}, "Name", "required"}, {request{Name: "a", Age: 18, Role: "admin"}, "Name", "min"},
		{request{Name: "abcde", Age: 18, Role: "admin"}, "Name", "max"}, {request{Name: "ok", Age: 17, Role: "admin"}, "Age", "gte"},
		{request{Name: "ok", Age: 100, Role: "admin"}, "Age", "lt"}, {request{Name: "ok", Age: 18, Role: "other"}, "Role", "oneof"},
		{request{Name: "ok", Age: 18, Role: "admin", Note: "ab"}, "Note", "min"},
	} {
		err := Validate(test.value)
		var field *FieldError
		if !errors.As(err, &field) || field.Field != test.field || field.Rule != test.rule {
			t.Fatalf("%+v: %v", test, err)
		}
	}
	if Validate(nil) == nil || Validate((*request)(nil)) == nil || Validate(4) == nil {
		t.Fatal("expected invalid input")
	}
}

func TestNumericPrecisionAndErrors(t *testing.T) {
	type exact struct {
		N uint64 `validate:"gt=9007199254740992,lte=18446744073709551615"`
	}
	if err := Validate(exact{9007199254740993}); err != nil {
		t.Fatal(err)
	}
	if Validate(exact{9007199254740992}) == nil {
		t.Fatal("precision lost")
	}
	if err := Validate(exact{math.MaxUint64}); err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{struct {
		X int `validate:"gt=bad"`
	}{1}, struct {
		X string `validate:"gt=1"`
	}{"a"}, struct {
		X int `validate:"unknown"`
	}{1}, struct {
		X int `validate:"gt"`
	}{1}, struct {
		x int `validate:"required"`
	}{}} {
		if Validate(value) == nil {
			t.Fatalf("accepted %#v", value)
		}
	}
}

func TestCustomRulesAndMessages(t *testing.T) {
	bad := errors.New("not even")
	v := New()
	if err := v.Register("even", func(value any, _ string) error {
		if value.(int)%2 != 0 {
			return bad
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if v.Register("even", func(any, string) error { return nil }) == nil || v.Register("required", func(any, string) error { return nil }) == nil {
		t.Fatal("expected registration error")
	}
	type input struct {
		N int `validate:"even;number must be even"`
	}
	if err := v.Validate(input{2}); err != nil {
		t.Fatal(err)
	}
	err := v.Validate(input{3})
	if !errors.Is(err, bad) || err.Error() != "number must be even" {
		t.Fatal(err)
	}
	var field *FieldError
	if !errors.As(err, &field) || field.Field != "N" || field.Rule != "even" {
		t.Fatal(err)
	}
	type custom struct {
		Name string `validate:"required;name is required"`
	}
	if err := Validate(custom{}); err == nil || err.Error() != "name is required" {
		t.Fatal(err)
	}
}

func TestConcurrentValidate(t *testing.T) {
	v := New()
	if err := v.Register("valid", func(any, string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if err := v.Validate(struct {
					N int `validate:"gte=1,valid"`
				}{2}); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestCachedRulesUseValidatorRegistry(t *testing.T) {
	type input struct {
		N int `validate:"custom"`
	}
	first, second := New(), New()
	if err := first.Register("custom", func(any, string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := first.Validate(input{1}); err != nil {
		t.Fatal(err)
	}
	if err := second.Validate(input{1}); err == nil {
		t.Fatal("cached custom rule leaked to another validator")
	}
	bad := errors.New("rejected")
	if err := second.Register("custom", func(any, string) error { return bad }); err != nil {
		t.Fatal(err)
	}
	if err := second.Validate(input{1}); !errors.Is(err, bad) {
		t.Fatal(err)
	}
	if err := first.Validate(input{1}); err != nil {
		t.Fatal(err)
	}
}

func TestCachedValidationErrorOrder(t *testing.T) {
	type input struct {
		First  int `validate:"required"`
		hidden int `validate:"required"`
	}
	for i := 0; i < 2; i++ {
		var field *FieldError
		if err := Validate(input{}); !errors.As(err, &field) || field.Field != "First" {
			t.Fatal(err)
		}
		if err := Validate(input{First: 1}); err == nil || err.Error() != "validate: field hidden is unexported" {
			t.Fatal(err)
		}
	}
}
