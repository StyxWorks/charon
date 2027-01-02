package handlers

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/styxworks/charon/backend/internal/network"
	"github.com/styxworks/charon/backend/internal/services"
)

type timeoutNetError struct{}

func (timeoutNetError) Error() string   { return "i/o timeout" }
func (timeoutNetError) Timeout() bool   { return true }
func (timeoutNetError) Temporary() bool { return true }

func TestSanitizeSMTPError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "private_destination_disabled",
			err:  fmt.Errorf("SMTP connection failed: %w", services.ErrSMTPPrivateDestinationDisabled),
			want: "SMTP server is on a private network and private destinations are off. Enable 'Allow private network destinations' in Notification Settings to connect.",
		},
		{
			name: "address_blocked",
			err:  fmt.Errorf("SMTP connection failed: %w", services.ErrSMTPAddressBlocked),
			want: "SMTP server address is not allowed",
		},
		{
			name: "network_blocked_address",
			err:  network.ErrBlockedAddress,
			want: "SMTP server address is not allowed",
		},
		{
			name: "not_configured",
			err:  services.ErrSMTPNotConfigured,
			want: services.ErrSMTPNotConfigured.Error(),
		},
		{
			name: "invalid_config",
			err:  fmt.Errorf("%w: invalid SMTP port", services.ErrSMTPInvalidConfig),
			want: fmt.Sprintf("%s: invalid SMTP port", services.ErrSMTPInvalidConfig),
		},
		{
			name: "too_many_recipients",
			err:  services.ErrTooManyRecipients,
			want: services.ErrTooManyRecipients.Error(),
		},
		{
			name: "invalid_recipient",
			err:  services.ErrInvalidRecipient,
			want: services.ErrInvalidRecipient.Error(),
		},
		{
			name: "auth_failed",
			err:  fmt.Errorf("%w: 535 bad creds", services.ErrSMTPAuthFailed),
			want: "SMTP authentication failed",
		},
		{
			name: "deadline_exceeded",
			err:  context.DeadlineExceeded,
			want: "SMTP connection timed out",
		},
		{
			name: "context_canceled",
			err:  context.Canceled,
			want: "SMTP request cancelled",
		},
		{
			name: "net_timeout",
			err:  timeoutNetError{},
			want: "SMTP connection timed out",
		},
		{
			name: "x509_unknown_authority",
			err:  x509.UnknownAuthorityError{},
			want: "TLS handshake failed with SMTP server",
		},
		{
			name: "x509_cert_invalid",
			err:  x509.CertificateInvalidError{},
			want: "TLS handshake failed with SMTP server",
		},
		{
			name: "x509_hostname_error",
			err:  x509.HostnameError{Host: "smtp.example.com"},
			want: "TLS handshake failed with SMTP server",
		},
		{
			name: "tls_record_header_error",
			err:  tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake"},
			want: "TLS handshake failed with SMTP server",
		},
		{
			name: "starttls_failed_prefix",
			err:  errors.New("STARTTLS failed: internal detail"),
			want: "STARTTLS negotiation failed",
		},
		{
			name: "ssl_failed_prefix",
			err:  errors.New("SSL connection failed: internal detail"),
			want: "SSL/TLS connection failed",
		},
		{
			name: "fallback",
			err:  errors.New("dial tcp 10.0.0.1:25: connection refused"),
			want: "fallback message",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, sanitizeSMTPError(tc.err, "fallback message"))
		})
	}
}
