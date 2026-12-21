package runtimex

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"unsafe"
)

// BytesToString 将 []byte 零拷贝转为 string
func BytesToString(b []byte) string {
	return unsafe.String(unsafe.SliceData(b), len(b))
}

// StringToBytes 将 string 零拷贝转为 []byte
func StringToBytes(s string) []byte {
	return unsafe.Slice(unsafe.StringData(s), len(s))
}

// Readline processes each line until EOF or f returns false. To continue reading
// after f returns false, pass a *bufio.Reader and continue using that reader.
func Readline(r io.Reader, f func(string) bool) (e error) {
	reader, ok := r.(*bufio.Reader)
	if !ok {
		reader = bufio.NewReader(r)
	}
	for {
		var line string
		line, e = reader.ReadString('\n')
		// 注意：即使返回 io.EOF，最后一行如果没换行符，line 依然有内容，所以先处理再判断退出
		if len(line) > 0 {
			if strings.HasSuffix(line, "\n") {
				line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			}
			ok := f(line) // 如果返回 false 就终止读取
			if !ok {
				if errors.Is(e, io.EOF) {
					e = nil
				}
				break
			}
		}
		if e != nil {
			if errors.Is(e, io.EOF) {
				e = nil
				break
			}
			break
		}
	}
	return
}
