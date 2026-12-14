package smtp

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

type Attachment struct {
	Name string
	Data io.Reader
}

type Message struct {
	Name        string
	Subject     string
	Body        string
	To          []string
	Attachments []Attachment
	HTML        bool
}

type SMTP struct {
	host string
	user string
	auth smtp.Auth
	port int
}

var (
	ErrConfig  = errors.New("smtp: invalid config")
	ErrMessage = errors.New("smtp: invalid message")
	ErrAddress = errors.New("smtp: invalid address")
	ErrContext = errors.New("smtp: nil context")
)

func New(host string, port int, user, password string) *SMTP {
	return &SMTP{
		host: host, port: port, user: user,
		auth: smtp.PlainAuth("", user, password, host),
	}
}

func (s *SMTP) check(ctx context.Context, m *Message) error {
	if s.host == "" || s.port < 1 || s.port > 65535 || s.user == "" || s.auth == nil {
		return ErrConfig
	}
	if m == nil {
		return ErrMessage
	}
	if ctx == nil {
		return ErrContext
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validAddress(s.user) || len(m.To) == 0 {
		return ErrAddress
	}
	for _, to := range m.To {
		if !validAddress(to) {
			return ErrAddress
		}
	}
	if strings.ContainsAny(m.Subject, "\r\n") {
		return ErrMessage
	}
	for _, a := range m.Attachments {
		if a.Name == "" ||
			strings.ContainsAny(a.Name, "\r\n") ||
			a.Data == nil {
			return ErrMessage
		}
	}
	return nil
}

func (s *SMTP) Send(ctx context.Context, m *Message) (e error) {
	if e = s.check(ctx, m); e != nil {
		return
	}

	addr := net.JoinHostPort(s.host, strconv.Itoa(s.port))

	// 建立 TCP 连接，受 Context 控制。
	conn, e := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if e != nil {
		return
	}
	defer conn.Close()

	// Context Deadline 转换为连接 Deadline。
	if deadline, ok := ctx.Deadline(); ok {
		if e = conn.SetDeadline(deadline); e != nil {
			return e
		}
	}

	// Context 取消时关闭底层连接，
	// 中断 SMTP、TLS 的阻塞读写。
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	config := &tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12}

	// 465：隐式 TLS。
	if s.port == 465 {
		conn = tls.Client(conn, config)
	}

	c, e := smtp.NewClient(conn, s.host)
	if e != nil {
		return ctxError(ctx, e)
	}
	defer c.Close()

	// 其他端口：强制 STARTTLS。
	if s.port != 465 {
		if e = c.StartTLS(config); e != nil {
			return ctxError(ctx, e)
		}
	}

	if e = c.Auth(s.auth); e != nil {
		return ctxError(ctx, e)
	}

	if e = c.Mail(s.user); e != nil {
		return ctxError(ctx, e)
	}

	for _, to := range m.To {
		if e := c.Rcpt(to); e != nil {
			return ctxError(ctx, e)
		}
	}

	if e = ctx.Err(); e != nil {
		return
	}

	w, e := c.Data()
	if e != nil {
		return ctxError(ctx, e)
	}

	// 发生编码或读取错误时直接关闭连接，
	// 不提交不完整的邮件。
	if e = s.encode(w, m); e != nil {
		return ctxError(ctx, e)
	}

	if e = ctx.Err(); e != nil {
		return
	}

	if e = w.Close(); e != nil {
		return ctxError(ctx, e)
	}

	_ = c.Quit() // DATA 已成功提交，QUIT 失败不代表邮件发送失败。
	return nil
}

func (s *SMTP) encode(w io.Writer, m *Message) (e error) {
	contentType := "text/plain; charset=UTF-8"
	if m.HTML {
		contentType = "text/html; charset=UTF-8"
	}

	if m.Name != "" {
		m.Name = m.Name + "<" + s.user + ">"
	} else {
		m.Name = s.user
	}

	if _, e = fmt.Fprintf(w,
		"From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\n",
		m.Name,
		strings.Join(m.To, ", "),
		mime.QEncoding.Encode("UTF-8", m.Subject),
		time.Now().Format(time.RFC1123Z),
	); e != nil {
		return
	}

	// 无附件。
	if len(m.Attachments) == 0 {
		if _, e = fmt.Fprintf(w,
			"Content-Type: %s\r\nContent-Transfer-Encoding: base64\r\n\r\n",
			contentType,
		); e != nil {
			return
		}
		return writeBase64(w, strings.NewReader(m.Body))
	}

	// 多附件。
	mw := multipart.NewWriter(w)

	if _, e = fmt.Fprintf(w,
		"Content-Type: multipart/mixed; boundary=%q\r\n\r\n",
		mw.Boundary(),
	); e != nil {
		return
	}

	// 正文。
	part, e := mw.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {contentType},
		"Content-Transfer-Encoding": {"base64"},
	})
	if e != nil {
		return
	}

	if e = writeBase64(part, strings.NewReader(m.Body)); e != nil {
		return
	}

	// 附件。
	for _, a := range m.Attachments {
		part, e = mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {"application/octet-stream"},
			"Content-Transfer-Encoding": {"base64"},
			"Content-Disposition": {
				mime.FormatMediaType("attachment", map[string]string{
					"filename": a.Name,
				}),
			},
		})
		if e != nil {
			return
		}
		if e = writeBase64(part, a.Data); e != nil {
			return
		}
	}
	return mw.Close()
}

// 流式 Base64 编码，每行最多 76 个字符。
func writeBase64(w io.Writer, r io.Reader) error {
	br := bufio.NewReaderSize(r, 32*1024)

	var src [57]byte
	var dst [78]byte

	for {
		n, err := io.ReadFull(br, src[:])

		if n > 0 {
			size := base64.StdEncoding.EncodedLen(n)

			base64.StdEncoding.Encode(dst[:size], src[:n])

			dst[size] = '\r'
			dst[size+1] = '\n'

			if _, e := w.Write(dst[:size+2]); e != nil {
				return e
			}
		}

		switch err {
		case nil:
			continue
		case io.EOF, io.ErrUnexpectedEOF:
			return nil
		default:
			return err
		}
	}
}

func validAddress(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && !strings.ContainsAny(s, "\r\n")
}

func ctxError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
