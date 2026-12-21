package webx

import (
	"fmt"
	"io"
	"net/http"
	"reflect"
	"sort"
	"strings"
)

// PrintRoutes writes the patterns registered on mux, one per line. Call it only
// after registration has finished. Prefix-created subrouters are expanded recursively.
// It depends on the private net/http routing tree used by Go 1.22 and later.
func PrintRoutes(w io.Writer, mux *http.ServeMux) error {
	if w == nil || mux == nil {
		return fmt.Errorf("webx: writer and mux are required")
	}
	root := reflect.ValueOf(mux).Elem().FieldByName("tree")
	if !root.IsValid() {
		return fmt.Errorf("webx: unsupported ServeMux routing tree")
	}
	var patterns []string
	var walk func(reflect.Value, string) error
	walk = func(node reflect.Value, prefix string) error {
		if node.Kind() == reflect.Pointer {
			if node.IsNil() {
				return nil
			}
			node = node.Elem()
		}
		if node.Kind() != reflect.Struct {
			return fmt.Errorf("webx: unsupported routing node")
		}
		pattern := node.FieldByName("pattern")
		if !pattern.IsValid() || pattern.Kind() != reflect.Pointer {
			return fmt.Errorf("webx: unsupported route pattern")
		}
		if !pattern.IsNil() {
			name := pattern.Elem().FieldByName("str")
			if !name.IsValid() || name.Kind() != reflect.String {
				return fmt.Errorf("webx: unsupported route pattern")
			}
			handler := node.FieldByName("handler")
			if !handler.IsValid() || handler.Kind() != reflect.Interface {
				return fmt.Errorf("webx: unsupported route handler")
			}
			if !handler.IsNil() && handler.Elem().Type() == reflect.TypeOf((*prefixHandler)(nil)) {
				mounted := handler.Elem().Elem()
				child := mounted.FieldByName("mux").Elem().FieldByName("tree")
				return walk(child, prefix+mounted.FieldByName("prefix").String())
			}
			route := name.String()
			i := strings.IndexByte(route, '/')
			if i < 0 {
				return fmt.Errorf("webx: invalid route pattern %q", route)
			}
			patterns = append(patterns, route[:i]+prefix+route[i:])
		}
		children := node.FieldByName("children")
		if !children.IsValid() {
			return fmt.Errorf("webx: unsupported route children")
		}
		if children.Kind() == reflect.Struct {
			slice, mapping := children.FieldByName("s"), children.FieldByName("m")
			if !slice.IsValid() || slice.Kind() != reflect.Slice || !mapping.IsValid() || mapping.Kind() != reflect.Map {
				return fmt.Errorf("webx: unsupported route mapping")
			}
			for i := 0; i < slice.Len(); i++ {
				if err := walk(slice.Index(i).FieldByName("value"), prefix); err != nil {
					return err
				}
			}
			children = mapping
		}
		if children.Kind() != reflect.Map {
			return fmt.Errorf("webx: unsupported route children")
		}
		iter := children.MapRange()
		for iter.Next() {
			if err := walk(iter.Value(), prefix); err != nil {
				return err
			}
		}
		for _, name := range []string{"multiChild", "emptyChild"} {
			child := node.FieldByName(name)
			if child.IsValid() {
				if err := walk(child, prefix); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(root, ""); err != nil {
		return err
	}
	sort.Strings(patterns)
	for _, pattern := range patterns {
		if _, err := fmt.Fprintln(w, pattern); err != nil {
			return err
		}
	}
	return nil
}
