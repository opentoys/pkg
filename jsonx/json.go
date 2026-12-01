package jsonx

import "encoding/json"

var Marshal = func(v any) ([]byte, error) {
	return json.Marshal(v)
}

var Unmarshal = func(data []byte, v any) error {
	return json.Unmarshal(data, v)
}

func Copy(src, dst interface{}) (e error) {
	bt, e := Marshal(src)
	if e != nil {
		return
	}
	return Unmarshal(bt, dst)
}

func Stringify(v any) string {
	buf, _ := Marshal(v)
	return string(buf)
}
