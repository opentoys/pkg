package httpx

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// HTTPError 表示非 2xx HTTP 响应错误
type HTTPError struct {
	StatusCode int
	Status     string
	Body       []byte
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("http error: status=%s, body=%s", e.Status, string(e.Body))
}

// File 描述单个 Multipart 上传文件
type File struct {
	FieldName string    // 表单字段名，默认 "file"
	FileName  string    // 文件名（必填，否则服务端可能无法识别为文件）
	Reader    io.Reader // 文件内容流（与 Content 二选一，若实现 io.Closer 会在写入后自动关闭）
	Content   []byte    // 文件字节内容
}

// Request 定义单次 HTTP 请求的链式操作接口
type Request interface {
	BeforeRequest(func(*http.Request) error) Request
	AfterResponse(func(*http.Response) error) Request

	SetHeader(k, v string) Request
	AddHeader(k, v string) Request
	SetHeaders(headers map[string]string) Request
	SetQueryParam(k, v string) Request
	SetQueryParams(qs map[string]string) Request

	SetBody(v any) Request
	SetJSON(v any) Request
	SetXML(v any) Request
	SetFormData(data map[string]string) Request
	SetMultipart(v any) Request
	SetResult(v any) Request
	IgnoreStatusError() Request

	Do(ctx context.Context, method, rawURL string) ([]byte, error)
	Response(ctx context.Context, method, rawURL string) (*http.Response, error)
	Get(ctx context.Context, rawURL string) ([]byte, error)
	Post(ctx context.Context, rawURL string) ([]byte, error)
	Download(ctx context.Context, method, rawURL, dstPath string) (int64, error)
}

type Logger interface {
	Infof(ctx context.Context, msg string, keyvals ...any)
}

type Option func(*Client)

func WithClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.hc = hc
		}
	}
}

func WithTimeout(d time.Duration) Option {
	return func(c *Client) {
		if d > 0 {
			c.hc.Timeout = d
		}
	}
}

func WithBaseURL(baseURL string) Option {
	return func(c *Client) {
		c.baseURL = strings.TrimSpace(baseURL)
	}
}

func WithLogger(log Logger) Option { return func(c *Client) { c.log = log } }
func WithMaxBody(n int64) Option   { return func(c *Client) { c.maxBodySize = n } }

func WithDefaultHeader(k, v string) Option { return func(c *Client) { c.header.Set(k, v) } }

func WithDefaultHeaders(headers map[string]string) Option {
	return func(c *Client) {
		for k, v := range headers {
			c.header.Set(k, v)
		}
	}
}

func WithBeforeRequest(fn func(*http.Request) error) Option {
	return func(c *Client) {
		if fn != nil {
			c.before = append(c.before, fn)
		}
	}
}

func WithAfterResponse(fn func(*http.Response) error) Option {
	return func(c *Client) {
		if fn != nil {
			c.after = append(c.after, fn)
		}
	}
}

// Client 线程安全的全局 HTTP 客户端配置容器
type Client struct {
	hc          *http.Client
	log         Logger
	baseURL     string
	header      http.Header
	qs          url.Values
	before      []func(*http.Request) error
	after       []func(*http.Response) error
	maxBodySize int64
}

// New 创建线程安全的 Client 实例（默认超时 30s）
func New(ops ...Option) *Client {
	c := &Client{
		hc:     &http.Client{Timeout: 30 * time.Second},
		header: make(http.Header),
		qs:     make(url.Values),
	}
	for _, op := range ops {
		if op != nil {
			op(c)
		}
	}
	return c
}

// R 基于当前 Client 配置派生一个独立的单次 Request 实例（线程安全）
func (c *Client) R() Request {
	req := &request{
		client: c,
		header: c.header.Clone(),
		qs:     make(url.Values, len(c.qs)),
		before: append([]func(*http.Request) error(nil), c.before...),
		after:  append([]func(*http.Response) error(nil), c.after...),
	}
	for k, vs := range c.qs {
		req.qs[k] = append([]string(nil), vs...)
	}
	return req
}

// 便捷快捷方法：直接通过 Client 发起无状态请求（内部自动派生 R()）
func (c *Client) Get(ctx context.Context, rawURL string) ([]byte, error) {
	return c.R().Get(ctx, rawURL)
}

func (c *Client) Post(ctx context.Context, rawURL string) ([]byte, error) {
	return c.R().Post(ctx, rawURL)
}

// request 承载单次请求的独立状态
type request struct {
	client            *Client
	body              any
	result            any
	header            http.Header
	qs                url.Values
	before            []func(*http.Request) error
	after             []func(*http.Response) error
	ignoreStatusError bool
	buildErr          error
}

func (r *request) BeforeRequest(fn func(*http.Request) error) Request {
	if fn != nil {
		r.before = append(r.before, fn)
	}
	return r
}

