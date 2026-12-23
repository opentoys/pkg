package zipfs

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

// buildTestZip 在内存中生成一个包含静态资源、嵌套目录和敏感文件的测试 zip 包
func buildTestZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	return buf.Bytes()
}

func TestFSCompliance(t *testing.T) {
	data := buildTestZip(t, map[string]string{
		"index.html":          "<html>root</html>",
		"assets/app.js":       "console.log('ok');",
		"assets/style.css":    "body {}",
		"docs/guide/intro.md": "# Intro",
	})

	zfs := NewBuffer(data)
	if zfs.Err() != nil {
		t.Fatalf("unexpected Err(): %v", zfs.Err())
	}

	// 使用 Go 官方 fstest.TestFS 全面验证 fs.FS / fs.ReadDirFS / fs.ReadFileFS 接口合规性
	if err := fstest.TestFS(zfs, "index.html", "assets/app.js", "assets/style.css", "docs/guide/intro.md"); err != nil {
		t.Fatalf("fstest.TestFS failed: %v", err)
	}
}

func TestConstructorsAndFileStreaming(t *testing.T) {
	// 构造一个 2MB 的文件，测试本地文件随机读取与流式读取
	largeContent := strings.Repeat("A", 2*1024*1024)
	data := buildTestZip(t, map[string]string{
		"large.txt": largeContent,
		"sub/a.txt": "hello",
	})

	// 1. 测试 New(file) 本地文件随机读取 + Close()
	tmpFile := filepath.Join(t.TempDir(), "bundle.zip")
	if err := os.WriteFile(tmpFile, data, 0600); err != nil {
		t.Fatalf("write temp zip: %v", err)
	}

	fileFS := New(tmpFile)
	if err := fileFS.Err(); err != nil {
		t.Fatalf("New(tmpFile) error: %v", err)
	}
	gotLarge, err := fileFS.ReadFile("large.txt")
	if err != nil || len(gotLarge) != len(largeContent) {
		t.Fatalf("ReadFile large.txt failed: len=%d, err=%v", len(gotLarge), err)
	}
	if err := fileFS.Close(); err != nil {
		t.Fatalf("Close() failed: %v", err)
	}

	// 2. 测试 NewReader(io.Reader)
	readerFS := NewReader(bytes.NewReader(data))
	if err := readerFS.Err(); err != nil {
		t.Fatalf("NewReader error: %v", err)
	}
	gotSmall, err := readerFS.ReadFile("sub/a.txt")
	if err != nil || string(gotSmall) != "hello" {
		t.Fatalf("ReadFile sub/a.txt got %q, err=%v", string(gotSmall), err)
	}

	// 3. 测试不存在的文件错误处理
	errFS := New(filepath.Join(t.TempDir(), "not-exist.zip"))
	if errFS.Err() == nil {
		t.Fatal("expected Err() != nil for missing zip file")
	}
	if _, err := errFS.Open("sub/a.txt"); err == nil {
		t.Fatal("expected Open() error when FS has init error")
	}
}

func TestListAndReadDir(t *testing.T) {
	data := buildTestZip(t, map[string]string{
		"index.html":       "home",
		"assets/app.js":    "js",
		"assets/vendor.js": "vendor",
		"assets/logo.png":  "png",
	})
	zfs := NewBuffer(data)

	// 1. ReadDir 根目录（测试 "/" 和 "" 规范化）
	rootEntries, err := zfs.ReadDir("/")
	if err != nil || len(rootEntries) != 2 {
		t.Fatalf("expected 2 root entries, got %d, err=%v", len(rootEntries), err)
	}

	// 2. List 全部条目 & DirEntry 接口规范验证
	all, err := zfs.List(nil)
	if err != nil || len(all) != 4 {
		t.Fatalf("expected 4 total entries, got %d, err=%v", len(all), err)
	}
	for _, entry := range all {
		if strings.Contains(entry.Name(), "/") {
			t.Errorf("DirEntry.Name() must be base name, got %q", entry.Name())
		}
		if entry.Type() != entry.Type().Type() {
			t.Errorf("DirEntry.Type() must only return type bits, got %v", entry.Type())
		}
		if ze, ok := entry.(*zipDirEntry); ok && ze.FullPath() == "" {
			t.Error("expected non-empty FullPath()")
		}
	}

	// 3. List 字符串子串搜索
	jsEntries, err := zfs.List(".js")
	if err != nil || len(jsEntries) != 2 {
		t.Fatalf("expected 2 .js entries, got %d, err=%v", len(jsEntries), err)
	}

	// 4. List 正则表达式搜索
	reEntries, err := zfs.List(regexp.MustCompile(`^assets/.*\.png$`))
	if err != nil || len(reEntries) != 1 || reEntries[0].Name() != "logo.png" {
		t.Fatalf("unexpected regex List result: %+v, err=%v", reEntries, err)
	}
}

func TestHTTPStaticFilterAndSPAFallback(t *testing.T) {
	data := buildTestZip(t, map[string]string{
		"index.html":    "<!doctype html><html>SPA_ENTRY</html>",
		"assets/app.js": "window.app = 1;",
		".env":          "SECRET_KEY=123456",
		"secret/key":    "private-data",
	})

	zfs := NewBuffer(
		data,
		WithFilter(func(p string) bool {
			// 拒绝访问任何隐藏文件或 /secret/ 路径
			return strings.Contains(p, "/.") || strings.HasPrefix(p, "/secret")
		}),
		WithSPAFallback(),
	)

	srv := httptest.NewServer(zfs)
	defer srv.Close()

	tests := []struct {
		name           string
		path           string
		wantStatus     int
		wantBodySubstr string
	}{
		{name: "正常访问静态 JS 资源", path: "/assets/app.js", wantStatus: http.StatusOK, wantBodySubstr: "window.app = 1;"},
		{name: "访问根路径返回 index.html", path: "/", wantStatus: http.StatusOK, wantBodySubstr: "SPA_ENTRY"},
		{name: "SPA 前端路由回退返回 index.html", path: "/users/profile/settings", wantStatus: http.StatusOK, wantBodySubstr: "SPA_ENTRY"},
		{name: "不存在的静态资源（带扩展名）不回退，应返回 404", path: "/assets/not-found.js", wantStatus: http.StatusNotFound},
		{name: "被 Filter 拦截的敏感文件返回 404", path: "/.env", wantStatus: http.StatusNotFound},
		{name: "被 Filter 拦截的无扩展名路径不触发 SPA 回退，应返回 404", path: "/secret/key", wantStatus: http.StatusNotFound},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := http.Get(srv.URL + tc.path)
			if err != nil {
				t.Fatalf("HTTP GET %s failed: %v", tc.path, err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != tc.wantStatus {
				t.Errorf("GET %s status = %d, want %d", tc.path, resp.StatusCode, tc.wantStatus)
			}
			if tc.wantBodySubstr != "" {
				var body bytes.Buffer
				_, _ = body.ReadFrom(resp.Body)
				if !strings.Contains(body.String(), tc.wantBodySubstr) {
					t.Errorf("GET %s body = %q, want substring %q", tc.path, body.String(), tc.wantBodySubstr)
				}
			}
		})
	}
}

// 确保编译器静态检查 FS 实现了标准库核心文件系统接口
var (
	_ fs.FS         = (*FS)(nil)
	_ fs.ReadDirFS  = (*FS)(nil)
	_ fs.ReadFileFS = (*FS)(nil)
)
