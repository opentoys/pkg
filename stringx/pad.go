package stringx

// PadLeft 从左填充字符串到指定字节长度（不是字符长度）。
// pad 不能为空，否则 panic。
func PadLeft(s, pad string, n int) string {
	srr := []rune(s)
	need := n - len(srr)
	if need <= 0 || pad == "" {
		return s
	}
	bs := make([]rune, n)
	copyPad(bs, []rune(pad), need)
	copy(bs[need:], srr)
	return string(bs)
}

// PadRight 从右填充字符串到指定字节长度（不是字符长度）。
// pad 不能为空，否则 panic。
func PadRight(s, pad string, n int) string {
	srr := []rune(s)
	need := n - len(srr)
	if need <= 0 || pad == "" {
		return s
	}
	bs := make([]rune, n)
	copy(bs, srr)
	copyPad(bs[len(srr):], []rune(pad), need)
	return string(bs)
}

// copyPad 将 pad 重复填充到 bs 的前 need 个字节。
// 调用者必须保证 len(bs) >= need 且 pad 非空。
func copyPad(bs []rune, pad []rune, need int) {
	if need <= 0 {
		return
	}
	padLen := len(pad)
	if padLen == 1 {
		// 单字节快速路径
		for i := 0; i < need; i++ {
			bs[i] = pad[0]
		}
		return
	}

	// 小 need 直接填充，避免倍增循环
	if need < padLen*4 {
		for i := 0; i < need; i += padLen {
			copy(bs[i:need], pad)
		}
		return
	}

	// 倍增算法（高效处理大 need）
	n := copy(bs[:need], pad)
	for n < need {
		copy(bs[n:need], bs[:n])
		n <<= 1
	}
}