func (r *request) AfterResponse(fn func(*http.Response) error) Request {
	if fn != nil {
		r.after = append(r.after, fn)
	}
	return r
}

func (r *request) SetHeader(k, v string) Request {
	r.header.Set(k, v)
	return r
}

func (r *request) AddHeader(k, v string) Request {
	r.header.Add(k, v)
	return r
}

func (r *request) SetHeaders(headers map[string]string) Request {
	for k, v := range headers {
		r.header.Set(k, v)
	}
	return r
}

func (r *request) SetQueryParam(k, v string) Request {
	r.qs.Add(k, v)
	return r
}

func (r *request) SetQueryParams(qs map[string]string) Request {
	for k, v := range qs {
		r.qs.Add(k, v)
	}
	return r
}

func (r *request) SetBody(v any) Request {
	r.body = v
	return r
}

func (r *request) SetJSON(v any) Request {
	r.header.Set("Content-Type", "application/json")
	r.body = v
	return r
}

func (r *request) SetXML(v any) Request {
	r.header.Set("Content-Type", "text/xml")
	r.body = v
	return r
}

func (r *request) SetFormData(data map[string]string) Request {
	r.header.Set("Content-Type", "application/x-www-form-urlencoded")
	qs := url.Values{}
	for k, v := range data {
		qs.Add(k, v)
	}
	r.body = qs.Encode()
	return r
}

// SetMultipart 支持以下入参类型：
//   - map[string]string：普通文本表单字段
//   - map[string]io.Reader：文件流映射（key 为字段名，自动以 key 作为文件名）
//   - File 或 []File：完整文件上传描述结构体
//   - *multipart.Form：标准库透传表单（同时包含 Value 和 File）
func (r *request) SetMultipart(v any) Request {
	if r.buildErr != nil {
		return r
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)

	writeFileReader := func(fieldName, fileName string, reader io.Reader) error {
		if reader == nil {
			return fmt.Errorf("multipart file %q reader is nil", fieldName)
		}
		if closer, ok := reader.(io.Closer); ok {
			defer closer.Close()
		}
		fieldName = cmp.Or(fieldName, "file")
		fw, err := mw.CreateFormFile(fieldName, cmp.Or(fileName, fieldName))
		if err != nil {
			return err
		}
		_, err = io.Copy(fw, reader)
		return err
	}

	writeFileStruct := func(f File) error {
		if f.Reader != nil {
			return writeFileReader(f.FieldName, f.FileName, f.Reader)
		}
		return writeFileReader(f.FieldName, f.FileName, bytes.NewReader(f.Content))
	}

	switch vv := v.(type) {
	case map[string]string:
		for k, val := range vv {
			if r.buildErr = mw.WriteField(k, val); r.buildErr != nil {
				return r
			}
		}
	case map[string]io.Reader:
		for k, reader := range vv {
			if r.buildErr = writeFileReader(k, k, reader); r.buildErr != nil {
				return r
			}
		}
	case File:
		if r.buildErr = writeFileStruct(vv); r.buildErr != nil {
			return r
		}
	case []File:
		for _, f := range vv {
			if r.buildErr = writeFileStruct(f); r.buildErr != nil {
				return r
			}
		}
	case *multipart.Form:
		if vv != nil {
			for k, vals := range vv.Value {
				for _, val := range vals {
					if r.buildErr = mw.WriteField(k, val); r.buildErr != nil {
						return r
					}
				}
			}
			for k, fhs := range vv.File {
				for _, fh := range fhs {
					f, err := fh.Open()
					if err != nil {
						r.buildErr = err
						return r
					}
					if r.buildErr = writeFileReader(k, fh.Filename, f); r.buildErr != nil {
						return r
					}
				}
			}
		}
	default:
		r.buildErr = fmt.Errorf("unsupported multipart payload type: %T", v)
		return r
	}

	if err := mw.Close(); err != nil {
		r.buildErr = err
		return r
	}

	r.header.Set("Content-Type", mw.FormDataContentType())
	r.body = &buf
	return r
}

func (r *request) SetResult(v any) Request {
	r.result = v
	return r
}

func (r *request) IgnoreStatusError() Request {
	r.ignoreStatusError = true
	return r
}

