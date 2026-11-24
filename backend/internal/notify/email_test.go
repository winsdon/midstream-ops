package notify

import (
	"bufio"
	"context"
	"encoding/base64"
	"mime"
	"net"
	"net/mail"
	"strings"
	"testing"
	"time"
)

// fakeSMTP 极简 SMTP 服务端：只支持本测试用到的命令，不支持 STARTTLS/AUTH。
type fakeSMTP struct {
	ln    net.Listener
	got   chan smtpSession
	reply map[string]string // 命令前缀 → 覆盖回复（用于模拟拒收）
}

type smtpSession struct {
	from string
	rcpt []string
	data string
}

func startFakeSMTP(t *testing.T) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeSMTP{ln: ln, got: make(chan smtpSession, 1), reply: map[string]string{}}
	go s.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *fakeSMTP) serve() {
	conn, err := s.ln.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	r := bufio.NewReader(conn)
	w := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
	w("220 fake ESMTP")
	var sess smtpSession
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(cmd)
		for prefix, rep := range s.reply {
			if strings.HasPrefix(upper, prefix) {
				w(rep)
				goto next
			}
		}
		switch {
		case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
			w("250 fake")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			sess.from = strings.Trim(cmd[len("MAIL FROM:"):], "<> ")
			w("250 ok")
		case strings.HasPrefix(upper, "RCPT TO:"):
			sess.rcpt = append(sess.rcpt, strings.Trim(cmd[len("RCPT TO:"):], "<> "))
			w("250 ok")
		case upper == "DATA":
			w("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			sess.data = b.String()
			w("250 queued")
			s.got <- sess
		case upper == "QUIT":
			w("221 bye")
			return
		default:
			w("250 ok")
		}
	next:
	}
}

func (s *fakeSMTP) cfg() EmailConfig {
	host, port, _ := net.SplitHostPort(s.ln.Addr().String())
	p := 0
	for _, c := range port {
		p = p*10 + int(c-'0')
	}
	return EmailConfig{
		Enabled:  true,
		Host:     host,
		Port:     p,
		Security: EmailSecurityNone,
		From:     "SupeAi 监控 <noreply@example.com>",
		To:       []string{"ops@example.com\nboss@example.com, ops@example.com"},
	}
}

func TestEmailSend_DeliversMultipart(t *testing.T) {
	srv := startFakeSMTP(t)
	e := &Email{cfg: srv.cfg()}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.Send(ctx, cardMsg()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	sess := <-srv.got
	if sess.from != "noreply@example.com" {
		t.Fatalf("MAIL FROM = %q", sess.from)
	}
	if strings.Join(sess.rcpt, ",") != "ops@example.com,boss@example.com" {
		t.Fatalf("收件人应去重保序，得到 %v", sess.rcpt)
	}
	m, err := mail.ReadMessage(strings.NewReader(sess.data))
	if err != nil {
		t.Fatalf("报文无法解析: %v", err)
	}
	subj, err := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	if err != nil || subj != "余额预警" {
		t.Fatalf("Subject = %q (%v)", subj, err)
	}
	if !strings.HasPrefix(m.Header.Get("Content-Type"), "multipart/alternative") {
		t.Fatalf("Content-Type = %q", m.Header.Get("Content-Type"))
	}
	// 解出 HTML 段，确认按钮链接在里面
	if !strings.Contains(decodeParts(t, sess.data), `href="https://up.example.com"`) {
		t.Fatal("HTML 段缺少按钮链接")
	}
}

func TestEmailSend_RcptRejected(t *testing.T) {
	srv := startFakeSMTP(t)
	srv.reply["RCPT TO:"] = "550 no such user"
	e := &Email{cfg: srv.cfg()}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := e.Send(ctx, Message{Title: "t", Text: "x"})
	if err == nil || !strings.Contains(err.Error(), "被拒") {
		t.Fatalf("应返回收件人被拒错误，得到 %v", err)
	}
}

func TestBuildEmail_SubjectInjection(t *testing.T) {
	from, _ := mail.ParseAddress("a@example.com")
	to, _ := mail.ParseAddress("b@example.com")
	data, err := buildEmail(from, []*mail.Address{to}, Message{Title: "x\r\nBcc: evil@example.com", Text: "t"}, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "\r\nBcc:") {
		t.Fatalf("Subject 换行注入出了额外的头:\n%s", data)
	}
}

func TestEmailConfigReadyAndBuild(t *testing.T) {
	cfg := ChannelConfig{Email: EmailConfig{Enabled: true, Host: "smtp.example.com", From: "a@example.com"}}
	if len(Build(cfg)) != 0 {
		t.Fatal("缺收件人时不应构造邮件渠道")
	}
	cfg.Email.To = []string{"b@example.com"}
	list := Build(cfg)
	if len(list) != 1 || list[0].Name() != "email" {
		t.Fatalf("应构造 email 渠道，得到 %v", list)
	}
	if BuildOne("email", ChannelConfig{Email: EmailConfig{Host: "h", From: "a@example.com", To: []string{"b@example.com"}}}) == nil {
		t.Fatal("BuildOne 允许未启用的配置（测试发送）")
	}
}

func TestEmailConfigSecurityDefaults(t *testing.T) {
	if (EmailConfig{Port: 465}).security() != EmailSecuritySSL {
		t.Fatal("465 应推断为 ssl")
	}
	if (EmailConfig{}).port() != 587 {
		t.Fatal("默认 starttls 587")
	}
	if (EmailConfig{Security: "none"}).port() != 25 {
		t.Fatal("none 默认 25")
	}
}

// decodeParts 把所有 base64 分段解出来拼在一起，便于断言内容。
func decodeParts(t *testing.T, data string) string {
	t.Helper()
	var out strings.Builder
	for _, chunk := range strings.Split(data, "Content-Transfer-Encoding: base64\r\n\r\n")[1:] {
		body := chunk
		if i := strings.Index(body, "--"); i >= 0 {
			body = body[:i]
		}
		raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(body, "\r\n", ""))
		if err != nil {
			t.Fatalf("base64 解码失败: %v", err)
		}
		out.Write(raw)
	}
	return out.String()
}
