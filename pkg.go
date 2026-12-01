package pkg

func Must[T any](t T, e error) T {
	if e != nil {
		panic(e)
	}
	return t
}

func Default[T comparable](ts ...T) T {
	var zero T
	for _, v := range ts {
		if v != zero {
			return v
		}
	}
	return zero
}
