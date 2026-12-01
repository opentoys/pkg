package slicex

func At[T any](lst []T, idx int) (v T) {
	var length = len(lst)
	if length == 0 {
		return
	}
	if idx < 0 {
		idx += length
	}
	if idx < 0 || idx >= length {
		return
	}
	return lst[idx]
}
