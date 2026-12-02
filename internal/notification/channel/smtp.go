package channel

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/netip"
	"net/smtp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"mahiru/pkg/safehttp"
)

// SMTP e-mail via net/smtp.
//
// security:
//   - "tls":      implicit TLS (SMTPS), default port 465
//   - "starttls": plain connect then mandatory STARTTLS, default port 587
//   - "none":     no encryption, default port 25; only allowed for loopback hosts
//
// Like the HTTP senders, private and loopback hosts (also names resolving to
// them, checked at dial time) need allow_private="true".
//
// Authentication uses AUTH PLAIN when a username is configured (net/smtp only
// sends it over TLS or to localhost). Messages are RFC 5322 with an RFC 2047
// base64 encoded UTF-8 Subject and a quoted-printable UTF-8 text/plain body.

const (
	smtpMaxRecipients = 50
	smtpMaxSubject    = 200 // runes
)

type smtpSender struct {
	host     string
	port     int
	security string
	username string
	password string
	from     *mail.Address
	to       []*mail.Address
	dial     func(ctx context.Context, network, addr string) (net.Conn, error)
	red      redactor
	now      func() time.Time
}

func isLoopbackHost(h string) bool {
	h = strings.ToLower(strings.Trim(h, "[]"))
	if h == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(h)
	return err == nil && ip.IsLoopback()
}

func newSMTP(cfg map[string]string, opt Options) (Sender, error) {
	host := strings.Trim(cfg["host"], "[]")
	if host == "" || len(host) > 253 || strings.ContainsAny(host, " /\\@") {
		return nil, configErr("host is invalid")
	}
	if strings.Contains(host, ":") {
		if _, err := netip.ParseAddr(host); err != nil {
			return nil, configErr("host must not include a port; use the port field")
		}
	}
	allowPrivate := cfg["allow_private"] == "true"
	if !allowPrivate {
		if ip, err := netip.ParseAddr(host); (err == nil && !safehttp.IsPublic(ip)) || isLoopbackHost(host) ||
			strings.HasSuffix(strings.ToLower(host), ".localhost") {
			return nil, configErr("host points to a private address (set allow_private to permit)")
		}
	}
	security := cfg["security"]
	if security == "none" && !isLoopbackHost(host) {
		return nil, configErr("security none is only allowed for loopback hosts; use starttls or tls")
	}
	port := map[string]int{"tls": 465, "starttls": 587, "none": 25}[security]
	if p := cfg["port"]; p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return nil, configErr("port must be between 1 and 65535")
		}
		port = n
	}
	if (cfg["username"] == "") != (cfg["password"] == "") {
		return nil, configErr("username and password must be set together")
	}
	from, err := mail.ParseAddress(cfg["from"])
	if err != nil {
		return nil, configErr("from is not a valid e-mail address")
	}
	var to []*mail.Address
	for _, part := range strings.Split(cfg["to"], ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		a, err := mail.ParseAddress(part)
		if err != nil {
			return nil, configErr("to contains an invalid address")
		}
		to = append(to, a)
	}
	if len(to) == 0 || len(to) > smtpMaxRecipients {
		return nil, configErr("to must list 1-%d addresses", smtpMaxRecipients)
	}
	dial := opt.Dialer
	if dial == nil {
		dial = safehttp.NewDialer(10*time.Second, allowPrivate).DialContext
	}
	return &smtpSender{
		host: host, port: port, security: security,
		username: cfg["username"], password: cfg["password"],
		from: from, to: to, dial: dial,
		red: newRedactor(cfg["password"]),
		now: time.Now,
	}, nil
}

func (s *smtpSender) Kind() string { return KindSMTP }

// encodeHeaderWords encodes s as RFC 2047 "B" encoded-words in UTF-8, folded
// onto continuation lines so that "Subject: " plus a word stays within the
// 76-character limit for lines holding encoded-words.
func encodeHeaderWords(s string) string {
	const maxChunk = 39 // 39 bytes -> 52 base64 chars -> 64-char encoded-word
	s = strings.ToValidUTF8(s, "�")
	var words []string
	for len(s) > 0 {
		n := 0
		for _, r := range s {
			l := utf8.RuneLen(r)
			if n+l > maxChunk {
				break
			}
			n += l
		}
		words = append(words, "=?UTF-8?B?"+base64.StdEncoding.EncodeToString([]byte(s[:n]))+"?=")
		s = s[n:]
	}
	return strings.Join(words, "\r\n ")
}

