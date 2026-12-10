package runtimex

import (
	"bufio"
	"errors"
	"io"
	"strings"
)

func Readline(r io.Reader, f func(string) bool) (e error) {
	reader := bufio.NewReader(r)
	for {
		var line string
		line, e = reader.ReadString('\n')
		// 注意：即使返回 io.EOF，最后一行如果没换行符，line 依然有内容，所以先处理再判断退出
		if len(line) > 0 {
			ok := f(strings.TrimRight(line, "\r\n")) // 如果返回 false 就终止读取
			if !ok {
				break
			}
		}
		if e != nil {
			if errors.Is(e, io.EOF) {
				break
			}
			break
		}
	}
	return
}
