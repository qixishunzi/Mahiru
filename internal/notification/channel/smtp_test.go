package channel

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/textproto"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"mahiru/pkg/safehttp"
)

// fakeSMTP is a minimal single-connection SMTP server on 127.0.0.1.
type fakeSMTP struct {
	ln       net.Listener
	starttls bool
	done     chan struct{}
	auth     string
	mailFrom string
	rcpts    []string
	data     []byte
	commands []string
}

func startFakeSMTP(t *testing.T, advertiseSTARTTLS bool) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTP{ln: ln, starttls: advertiseSTARTTLS, done: make(chan struct{})}
	t.Cleanup(func() { ln.Close() })
	go f.serve()
	return f
}

func (f *fakeSMTP) port() string {
	return strconv.Itoa(f.ln.Addr().(*net.TCPAddr).Port)
}

func (f *fakeSMTP) serve() {
	defer close(f.done)
	conn, err := f.ln.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	tp := textproto.NewConn(conn)
	_ = tp.PrintfLine("220 fake.test ESMTP ready")
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		f.commands = append(f.commands, line)
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"):
			_ = tp.PrintfLine("250-fake.test greets you")
			if f.starttls {
				_ = tp.PrintfLine("250-STARTTLS")
			}
			_ = tp.PrintfLine("250-AUTH PLAIN")
			_ = tp.PrintfLine("250 8BITMIME")
		case strings.HasPrefix(upper, "AUTH PLAIN "):
			b, _ := base64.StdEncoding.DecodeString(line[len("AUTH PLAIN "):])
			f.auth = string(b)
			_ = tp.PrintfLine("235 2.7.0 Authentication successful")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			f.mailFrom = line
			_ = tp.PrintfLine("250 2.1.0 OK")
		case strings.HasPrefix(upper, "RCPT TO:"):
			f.rcpts = append(f.rcpts, line)
			_ = tp.PrintfLine("250 2.1.5 OK")
		case upper == "DATA":
			_ = tp.PrintfLine("354 End data with <CR><LF>.<CR><LF>")
			f.data, err = tp.ReadDotBytes()
			if err != nil {
				return
			}
			_ = tp.PrintfLine("250 2.0.0 queued")
		case upper == "QUIT":
			_ = tp.PrintfLine("221 2.0.0 bye")
			return
		default:
			_ = tp.PrintfLine("502 5.5.2 command not recognized")
		}
	}
}

func (f *fakeSMTP) wait(t *testing.T) {
	t.Helper()
	select {
	case <-f.done:
	case <-time.After(10 * time.Second):
		t.Fatal("fake SMTP server did not finish")
	}
}

func TestSMTPSend(t *testing.T) {
	f := startFakeSMTP(t, false)
	var dialed string
	dialer := func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialed = addr
		var d net.Dialer
		return d.DialContext(ctx, network, f.ln.Addr().String())
	}
	s, err := New("smtp", map[string]string{
		"host":          "localhost", // loopback: security none is allowed, and net/smtp permits PLAIN auth
		"allow_private": "true",
		"port":          "2525",
		"security":      "none",
		"username":      "alerts@example.com",
		"password":      "pa55word!",
		"from":          "Mahiru Alerts <alerts@example.com>",
		"to":            "ops@example.com, Second <second@example.org>",
	}, Options{Dialer: dialer})
	if err != nil {
		t.Fatal(err)
	}
	title := "磁盘告警 disk usage on node-1 is above the configured threshold for too long"
	msg := Message{Title: title, Body: "可用空间 < 5%\nline two = yes", Severity: "critical", URL: "https://panel.example.com/nodes/1"}
	if err := s.Send(context.Background(), msg); err != nil {
		t.Fatalf("Send: %v", err)
	}
	f.wait(t)

	if dialed != "localhost:2525" {
		t.Errorf("dialed %q", dialed)
	}
	if f.auth != "\x00alerts@example.com\x00pa55word!" {
		t.Errorf("AUTH PLAIN payload = %q", f.auth)
	}
	if !strings.HasPrefix(f.mailFrom, "MAIL FROM:<alerts@example.com>") {
		t.Errorf("MAIL FROM = %q", f.mailFrom)
	}
	if strings.Join(f.rcpts, "|") != "RCPT TO:<ops@example.com>|RCPT TO:<second@example.org>" {
		t.Errorf("RCPT = %v", f.rcpts)
	}

	for _, line := range strings.Split(string(f.data), "\n") {
		if len(line) > 78 {
			t.Errorf("line longer than 78 chars: %q", line)
		}
	}
	parsed, err := mail.ReadMessage(bytes.NewReader(f.data))
	if err != nil {
		t.Fatalf("ReadMessage: %v\n%s", err, f.data)
	}
	h := parsed.Header
	rawSubject := h.Get("Subject")
	if !strings.HasPrefix(rawSubject, "=?UTF-8?B?") {
		t.Errorf("Subject not RFC 2047 encoded: %q", rawSubject)
	}
	var dec mime.WordDecoder
	subject, err := dec.DecodeHeader(rawSubject)
	if err != nil || subject != "[CRITICAL] "+title {
		t.Errorf("decoded Subject = %q, %v", subject, err)
	}
	if d, err := mail.ParseDate(h.Get("Date")); err != nil || time.Since(d) > time.Minute {
		t.Errorf("Date = %q, %v", h.Get("Date"), err)
	}
	if !regexp.MustCompile(`^<[0-9a-f]{24}\.[0-9a-z]+@example\.com>$`).MatchString(h.Get("Message-Id")) {
		t.Errorf("Message-ID = %q", h.Get("Message-Id"))
	}
	if from, err := mail.ParseAddress(h.Get("From")); err != nil || from.Name != "Mahiru Alerts" || from.Address != "alerts@example.com" {
		t.Errorf("From = %q", h.Get("From"))
	}
	if to, err := h.AddressList("To"); err != nil || len(to) != 2 || to[1].Address != "second@example.org" {
		t.Errorf("To = %q, %v", h.Get("To"), err)
	}
	if h.Get("MIME-Version") != "1.0" || h.Get("Content-Type") != "text/plain; charset=UTF-8" ||
		h.Get("Content-Transfer-Encoding") != "quoted-printable" {
		t.Errorf("MIME headers = %v", h)
	}
	body, err := io.ReadAll(quotedprintable.NewReader(parsed.Body))
	if err != nil {
		t.Fatalf("qp decode: %v", err)
	}
	for _, want := range []string{title, "可用空间 < 5%", "line two = yes", "Severity: CRITICAL", "Link: https://panel.example.com/nodes/1"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("body missing %q:\n%s", want, body)
		}
	}
}

