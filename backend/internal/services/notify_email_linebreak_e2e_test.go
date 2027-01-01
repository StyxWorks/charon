package services

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// capturingSMTP is a plain SMTP server that records each DATA payload as a receiver would read it: the
// dot-stuffing that the client applied is undone by textproto.ReadDotBytes.
type capturingSMTP struct {
	mu       sync.Mutex
	messages []string
}

func (c *capturingSMTP) delivered() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.messages...)
}

func (c *capturingSMTP) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	reader := bufio.NewReader(conn)
	reply := func(line string) { _, _ = io.WriteString(conn, line+"\r\n") }

	reply("220 capture ready")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		command := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(command, "EHLO"), strings.HasPrefix(command, "HELO"):
			reply("250 capture")
		case strings.HasPrefix(command, "MAIL FROM"), strings.HasPrefix(command, "RCPT TO"),
			strings.HasPrefix(command, "RSET"), strings.HasPrefix(command, "NOOP"):
			reply("250 OK")
		case strings.HasPrefix(command, "DATA"):
			reply("354 end data with <CR><LF>.<CR><LF>")
			body, err := textproto.NewReader(reader).ReadDotBytes()
			if err != nil {
				return
			}
			c.mu.Lock()
			c.messages = append(c.messages, string(body))
			c.mu.Unlock()
			reply("250 OK")
		case strings.HasPrefix(command, "QUIT"):
			reply("221 bye")
			return
		default:
			reply("502 not supported")
		}
	}
}

// startCapturingSMTP starts the capture server on 127.0.0.1 and returns its host, port and record.
func startCapturingSMTP(t *testing.T) (host string, port int, capture *capturingSMTP) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	capture = &capturingSMTP{}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go capture.serve(conn)
		}
	}()

	port = listener.Addr().(*net.TCPAddr).Port
	return "127.0.0.1", port, capture
}

// failingRenderMail forces the template path to fail so the fallback body is sent.
type failingRenderMail struct {
	*MailService
}

func (failingRenderMail) RenderNotificationEmail(string, EmailTemplateData) (string, error) {
	return "", io.ErrUnexpectedEOF
}

// sendEmailNotification dispatches one email notification through the real notify email path and SMTP
// transport, and returns the single message the capture server received.
func sendEmailNotification(t *testing.T, failRender bool, title, message string) string {
	t.Helper()
	host, port, capture := startCapturingSMTP(t)
	ms := NewMailService(setupMailTestDB(t))
	allowLoopbackForMailTest(ms)
	require.NoError(t, ms.SaveSMTPConfig(&SMTPConfig{Host: host, Port: port, FromAddress: "sender@example.com", Encryption: "none"}))
	var mail MailServiceInterface = ms
	if failRender {
		mail = failingRenderMail{MailService: ms}
	}

	svc := NewNotificationService(nil, mail)
	svc.dispatchEmailViaNotify(context.Background(), models.NotificationProvider{Type: "email", URL: "to@example.com", Name: "mail"}, "uptime_down", title, message)

	delivered := capture.delivered()
	require.Len(t, delivered, 1, "expected exactly one delivered email")
	return delivered[0]
}

// TestEmailNotificationKeepsLineBreaksAsBR sends a two-line message through the notify email path and checks the
// delivered HTML: the lines are joined by <br>, and markup in them is still escaped.
func TestEmailNotificationKeepsLineBreaksAsBR(t *testing.T) {
	delivered := sendEmailNotification(t, false, "Backup", "<b>Line one</b>\nLine two")

	require.Contains(t, delivered, "&lt;b&gt;Line one&lt;/b&gt;<br>Line two")
	require.NotContains(t, delivered, "<b>Line one")
}

// TestEmailNotificationDotOnlyLineIsDelivered checks that a line holding only "." reaches the recipient as a dot,
// that it neither ends the message nor gains a dot, and that the text after it is still delivered.
func TestEmailNotificationDotOnlyLineIsDelivered(t *testing.T) {
	delivered := sendEmailNotification(t, false, "Backup", "before\n.\nafter")

	require.Contains(t, delivered, "before<br>.<br>after")
	require.NotContains(t, delivered, "before<br>..<br>after")
}

// TestEmailNotificationFallbackLeadingDotIsNotDoubled covers the fallback body, which is sent as the whole
// message when template rendering fails. A body that starts with "." must reach the recipient with one dot.
func TestEmailNotificationFallbackLeadingDotIsNotDoubled(t *testing.T) {
	delivered := sendEmailNotification(t, true, "", ".\nnext line")

	require.Contains(t, delivered, ".<br>next line")
	require.NotContains(t, delivered, "..<br>next line")
}
