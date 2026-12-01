package pkg

import "cmp"

func Must[T any](t T, e error) T {
	if e != nil {
		panic(e)
	}
	return t
}

func Default[T comparable](ts ...T) T {
	return cmp.Or(ts...)
}
