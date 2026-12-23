package zipfs

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
)

type Option func(*FS)

// WithFilter 设置 HTTP 访问路径过滤规则，返回 true 表示拒绝访问（返回 404）
func WithFilter(fn func(path string) bool) Option { return func(f *FS) { f.filter = fn } }

// WithSPAFallback 开启单页应用（Vue/React 等）History 路由回退支持。
// 当请求的无扩展名路径不存在时，自动回退返回指定的入口文件（默认 "index.html"）。
func WithSPAFallback(indexFile ...string) Option {
	return func(f *FS) {
		f.spaFallback = true
		if len(indexFile) > 0 && indexFile[0] != "" {
			f.spaIndex = strings.TrimPrefix(path.Clean("/"+indexFile[0]), "/")
		} else {
			f.spaIndex = "index.html"
		}
	}
}

type FS struct {
	r           *zip.Reader
	closer      io.Closer
	handler     http.Handler
	err         error
	filter      func(string) bool
	spaFallback bool
	spaIndex    string
}

// New 从本地文件创建 zipfs（按需随机读取，不将整个 zip 读入内存）
func New(file string, ops ...Option) *FS {
	s := &FS{}
	applyOptions(s, ops...)

	f, err := os.Open(file)
	if err != nil {
		s.err = err
		return s
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		s.err = err
		return s
	}

	s.closer = f
	s.r, s.err = zip.NewReader(f, info.Size())
	s.handler = http.FileServerFS(s)
	return s
}

// NewBuffer 从内存字节切片创建 zipfs
func NewBuffer(buf []byte, ops ...Option) *FS {
	s := &FS{}
	applyOptions(s, ops...)
	s.r, s.err = zip.NewReader(bytes.NewReader(buf), int64(len(buf)))
	s.handler = http.FileServerFS(s)
	return s
}

// NewReader 从流式 io.Reader 创建 zipfs
func NewReader(r io.Reader, ops ...Option) *FS {
	s := &FS{}
	applyOptions(s, ops...)

	buf, err := io.ReadAll(r)
	if err != nil {
		s.err = err
		return s
	}
	s.r, s.err = zip.NewReader(bytes.NewReader(buf), int64(len(buf)))
	s.handler = http.FileServerFS(s)
	return s
}

func applyOptions(s *FS, ops ...Option) {
	for _, op := range ops {
		if op != nil {
			op(s)
		}
	}
}

// Err 返回初始化阶段可能产生的错误
func (s *FS) Err() error { return s.err }

// Close 关闭底层文件句柄（仅通过 New 打开本地文件时有效）
func (s *FS) Close() error {
	if s.closer != nil {
		return s.closer.Close()
	}
	return nil
}

func (s *FS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.err != nil {
		http.Error(w, s.err.Error(), http.StatusInternalServerError)
		return
	}
	if s.filter != nil && s.filter(r.URL.Path) {
		http.NotFound(w, r)
		return
	}

	if s.spaFallback && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		cleanPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if cleanPath == "" {
			cleanPath = "."
		}
		// 若路径无扩展名且在 zip 中不存在，则回退到入口 HTML 文件
		if path.Ext(cleanPath) == "" && !s.exists(cleanPath) {
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/" + s.spaIndex
			s.handler.ServeHTTP(w, r2)
			return
		}
	}

	s.handler.ServeHTTP(w, r)
}

func (s *FS) exists(name string) bool {
	if s.err != nil {
		return false
	}
	f, err := s.r.Open(name)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	_ = f.Close()
	return true
}

func (s *FS) Open(name string) (fs.File, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.r.Open(name)
}

// List 按条件检索 zip 内的条目（支持子串 string 或 *regexp.Regexp，传入 nil 返回全部）
func (s *FS) List(query any) ([]fs.DirEntry, error) {
	if s.err != nil {
		return nil, s.err
	}

	search, _ := query.(string)
	reg, _ := query.(*regexp.Regexp)

	lst := make([]fs.DirEntry, 0, len(s.r.File))
	for _, f := range s.r.File {
		switch {
		case search != "":
			if !strings.Contains(f.Name, search) {
				continue
			}
		case reg != nil:
			if !reg.MatchString(f.Name) {
				continue
			}
		}
		lst = append(lst, &zipDirEntry{v: f})
	}
	return lst, nil
}

func (s *FS) ReadDir(dir string) ([]fs.DirEntry, error) {
	if s.err != nil {
		return nil, s.err
	}
	dir = strings.Trim(dir, "/")
	if dir == "" {
		dir = "."
	}
	return fs.ReadDir(s.r, dir)
}

func (s *FS) ReadFile(name string) ([]byte, error) {
	if s.err != nil {
		return nil, s.err
	}
	f, err := s.r.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	return io.ReadAll(f)
}

type zipDirEntry struct {
	v *zip.File
}

func (e *zipDirEntry) Name() string {
	return path.Base(strings.TrimSuffix(e.v.Name, "/"))
}

// FullPath 返回该条目在 zip 包内的完整相对路径
func (e *zipDirEntry) FullPath() string {
	return e.v.Name
}

func (e *zipDirEntry) IsDir() bool {
	return e.v.FileInfo().IsDir()
}

func (e *zipDirEntry) Type() fs.FileMode {
	return e.v.Mode().Type()
}

func (e *zipDirEntry) Info() (fs.FileInfo, error) {
	return e.v.FileInfo(), nil
}
