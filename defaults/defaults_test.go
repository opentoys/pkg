package defaults

import (
	"errors"
	"net"
	"testing"
	"time"
)

// 自定义实现 Setter 接口的配置结构
type authConfig struct {
	Mode   string
	Secret string
}

func (a *authConfig) SetDefault() error {
	if a.Mode == "" {
		a.Mode = "hmac-sha256"
	}
	if a.Secret == "" {
		a.Secret = "default-secret"
	}
	return nil
}

// 会返回错误的 Setter，用于测试异常传播
type brokenSetter struct {
	Value string
}

func (b *brokenSetter) SetDefault() error {
	return errors.New("setter init failed")
}

// 顶层结构体自身实现 Setter 的场景
type rootWithSetter struct {
	Min      int `default:"10"`
	Max      int `default:"5"`
	Adjusted bool
}

func (r *rootWithSetter) SetDefault() error {
	if r.Max < r.Min {
		r.Max = r.Min * 2
		r.Adjusted = true
	}
	return nil
}

type nodeConfig struct {
	Host    string        `default:"127.0.0.1"`
	Port    int           `default:"8080"`
	Timeout time.Duration `default:"5s"`
	SkipMe  string        `default:"-"`
}

type nestedPtrConfig struct {
	Enabled bool   `default:"true"`
	Region  string `default:"ap-northeast-1"`
}

type fullAppConfig struct {
	// 基础类型与切片
	Name  string   `default:"gateway"`
	Ports []int    `default:"80|443|8080"`
	Tags  []string `default:""`
	// 普通指针
	MaxConn *int `default:"1000"`
	// TextUnmarshaler 支持（net.IP、time.Time 及其切片）
	BindIP     net.IP     `default:"192.168.1.1"`
	CreatedAt  time.Time  `default:"2026-01-01T00:00:00Z"`
	AllowIPs   []net.IP   `default:"10.0.0.1|10.0.0.2"`
	SubVal     nodeConfig // 嵌套结构体（值类型 & 指针类型）
	SubPtr     *nestedPtrConfig
	Nodes      []nodeConfig // 结构体切片（值切片 & 指针切片）
	PtrNodes   []*nodeConfig
	AuthNil    *authConfig // 自定义 Setter（nil 指针 & 已有部分值）
	AuthPreset *authConfig
	unexported string `default:"secret"` // 私有字段应安全跳过
}