func (r *request) buildHTTPRequest(ctx context.Context, method string, rawURL string) (req *http.Request, e error) {
	if r.buildErr != nil {
		return nil, r.buildErr
	}

	if r.client.baseURL != "" && !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		rawURL, e = url.JoinPath(r.client.baseURL, rawURL)
		if e != nil {
			return
		}
	}

	var bodyReader io.Reader
	if r.body != nil {
		switch vv := r.body.(type) {
		case io.Reader:
			bodyReader = vv
		case []byte:
			bodyReader = bytes.NewReader(vv)
		case string:
			bodyReader = strings.NewReader(vv)
		default:
			var buf []byte
			if strings.Contains(r.header.Get("Content-Type"), "xml") {
				buf, e = xml.Marshal(r.body)
			} else {
				if r.header.Get("Content-Type") == "" {
					r.header.Set("Content-Type", "application/json")
				}
				buf, e = json.Marshal(r.body)
			}
			if e != nil {
				return
			}
			bodyReader = bytes.NewReader(buf)
		}
	}

	req, e = http.NewRequestWithContext(ctx, method, rawURL, bodyReader)
	if e != nil {
		return
	}

	req.Header = r.header.Clone()
	if len(r.qs) > 0 {
		qs := req.URL.Query()
		for k, values := range r.qs {
			for _, value := range values {
				qs.Add(k, value)
			}
		}
		req.URL.RawQuery = qs.Encode()
	}
	return
}

// Response 发起请求并返回原始 *http.Response（调用方负责关闭 resp.Body）
func (r *request) Response(ctx context.Context, method string, rawURL string) (resp *http.Response, e error) {
	req, e := r.buildHTTPRequest(ctx, method, rawURL)
	if e != nil {
		return
	}

	for _, fn := range r.before {
		if e = fn(req); e != nil {
			if req.Body != nil {
				_ = req.Body.Close()
			}
			return
		}
	}
	start := time.Now()
	resp, e = r.client.hc.Do(req)
	if r.client.log != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		r.client.log.Infof(ctx, "http response",
			"method", req.Method,
			"url", req.URL.String(),
			"code", code,
			"duration", time.Since(start),
		)
	}
	if e != nil {
		return
	}
	for _, fn := range r.after {
		if e = fn(resp); e != nil {
			_ = resp.Body.Close()
			return
		}
	}
	return resp, nil
}

// Do 发起请求，读取完整响应体，校验状态码并按需反序列化到 SetResult 指定的对象
func (r *request) Do(ctx context.Context, method string, rawURL string) (buf []byte, e error) {
	resp, e := r.Response(ctx, method, rawURL)
	if e != nil {
		return
	}
	defer resp.Body.Close()
	buf, e = io.ReadAll(resp.Body)
	if e != nil {
		return
	}
	if !r.ignoreStatusError && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return buf, &HTTPError{StatusCode: resp.StatusCode, Status: resp.Status, Body: buf}
	}
	if r.result == nil || len(buf) == 0 {
		return buf, nil
	}
	if strings.Contains(resp.Header.Get("Content-Type"), "xml") {
		e = xml.Unmarshal(buf, r.result)
	} else {
		e = json.Unmarshal(buf, r.result)
	}
	return
}

// DownloadWriter 流式读取响应体并直接写入 dst（不将完整文件加载到内存）
func (r *request) DownloadWriter(ctx context.Context, method string, rawURL string, dst io.Writer) (n int64, e error) {
	if dst == nil {
		return 0, errors.New("download destination writer is nil")
	}
	resp, e := r.Response(ctx, method, rawURL)
	if e != nil {
		return
	}
	defer resp.Body.Close()
	if !r.ignoreStatusError && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, r.client.maxBodySize))
		return 0, &HTTPError{StatusCode: resp.StatusCode, Status: resp.Status, Body: errBody}
	}
	return io.Copy(dst, resp.Body)
}

func (r *request) Get(ctx context.Context, rawURL string) ([]byte, error) {
	return r.Do(ctx, http.MethodGet, rawURL)
}

func (r *request) Post(ctx context.Context, rawURL string) ([]byte, error) {
	return r.Do(ctx, http.MethodPost, rawURL)
}

// Download 流式下载响应体并原子写入本地文件 destPath（失败时自动清理临时文件）
func (r *request) Download(ctx context.Context, method, rawURL, destPath string) (n int64, e error) {
	if destPath == "" {
		return 0, errors.New("download destination path is empty")
	}
	dir := filepath.Dir(destPath)
	if e := os.MkdirAll(dir, 0o755); e != nil {
		return 0, fmt.Errorf("create download dir: %w", e)
	}
	tmpFile, e := os.CreateTemp(dir, filepath.Base(destPath)+".*.tmp")
	if e != nil {
		return 0, fmt.Errorf("create temp download file: %w", e)
	}
	tmpName := tmpFile.Name()
	// 确保任何失败路径都关闭并删除临时文件
	committed := false
	defer func() {
		if !committed {
			_ = tmpFile.Close()
			_ = os.Remove(tmpName)
		}
	}()
	n, e = r.DownloadWriter(ctx, method, rawURL, tmpFile)
	if e != nil {
		return
	}
	if e := tmpFile.Close(); e != nil {
		return 0, fmt.Errorf("close temp download file: %w", e)
	}
	if e := os.Rename(tmpName, destPath); e != nil {
		return 0, fmt.Errorf("rename temp file to destination: %w", e)
	}
	committed = true
	return
}
