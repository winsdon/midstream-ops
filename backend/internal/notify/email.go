package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// 邮件安全模式。
const (
	EmailSecuritySSL      = "ssl"      // 隐式 TLS，常见端口 465
	EmailSecuritySTARTTLS = "starttls" // 明文连上后升级，常见端口 587
	EmailSecurityNone     = "none"     // 不加密，常见端口 25（仅内网中继）
)

// emailDialTimeout 单封邮件的兜底超时（调用方 ctx 没带 deadline 时用）。
const emailDialTimeout = 15 * time.Second

// EmailConfig SMTP 邮件配置。收件人是全局的：对象级只选「发不发邮件」，不单独填地址。
type EmailConfig struct {
	Enabled  bool     `json:"enabled"`
	Host     string   `json:"host"`
	Port     int      `json:"port"`
	Security string   `json:"security"` // ssl | starttls | none
	Username string   `json:"username"`
	Password string   `json:"password"`
	From     string   `json:"from"` // 可写成 "SupeAi 监控 <noreply@example.com>"
	To       []string `json:"to"`
}

// ready 是否具备发信的最小配置。
func (c EmailConfig) ready() bool {
	return strings.TrimSpace(c.Host) != "" && strings.TrimSpace(c.From) != "" && len(cleanAddrs(c.To)) > 0
}

// security 归一化安全模式：未填按端口推断（465 → ssl，其余 → starttls）。
func (c EmailConfig) security() string {
	switch strings.ToLower(strings.TrimSpace(c.Security)) {
	case EmailSecuritySSL:
		return EmailSecuritySSL
	case EmailSecurityNone:
		return EmailSecurityNone
	case EmailSecuritySTARTTLS:
		return EmailSecuritySTARTTLS
	}
	if c.Port == 465 {
		return EmailSecuritySSL
	}
	return EmailSecuritySTARTTLS
}

// port 未填端口时按安全模式取默认值。
func (c EmailConfig) port() int {
	if c.Port > 0 {
		return c.Port
	}
	switch c.security() {
	case EmailSecuritySSL:
		return 465
	case EmailSecurityNone:
		return 25
	default:
		return 587
	}
}

// cleanAddrs 去空白与重复（保持顺序）。前端是多行文本框，换行/逗号都可能出现。
func cleanAddrs(list []string) []string {
	out := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, raw := range list {
		for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
			a := strings.TrimSpace(part)
			if a == "" || seen[strings.ToLower(a)] {
				continue
			}
			seen[strings.ToLower(a)] = true
			out = append(out, a)
		}
	}
	return out
}

// Email SMTP 邮件渠道。
type Email struct {
	cfg EmailConfig
}

// Name 渠道名。
func (e *Email) Name() string { return "email" }

// Send 发送一封 HTML + 纯文本双份的邮件。
func (e *Email) Send(ctx context.Context, msg Message) error {
	from, err := mail.ParseAddress(strings.TrimSpace(e.cfg.From))
	if err != nil {
		return fmt.Errorf("发件人地址格式错误: %w", err)
	}
	var to []*mail.Address
	for _, raw := range cleanAddrs(e.cfg.To) {
		a, err := mail.ParseAddress(raw)
		if err != nil {
			return fmt.Errorf("收件人地址格式错误 %q: %w", raw, err)
		}
		to = append(to, a)
	}
	if len(to) == 0 {
		return errors.New("未配置收件人")
	}
	data, err := buildEmail(from, to, msg, time.Now())
	if err != nil {
		return err
	}
	return e.deliver(ctx, from.Address, to, data)
}

// deliver 建连 → (TLS) → 认证 → 投递。
func (e *Email) deliver(ctx context.Context, from string, to []*mail.Address, data []byte) error {
	host := strings.TrimSpace(e.cfg.Host)
	addr := net.JoinHostPort(host, strconv.Itoa(e.cfg.port()))
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, emailDialTimeout)
		defer cancel()
	}

	sec := e.cfg.security()
	tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	var conn net.Conn
	var err error
	dialer := &net.Dialer{}
	if sec == EmailSecuritySSL {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsCfg}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("连接 SMTP 服务器失败: %w", err)
	}
	// net/smtp 不认 ctx，用连接 deadline 兜住整个会话，避免对端卡住时 goroutine 悬挂。
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("SMTP 握手失败: %w", err)
	}
	defer func() { _ = c.Close() }()

	if sec == EmailSecuritySTARTTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("SMTP 服务器不支持 STARTTLS，请改用 SSL 或确认端口")
		}
		if err := c.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("STARTTLS 失败: %w", err)
		}
	}
	if user := strings.TrimSpace(e.cfg.Username); user != "" {
		if err := c.Auth(smtp.PlainAuth("", user, e.cfg.Password, host)); err != nil {
			// 错误里只有服务器的回复，不含密码
			return fmt.Errorf("SMTP 认证失败: %w", err)
		}
	}
	if err := c.Mail(from); err != nil {
		return fmt.Errorf("MAIL FROM 被拒: %w", err)
	}
	for _, a := range to {
		if err := c.Rcpt(a.Address); err != nil {
			return fmt.Errorf("收件人 %s 被拒: %w", a.Address, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("DATA 失败: %w", err)
	}
	if _, err := w.Write(data); err != nil {
		_ = w.Close()
		return fmt.Errorf("写入邮件内容失败: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("邮件提交失败: %w", err)
	}
	_ = c.Quit()
	return nil
}

// buildEmail 组装 RFC 5322 报文（multipart/alternative：纯文本 + HTML）。
//
// 头部注入防护：Subject 走 MIME B 编码（换行会被编码掉），地址经 mail.ParseAddress
// 解析后由 Address.String() 重新格式化，运营录入的内容无法拼出额外的头。
func buildEmail(from *mail.Address, to []*mail.Address, msg Message, now time.Time) ([]byte, error) {
	boundary, err := randomBoundary()
	if err != nil {
		return nil, err
	}
	toList := make([]string, 0, len(to))
	for _, a := range to {
		toList = append(toList, a.String())
	}
	var b bytes.Buffer
	b.WriteString("From: " + from.String() + "\r\n")
	b.WriteString("To: " + strings.Join(toList, ", ") + "\r\n")
	b.WriteString("Subject: " + mime.BEncoding.Encode("UTF-8", msg.Title) + "\r\n")
	b.WriteString("Date: " + now.Format(time.RFC1123Z) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"\r\n\r\n")
	writePart(&b, boundary, "text/plain", renderEmailText(msg))
	writePart(&b, boundary, "text/html", renderEmailHTML(msg))
	b.WriteString("--" + boundary + "--\r\n")
	return b.Bytes(), nil
}

// writePart 写一个 base64 编码的 MIME 分段（每行 76 字符）。
func writePart(b *bytes.Buffer, boundary, contentType, body string) {
	b.WriteString("--" + boundary + "\r\n")
	b.WriteString("Content-Type: " + contentType + "; charset=UTF-8\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
	enc := base64.StdEncoding.EncodeToString([]byte(body))
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
}

func randomBoundary() (string, error) {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("生成邮件分隔符失败: %w", err)
	}
	return "sub2api-monitor-" + hex.EncodeToString(buf[:]), nil
}
