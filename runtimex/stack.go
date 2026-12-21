package runtimex

import (
	"bytes"
	"os"
	"runtime"
	"strconv"
	"sync"
)

var (
	dunno, centerDot, dot, slash = []byte("???"), []byte("·"), []byte("."), []byte("/")
	cache                        sync.Map // PC -> Frame
	sourceCache                  sync.Map // File -> Source Lines
)

// caller 获取当前调用栈的所有 PC。
// 保留 caller 这一层，使原有 Stack(skip) 的栈层级语义不变。
func caller(pcs []uintptr) int {
	return runtime.Callers(1, pcs)
}

// Stack returns a formatted stack trace, skipping skip frames.
func Stack(skip int) string {
	if skip < 0 {
		skip = 0
	}

	// 优先使用栈上数组，避免常规情况下分配 PC 数组。
	var small [64]uintptr

	n := caller(small[:])
	pcs := small[:n]

	// 调用栈超过缓冲区时扩容。
	if n == len(small) {
		size := len(small) * 2
		pcsBuf := make([]uintptr, size)

		for {
			n = caller(pcsBuf)

			if n < len(pcsBuf) {
				pcs = pcsBuf[:n]
				break
			}

			pcsBuf = make([]uintptr, len(pcsBuf)*2)
		}
	}

	if skip >= len(pcs) {
		return ""
	}

	buf := new(bytes.Buffer)
	buf.Grow(len(pcs) * 96)

	var lines [][]byte
	var lastFile string

	for _, rawPC := range pcs[skip:] {
		frame := frameForPC(rawPC)

		if frame.PC == 0 {
			break
		}

		pc := frame.PC
		file := frame.File
		line := frame.Line

		writeHeader(buf, file, line, pc)

		if file != lastFile {
			data, err := loadSource(file)
			if err != nil {
				continue
			}

			lines = data
			lastFile = file
		}

		buf.WriteByte('\t')
		buf.Write(function(pc))
		buf.WriteString(": ")
		buf.Write(source(lines, line))
		buf.WriteByte('\n')
	}

	return buf.String()
}

// frameForPC 获取 PC 对应的 Frame。
func frameForPC(pc uintptr) runtime.Frame {
	if item, ok := cache.Load(pc); ok {
		return item.(runtime.Frame)
	}

	tmprpc := [1]uintptr{pc}
	frame, _ := runtime.CallersFrames(tmprpc[:]).Next()

	actual, _ := cache.LoadOrStore(pc, frame)
	return actual.(runtime.Frame)
}

// loadSource 获取源文件内容，缓存成功读取的文件。
func loadSource(file string) ([][]byte, error) {
	if item, ok := sourceCache.Load(file); ok {
		return item.([][]byte), nil
	}

	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}

	lines := bytes.Split(data, []byte{'\n'})

	actual, _ := sourceCache.LoadOrStore(file, lines)
	return actual.([][]byte), nil
}

// writeHeader 输出文件位置。
func writeHeader(buf *bytes.Buffer, file string, line int, pc uintptr) {
	buf.WriteString(file)
	buf.WriteByte(':')

	var tmp [32]byte

	buf.Write(strconv.AppendInt(tmp[:0], int64(line), 10))
	buf.WriteString(" (0x")
	buf.Write(strconv.AppendUint(tmp[:0], uint64(pc), 16))
	buf.WriteString(")\n")
}

// source returns a space-trimmed slice of the n'th line.
func source(lines [][]byte, n int) []byte {
	n--

	if n < 0 || n >= len(lines) {
		return dunno
	}

	return bytes.TrimSpace(lines[n])
}

// function returns the formatted function name.
func function(pc uintptr) []byte {
	fn := runtime.FuncForPC(pc)
	if fn == nil {
		return dunno
	}

	name := []byte(fn.Name())

	if lastSlash := bytes.LastIndex(name, slash); lastSlash >= 0 {
		name = name[lastSlash+1:]
	}

	if period := bytes.Index(name, dot); period >= 0 {
		name = name[period+1:]
	}

	return bytes.ReplaceAll(name, centerDot, dot)
}