func TestLoadComprehensive(t *testing.T) {
	cfg := fullAppConfig{
		// 预设部分值，验证不会被默认值覆盖
		Name: "custom-gateway",
		SubVal: nodeConfig{
			Host:   "10.1.1.1", // Port 和 Timeout 为零值，应补全
			SkipMe: "",
		},
		Nodes: []nodeConfig{
			{Host: "node-1"},              // Port=0 -> 8080
			{Host: "node-2", Port: 18080}, // Port 已有值 -> 保持 18080
		},
		PtrNodes: []*nodeConfig{
			{Host: "ptr-node-1"}, // 非 nil 元素，应补全 Port=8080
			nil,                  // 显式 nil 元素，应保持 nil 不 panic
		},
		AuthPreset: &authConfig{
			Mode: "rsa256", // Secret 为空，应由 SetDefault 补全
		},
	}

	if err := Load(&cfg); err != nil {
		t.Fatalf("unexpected Load error: %v", err)
	}

	// 1. 验证已有非零值未被覆盖，零值正常填充
	if cfg.Name != "custom-gateway" {
		t.Errorf("expected Name 'custom-gateway', got %q", cfg.Name)
	}
	if len(cfg.Ports) != 3 || cfg.Ports[0] != 80 || cfg.Ports[1] != 443 || cfg.Ports[2] != 8080 {
		t.Errorf("unexpected Ports: %v", cfg.Ports)
	}
	if cfg.Tags == nil || len(cfg.Tags) != 0 {
		t.Errorf("expected empty non-nil Tags slice, got %#v", cfg.Tags)
	}
	if cfg.MaxConn == nil || *cfg.MaxConn != 1000 {
		t.Errorf("expected MaxConn 1000, got %v", cfg.MaxConn)
	}

	// 2. 验证 TextUnmarshaler (net.IP, time.Time, []net.IP)
	if !cfg.BindIP.Equal(net.ParseIP("192.168.1.1")) {
		t.Errorf("expected BindIP 192.168.1.1, got %v", cfg.BindIP)
	}
	expectedTime, _ := time.Parse(time.RFC3339, "2026-01-01T00:00:00Z")
	if !cfg.CreatedAt.Equal(expectedTime) {
		t.Errorf("expected CreatedAt %v, got %v", expectedTime, cfg.CreatedAt)
	}
	if len(cfg.AllowIPs) != 2 || !cfg.AllowIPs[0].Equal(net.ParseIP("10.0.0.1")) || !cfg.AllowIPs[1].Equal(net.ParseIP("10.0.0.2")) {
		t.Errorf("unexpected AllowIPs: %v", cfg.AllowIPs)
	}

	// 3. 验证值类型与指针类型嵌套结构体
	if cfg.SubVal.Host != "10.1.1.1" || cfg.SubVal.Port != 8080 || cfg.SubVal.Timeout != 5*time.Second {
		t.Errorf("unexpected SubVal: %+v", cfg.SubVal)
	}
	if cfg.SubVal.SkipMe != "" {
		t.Errorf("expected default:\"-\" field SkipMe to remain empty, got %q", cfg.SubVal.SkipMe)
	}
	if cfg.SubPtr == nil || !cfg.SubPtr.Enabled || cfg.SubPtr.Region != "ap-northeast-1" {
		t.Errorf("unexpected SubPtr: %+v", cfg.SubPtr)
	}

	// 4. 验证结构体切片（[]nodeConfig 与 []*nodeConfig）
	if cfg.Nodes[0].Port != 8080 || cfg.Nodes[0].Timeout != 5*time.Second {
		t.Errorf("unexpected Nodes[0]: %+v", cfg.Nodes[0])
	}
	if cfg.Nodes[1].Port != 18080 {
		t.Errorf("expected Nodes[1].Port preserved as 18080, got %d", cfg.Nodes[1].Port)
	}
	if cfg.PtrNodes[0] == nil || cfg.PtrNodes[0].Port != 8080 {
		t.Errorf("unexpected PtrNodes[0]: %+v", cfg.PtrNodes[0])
	}
	if cfg.PtrNodes[1] != nil {
		t.Errorf("expected PtrNodes[1] to remain nil, got %+v", cfg.PtrNodes[1])
	}

	// 5. 验证自定义 Setter 接口
	if cfg.AuthNil == nil || cfg.AuthNil.Mode != "hmac-sha256" || cfg.AuthNil.Secret != "default-secret" {
		t.Errorf("unexpected AuthNil: %+v", cfg.AuthNil)
	}
	if cfg.AuthPreset.Mode != "rsa256" || cfg.AuthPreset.Secret != "default-secret" {
		t.Errorf("unexpected AuthPreset: %+v", cfg.AuthPreset)
	}

	// 6. 私有字段未被修改
	if cfg.unexported != "" {
		t.Errorf("expected unexported field untouched, got %q", cfg.unexported)
	}
}

func TestRootSetterAndErrors(t *testing.T) {
	// 顶层结构体实现 Setter
	r := rootWithSetter{}
	if err := Load(&r); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if r.Min != 10 || r.Max != 20 || !r.Adjusted {
		t.Errorf("unexpected rootWithSetter result: %+v", r)
	}

	// 非法入参检查
	if err := Load(nil); err == nil {
		t.Error("expected error for nil input")
	}
	var nilPtr *nodeConfig
	if err := Load(nilPtr); err == nil {
		t.Error("expected error for typed nil pointer")
	}
	if err := Load(nodeConfig{}); err == nil {
		t.Error("expected error for non-pointer struct")
	}
	num := 123
	if err := Load(&num); err == nil {
		t.Error("expected error for pointer to non-struct")
	}

	// Setter 返回错误时正常向上传递
	bad := struct {
		B brokenSetter
	}{}
	if err := Load(&bad); err == nil {
		t.Error("expected error propagated from brokenSetter")
	}
}
