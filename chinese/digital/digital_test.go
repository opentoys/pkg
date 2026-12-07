package digital

import (
	"math/big"
	"strings"
	"testing"
)

func TestDigitalPrice(t *testing.T) {
	tests := []struct {
		name     string
		input    interface{}
		expected string
	}{
		// 零值
		{"zero int", 0, "零元整"},
		{"zero float64", 0.0, "零元整"},
		{"zero string", "0", "零元整"},
		{"zero with zeros", "0.000", "零元整"},
		{"zero big.Int", new(big.Int), "零元整"},

		// 正整数
		{"1", 1, "壹元整"},
		{"10", 10, "壹拾元整"},
		{"11", 11, "壹拾壹元整"},
		{"100", 100, "壹佰元整"},
		{"101", 101, "壹佰零壹元整"},
		{"1000", 1000, "壹仟元整"},
		{"10000", 10000, "壹万元整"},
		{"10001", 10001, "壹万零壹元整"},
		{"100000000", 100000000, "壹亿元整"},

		// 小数
		{"0.10", "0.10", "壹角"},
		{"0.01", "0.01", "壹分"},
		{"0.05", "0.05", "伍分"},
		{"1.05", "1.05", "壹元零伍分"},
		{"10001.05", "10001.05", "壹万零壹元零伍分"},
		{"3.14", 3.14, "叁元壹角肆分"},
		{"negative", -3.14, "负叁元壹角肆分"},
		{"float 0.1", 0.1, "壹角"},
		{"float 0.01", 0.01, "壹分"},

		// 1万亿 = 1兆
		{"1 trillion", "1000000000000", "壹兆元整"},

		// 超大数（只校验不panic、包含元整）
		{"48 digits", "123456789012345678901234567890123456789012345678", ""},

		// 超限 & 非法
		{"over max", "1234567890123456789012345678901234567890123456789", maximum},
		{"invalid string", "abc", maximum},
		{"multiple dots", "1.2.3", maximum},
		{"non-digit", "12a", maximum},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DigitalPrice(tt.input)
			if tt.name == "48 digits" {
				if !strings.HasSuffix(got, "元整") {
					t.Errorf("DigitalPrice(48 digits) = %q, want suffix 元整", got)
				}
				return
			}
			if got != tt.expected {
				t.Errorf("DigitalPrice(%v) = %q, want %q", tt.input, got, tt.expected)
			}
		})
	}
}

func TestDigitalConvert(t *testing.T) {
	tests := []struct {
		name     string
		input    interface{}
		expected string
	}{
		{"zero", 0, "零"},
		{"positive", 123, "壹佰贰拾叁"},
		{"negative", -123, "负壹佰贰拾叁"},
		{"float", 3.14159, "叁点壹肆壹伍玖"},
		{"string float", "0.001", "零点零零壹"},
		{"negative float", -0.5, "负零点伍"},
		{"float32", float32(1.5), "壹点伍"},
		{"big float", new(big.Float).SetFloat64(1.5), "壹点伍"},
		{"integer float", 10.0, "壹拾"},
		{"zero float", 0.0, "零"},
		{"string trailing zeros", "1.500", "壹点伍零零"},
		{"large", 100000000, "壹亿"},
		{"string large", "123456789", "壹亿贰仟叁佰肆拾伍万陆仟柒佰捌拾玖"},
		{"over max", "1234567890123456789012345678901234567890123456789", maximum},
		{"invalid", "abc", maximum},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DigitalConvert(tt.input)
			if got != tt.expected {
				t.Errorf("DigitalConvert(%v) = %q, want %q", tt.input, got, tt.expected)
			}
		})
	}
}

func TestToString(t *testing.T) {
	tests := []struct {
		input    interface{}
		expected string
		wantErr  bool
	}{
		{float64(1.5), "1.5000000000000", false},
		{int(42), "42", false},
		{uint(10), "10", false},
		{"123", "123", false},
		{new(big.Int).SetInt64(999), "999", false},
		{struct{}{}, "", true},
	}
	for _, tt := range tests {
		got, err := toString(tt.input)
		if (err != nil) != tt.wantErr {
			t.Errorf("toString(%v) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			continue
		}
		if got != tt.expected {
			t.Errorf("toString(%v) = %q, want %q", tt.input, got, tt.expected)
		}
	}
}
