package pkg

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestXxx(t *testing.T) {
	fmt.Println(10*MB + 560*KB)
	fmt.Println(ParseSize("10MB"))
}

func TestByteSize_UnmarshalText(t *testing.T) {
	tests := []struct {
		name    string   // 测试用例描述
		input   string   // 输入文本
		want    ByteSize // 期望解析结果
		wantErr bool     // 是否期望返回错误
	}{
		// --- 合法场景 ---
		{name: "plain number defaults to bytes", input: "1024", want: 1024 * B},
		{name: "zero with unit", input: "0 MB", want: 0},
		{name: "bytes uppercase", input: "512B", want: 512 * B},
		{name: "bytes uppercase", input: "512KiB", want: 512 * KB},
		{name: "kilobytes with space and lowercase", input: "  2.5 kb  ", want: 2560 * B}, // 2.5 * 1024
		{name: "megabytes short unit", input: "10M", want: 10 * MB},
		{name: "gigabytes IEC format", input: "1.5 GiB", want: GB + 512*MB},
		{name: "terabytes mixed case", input: "3tB", want: 3 * TB},
		{name: "petabytes", input: "1 PB", want: PB},
		{name: "exabytes", input: "2 EB", want: 2 * EB},
		{name: "negative value", input: "-500 KB", want: -500 * KB},
		// --- 异常与边界报错场景 ---
		{name: "empty string", input: "", wantErr: true},
		{name: "whitespace only", input: "   ", wantErr: true},
		{name: "missing number", input: "MB", wantErr: true},
		{name: "invalid number format", input: "12.34.56 KB", wantErr: true},
		{name: "unknown unit", input: "100 XB", wantErr: true},
		{name: "positive overflow int64", input: "10 EB", wantErr: true}, // 最大支持约 8 EB
		{name: "negative overflow int64", input: "-10 EB", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got ByteSize
			err := got.UnmarshalText([]byte(tt.input))

			if (err != nil) != tt.wantErr {
				t.Fatalf("UnmarshalText(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("UnmarshalText(%q) = %d (%s), want %d (%s)", tt.input, got, got, tt.want, tt.want)
			}
		})
	}
}

// TestByteSize_JSON 测试在 JSON 结构体中的序列化与反序列化集成表现
func TestByteSize_JSON(t *testing.T) {
	type AppConfig struct {
		MaxUpload ByteSize `json:"max_upload"`
		CacheSize ByteSize `json:"cache_size"`
	}

	rawJSON := `{"max_upload": "50 MB", "cache_size": "1.5GB"}`

	var cfg AppConfig
	if err := json.Unmarshal([]byte(rawJSON), &cfg); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}

	if cfg.MaxUpload != 50*MB {
		t.Errorf("MaxUpload = %d, want %d", cfg.MaxUpload, 50*MB)
	}
	if cfg.CacheSize != GB+512*MB {
		t.Errorf("CacheSize = %d, want %d", cfg.CacheSize, GB+512*MB)
	}

	// 验证序列化输出（依赖 MarshalText）
	out, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	wantJSON := `{"max_upload":"50.00 MB","cache_size":"1.50 GB"}`
	if string(out) != wantJSON {
		t.Errorf("json.Marshal = %s, want %s", string(out), wantJSON)
	}
}
