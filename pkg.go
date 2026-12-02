package pkg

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

func IsOK[T any](ok bool, a, b T) T {
	if ok {
		return a
	}
	return b
}

func Isok[T any](ok bool, a, b func() T) T {
	if ok {
		return a()
	}
	return b()
}

// NoCmp is an uncomparable struct. Embed this inside another struct to make it uncomparable.
//
//	type Foo struct {
//	  NoCmp
//	  // ...
//	}
//
// This DOES NOT:
//
//   - Disallow shallow copies of structs
//   - Disallow comparison of pointers to uncomparable structs
type NoCmp [0]func()

type NoCopy struct{} //nolint:unused

func (*NoCopy) Lock()   {} //nolint:unused
func (*NoCopy) Unlock() {} //nolint:unused
