package pkg

import "cmp"

type H map[string]any

func Must[T any](t T, e error) T {
	if e != nil {
		panic(e)
	}
	return t
}

func Silent[T any](t T, e error) T {
	return t
}

func Default[T comparable](ts ...T) T {
	return cmp.Or(ts...)
}