func TestSMTPRefusesWithoutSTARTTLS(t *testing.T) {
	f := startFakeSMTP(t, false)
	s, err := New("smtp", map[string]string{
		"host": "127.0.0.1", "port": f.port(), "security": "starttls", "allow_private": "true",
		"username": "u@example.com", "password": "secret-pass",
		"from": "a@example.com", "to": "b@example.com",
	}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	err = s.Send(context.Background(), Message{Title: "t", Body: "b"})
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("err = %v", err)
	}
	f.ln.Close()
	f.wait(t)
	if f.auth != "" || f.data != nil {
		t.Fatal("credentials or data sent without TLS")
	}
}

func TestSMTPConnectErrorRedacted(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()
	s, err := New("smtp", map[string]string{
		"host": "127.0.0.1", "port": port, "security": "none", "allow_private": "true",
		"username": "u", "password": "hunter2-secret", "from": "a@example.com", "to": "b@example.com",
	}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	err = s.Send(context.Background(), Message{Title: "t"})
	noLeak(t, err, "hunter2-secret")
	if !strings.HasPrefix(err.Error(), "smtp: connect:") {
		t.Errorf("err = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Send(ctx, Message{Title: "t"}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled ctx err = %v", err)
	}
}

func TestEncodeHeaderWords(t *testing.T) {
	in := strings.Repeat("告警", 40) + " ascii tail"
	enc := encodeHeaderWords(in)
	for _, line := range strings.Split(enc, "\r\n") {
		w := strings.TrimSpace(line)
		if len(w) > 75 || !strings.HasPrefix(w, "=?UTF-8?B?") || !strings.HasSuffix(w, "?=") {
			t.Errorf("bad encoded word %q", w)
		}
	}
	var dec mime.WordDecoder
	out, err := dec.DecodeHeader(strings.ReplaceAll(enc, "\r\n", ""))
	if err != nil || out != in {
		t.Fatalf("round trip = %q, %v", out, err)
	}
}

// Without allow_private the default dialer refuses private destinations,
// including names that resolve to them.
func TestSMTPDialRefusesPrivate(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			accepted <- struct{}{}
			c.Close()
		}
	}()
	s, err := New("smtp", map[string]string{"host": "smtp.example.com", "port": strconv.Itoa(ln.Addr().(*net.TCPAddr).Port),
		"from": "a@example.com", "to": "b@example.com", "security": "tls"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	s.(*smtpSender).host = "127.0.0.1" // as if smtp.example.com resolved to loopback
	err = s.Send(context.Background(), Message{Title: "t", Body: "b"})
	if err == nil || !errors.Is(err, safehttp.ErrBlockedAddress) {
		t.Fatalf("Send: err = %v, want ErrBlockedAddress", err)
	}
	select {
	case <-accepted:
		t.Fatal("private SMTP server was contacted")
	case <-time.After(100 * time.Millisecond):
	}
}
