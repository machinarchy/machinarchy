package mailer

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// fakeSMTP is a minimal plaintext server on loopback. It records the envelope
// and the message, and advertises STARTTLS only when asked.
type fakeSMTP struct {
	ln       net.Listener
	starttls bool
	dataEnd  string // answer to the message; "drop" closes the connection, "hang" says nothing
	from, to string
	data     string
	done     chan struct{}
}

func newFakeSMTP(t *testing.T, starttls bool) *fakeSMTP {
	t.Helper()
	return startFakeSMTP(t, &fakeSMTP{starttls: starttls, dataEnd: "250 queued"})
}

func startFakeSMTP(t *testing.T, f *fakeSMTP) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.ln, f.done = ln, make(chan struct{})
	t.Cleanup(func() { _ = ln.Close() })
	go f.serve()
	return f
}

func (f *fakeSMTP) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *fakeSMTP) serve() {
	defer close(f.done)
	conn, err := f.ln.Accept()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	say := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
	say("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case strings.HasPrefix(line, "EHLO"):
			if f.starttls {
				say("250-fake\r\n250 STARTTLS")
			} else {
				say("250 fake")
			}
		case strings.HasPrefix(line, "MAIL FROM:"):
			f.from = line
			say("250 ok")
		case strings.HasPrefix(line, "RCPT TO:"):
			f.to = line
			say("250 ok")
		case line == "DATA":
			say("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil || l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			f.data = b.String()
			switch f.dataEnd {
			case "drop":
				return
			case "hang":
				_, _ = r.ReadString('\n') // until the client gives up
				return
			}
			say(f.dataEnd)
		case line == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func testMailer(t *testing.T, tlsMode string, port int) *SMTP {
	t.Helper()
	m, err := NewSMTP(bootconfig.MailConfig{Host: "127.0.0.1", Port: port, From: "noreply@example.test", TLS: tlsMode, PublicURL: "https://m.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func sampleMail() domain.InvitationMail {
	return domain.InvitationMail{ServerURL: "https://m.example.test", Token: "tok_ABC-123", Role: domain.RoleOperator,
		InvitedBy: "ali\r\nBcc: evil@example.test", ExpiresAt: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)}
}

func TestSendInvitationDeliversTheMessage(t *testing.T) {
	srv := newFakeSMTP(t, false)
	m := testMailer(t, "none", srv.port())
	if err := m.SendInvitation(context.Background(), "new@example.test", sampleMail()); err != nil {
		t.Fatal(err)
	}
	<-srv.done
	if !strings.Contains(srv.from, "<noreply@example.test>") || !strings.Contains(srv.to, "<new@example.test>") {
		t.Errorf("envelope from=%q to=%q", srv.from, srv.to)
	}
	for _, want := range []string{"To: new@example.test", "Subject: You are invited to Machinarchy", "multipart/alternative",
		"Content-Transfer-Encoding: base64", "Content-Type: text/plain", "Content-Type: text/html"} {
		if !strings.Contains(srv.data, want) {
			t.Errorf("message lacks %q:\n%s", want, srv.data)
		}
	}
	text, page := decodedParts(t, srv.data)
	for _, want := range []string{"tok_ABC-123", "operator", "machinarchy login https://m.example.test --invite", "2026-12-04 10:00 UTC"} {
		if !strings.Contains(text, want) || !strings.Contains(page, want) {
			t.Errorf("text or html part lacks %q", want)
		}
	}
	// The token is behind "#": a browser never sends that part to a server.
	const link = "https://m.example.test/join#token=tok_ABC-123"
	if !strings.Contains(page, `<a href="`+link+`"`) || !strings.Contains(text, link) {
		t.Errorf("text or html part lacks the link %q:\n%s\n%s", link, text, page)
	}
	// Control characters in the inviter's name cannot add a header or line.
	if strings.Contains(srv.data, "\r\nBcc:") {
		t.Errorf("header injection through the inviter name:\n%s", srv.data)
	}
}

// decodedParts returns the decoded plain-text and HTML parts of a message.
func decodedParts(t *testing.T, raw string) (text, page string) {
	t.Helper()
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	reader := multipart.NewReader(msg.Body, params["boundary"])
	for {
		part, err := reader.NextPart()
		if err != nil {
			break
		}
		body, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(part.Header.Get("Content-Type"), "text/html") {
			page = string(body)
		} else {
			text = string(body)
		}
	}
	return text, page
}

// Such a character changes the order in which the rest of the line is shown.
func TestTheInviterCannotReorderTheMessage(t *testing.T) {
	if got := cleanText(" ali\u202e\u2066 b\u200f\r\n "); got != "ali b" {
		t.Errorf("cleanText = %q, want %q", got, "ali b")
	}
}

func TestSendInvitationRefusesUnsafeRecipientsBeforeConnecting(t *testing.T) {
	m := testMailer(t, "none", 1) // nothing listens on port 1: a connection attempt would fail differently
	for _, to := range []string{"a@example.test\r\nBcc: x@example.test", "Bob <b@example.test>", "<b@example.test>", "not-an-address", ""} {
		if err := m.SendInvitation(context.Background(), to, sampleMail()); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%q: error = %v, want ErrInvalidInput", to, err)
		}
	}
}

// After the whole message was sent, only an answer of the server says that it
// was not accepted.
func TestAMessageWithoutAFinalAnswerMayHaveBeenSent(t *testing.T) {
	for answer, want := range map[string]error{
		"drop":                  domain.ErrMailUnconfirmed,
		"hang":                  domain.ErrMailUnconfirmed,
		"554 rejected":          domain.ErrMailFailed,
		"451 try again later":   domain.ErrMailFailed,
		"421 closing, not kept": domain.ErrMailFailed,
	} {
		t.Run(answer, func(t *testing.T) {
			srv := startFakeSMTP(t, &fakeSMTP{dataEnd: answer})
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := testMailer(t, "none", srv.port()).SendInvitation(ctx, "new@example.test", sampleMail())
			if !errors.Is(err, want) || errors.Is(err, domain.ErrMailFailed) == errors.Is(err, domain.ErrMailUnconfirmed) {
				t.Fatalf("error = %v, want only %v", err, want)
			}
			if ctx.Err() != nil {
				t.Fatal("the mail limit left no time to answer the request")
			}
			<-srv.done
			if !strings.Contains(srv.data, "To: new@example.test") {
				t.Fatal("the server did not get the message")
			}
		})
	}
}

func TestStartTLSIsRequired(t *testing.T) {
	srv := newFakeSMTP(t, false) // does not offer STARTTLS
	m := testMailer(t, "starttls", srv.port())
	err := m.SendInvitation(context.Background(), "new@example.test", sampleMail())
	if !errors.Is(err, domain.ErrMailFailed) || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("error = %v, want ErrMailFailed naming STARTTLS", err)
	}
	if srv.data != "" {
		t.Error("a message was sent over an unencrypted connection although STARTTLS is required")
	}
}

func TestSendInvitationFailsCleanlyWhenTheServerIsDown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	err = testMailer(t, "none", port).SendInvitation(context.Background(), "new@example.test", sampleMail())
	if !errors.Is(err, domain.ErrMailFailed) {
		t.Fatalf("error = %v, want ErrMailFailed", err)
	}
	if strings.Contains(err.Error(), "tok_ABC-123") {
		t.Error("the token must not appear in errors")
	}
	_ = strconv.Itoa(port)
}

func TestNewSMTPNeedsAHostAndASender(t *testing.T) {
	if _, err := NewSMTP(bootconfig.MailConfig{}); !errors.Is(err, domain.ErrMailNotConfigured) {
		t.Errorf("no host: %v", err)
	}
	if _, err := NewSMTP(bootconfig.MailConfig{Host: "h", From: "Name <a@b>"}); err == nil {
		t.Error("a display-name sender must be refused")
	}
}