func (s *smtpSender) messageID(now time.Time) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	domain := "mahiru.invalid"
	if i := strings.LastIndexByte(s.from.Address, '@'); i >= 0 && i+1 < len(s.from.Address) {
		domain = s.from.Address[i+1:]
	}
	return "<" + hex.EncodeToString(b[:]) + "." + strconv.FormatInt(now.UnixNano(), 36) + "@" + domain + ">"
}

func (s *smtpSender) buildMessage(m Message, now time.Time) ([]byte, error) {
	var b bytes.Buffer
	hdr := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	tos := make([]string, len(s.to))
	for i, a := range s.to {
		tos[i] = a.String()
	}
	hdr("From", s.from.String())
	hdr("To", strings.Join(tos, ",\r\n "))
	hdr("Subject", encodeHeaderWords(truncateRunes(displayTitle(m), smtpMaxSubject)))
	hdr("Date", now.Format(time.RFC1123Z))
	hdr("Message-ID", s.messageID(now))
	hdr("MIME-Version", "1.0")
	hdr("Content-Type", "text/plain; charset=UTF-8")
	hdr("Content-Transfer-Encoding", "quoted-printable")
	hdr("Auto-Submitted", "auto-generated")
	hdr("X-Mahiru-Severity", m.Severity)
	b.WriteString("\r\n")

	var text strings.Builder
	if m.Title != "" {
		text.WriteString(m.Title + "\n\n")
	}
	if m.Body != "" {
		text.WriteString(m.Body + "\n\n")
	}
	text.WriteString("Severity: " + strings.ToUpper(m.Severity) + "\n")
	if m.URL != "" {
		text.WriteString("Link: " + m.URL + "\n")
	}
	qp := quotedprintable.NewWriter(&b)
	if _, err := qp.Write([]byte(strings.ToValidUTF8(text.String(), "�"))); err != nil {
		return nil, err
	}
	if err := qp.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func (s *smtpSender) tlsConfig() *tls.Config {
	return &tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12}
}

func (s *smtpSender) connect(ctx context.Context) (net.Conn, error) {
	conn, err := s.dial(ctx, "tcp", net.JoinHostPort(s.host, strconv.Itoa(s.port)))
	if err != nil {
		return nil, err
	}
	if s.security != "tls" {
		return conn, nil
	}
	tc := tls.Client(conn, s.tlsConfig()) // implicit TLS (equivalent of tls.Dial)
	if err := tc.HandshakeContext(ctx); err != nil {
		conn.Close()
		return nil, err
	}
	return tc, nil
}

func (s *smtpSender) fail(ctx context.Context, step string, err error) error {
	if ctx.Err() != nil {
		err = errors.Join(ctx.Err(), err)
	}
	return &sendError{msg: "smtp: " + step + ": " + s.red.apply(err.Error()), err: err}
}

func (s *smtpSender) Send(ctx context.Context, m Message) error {
	m, err := normalizeMessage(m)
	if err != nil {
		return err
	}
	msg, err := s.buildMessage(m, s.now())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()

	conn, err := s.connect(ctx)
	if err != nil {
		return s.fail(ctx, "connect", err)
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	c, err := smtp.NewClient(conn, s.host)
	if err != nil {
		conn.Close()
		return s.fail(ctx, "greeting", err)
	}
	defer c.Close()

	if s.security == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("smtp: server does not offer STARTTLS (refusing to send in clear text)")
		}
		if err := c.StartTLS(s.tlsConfig()); err != nil {
			return s.fail(ctx, "starttls", err)
		}
	}
	if s.username != "" {
		if ok, _ := c.Extension("AUTH"); !ok {
			return errors.New("smtp: server does not offer AUTH")
		}
		if err := c.Auth(smtp.PlainAuth("", s.username, s.password, s.host)); err != nil {
			return s.fail(ctx, "auth", err)
		}
	}
	if err := c.Mail(s.from.Address); err != nil {
		return s.fail(ctx, "MAIL FROM", err)
	}
	for _, a := range s.to {
		if err := c.Rcpt(a.Address); err != nil {
			return s.fail(ctx, "RCPT TO", err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return s.fail(ctx, "DATA", err)
	}
	if _, err := w.Write(msg); err != nil {
		return s.fail(ctx, "DATA", err)
	}
	if err := w.Close(); err != nil {
		return s.fail(ctx, "DATA", err)
	}
	_ = c.Quit() // the message is accepted once DATA completed
	return nil
}
