package services

import (
	"bufio"
	"context"
	"crypto/tls"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/network"
)

func TestValidateSMTPHost(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr error
	}{
		{name: "hostname", input: " smtp.example.com ", want: "smtp.example.com"},
		{name: "ipv4", input: "203.0.113.10", want: "203.0.113.10"},
		{name: "ipv6 bare", input: "2001:db8::1", want: "2001:db8::1"},
		{name: "ipv6 bracketed", input: "[2001:db8::1]", want: "2001:db8::1"},
		{name: "empty", input: "   ", wantErr: ErrSMTPNotConfigured},
		{name: "contains space", input: "smtp example.com", wantErr: ErrSMTPInvalidConfig},
		{name: "contains crlf", input: "smtp.example.com\r\nQUIT", wantErr: ErrSMTPInvalidConfig},
		{name: "contains slash", input: "smtp.example.com/path", wantErr: ErrSMTPInvalidConfig},
		{name: "contains backslash", input: `smtp.example.com\foo`, wantErr: ErrSMTPInvalidConfig},
		{name: "contains at", input: "user@smtp.example.com", wantErr: ErrSMTPInvalidConfig},
		{name: "invalid bracketed host", input: "[smtp.example.com]", wantErr: ErrSMTPInvalidConfig},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ValidateSMTPHost(tc.input)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestNormalizeSMTPConfig_InvalidPortAndEncryption(t *testing.T) {
	t.Parallel()

	for _, port := range []int{-1, 0, 65536} {
		_, _, _, err := normalizeSMTPConfig(&SMTPConfig{Host: "smtp.example.com", Port: port, Encryption: "starttls"})
		require.ErrorIs(t, err, ErrSMTPInvalidConfig)
	}

	_, _, enc, err := normalizeSMTPConfig(&SMTPConfig{Host: "smtp.example.com", Port: 25, Encryption: ""})
	require.NoError(t, err)
	assert.Equal(t, "none", enc)

	_, _, _, err = normalizeSMTPConfig(&SMTPConfig{Host: "smtp.example.com", Port: 587, Encryption: "bogus"})
	require.ErrorIs(t, err, ErrSMTPInvalidConfig)
}

func TestMailService_BlocksAlwaysDisallowedAddresses(t *testing.T) {
	t.Parallel()

	hosts := []string{
		"127.0.0.1",
		"::1",
		"[::1]",
		"::ffff:127.0.0.1",
		"169.254.169.254",
		"169.254.1.10",
		"0.0.0.0",
		"100.100.100.200",
	}
	modes := []string{"ssl", "starttls", "none"}

	for _, privateOptIn := range []bool{false, true} {
		for _, host := range hosts {
			for _, mode := range modes {
				name := host + "/" + mode + "/private=" + strconv.FormatBool(privateOptIn)
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					db := setupMailTestDB(t)
					if privateOptIn {
						require.NoError(t, db.Create(&models.Setting{
							Key:      NotificationAllowPrivateDestinationsKey,
							Value:    "true",
							Type:     "bool",
							Category: "notifications",
						}).Error)
					}
					svc := NewMailService(db)
					svc.envAllowHTTP = false

					require.NoError(t, svc.SaveSMTPConfig(&SMTPConfig{
						Host:        host,
						Port:        2525,
						FromAddress: "sender@example.com",
						Encryption:  mode,
					}))

					connErr := svc.TestConnection()
					require.Error(t, connErr)
					assert.ErrorIs(t, connErr, ErrSMTPAddressBlocked)
					assert.ErrorIs(t, connErr, network.ErrBlockedAddress)
					assert.NotErrorIs(t, connErr, ErrSMTPPrivateDestinationDisabled)
					cleanHost := strings.Trim(host, "[]")
					assert.NotContains(t, connErr.Error(), cleanHost)
					assert.NotContains(t, connErr.Error(), "2525")

					sendErr := svc.SendEmail(context.Background(), []string{"recipient@example.com"}, "Subj", "Body")
					require.Error(t, sendErr)
					assert.ErrorIs(t, sendErr, ErrSMTPAddressBlocked)
					assert.ErrorIs(t, sendErr, network.ErrBlockedAddress)
					assert.NotErrorIs(t, sendErr, ErrSMTPPrivateDestinationDisabled)
					assert.NotContains(t, sendErr.Error(), cleanHost)
					assert.NotContains(t, sendErr.Error(), "2525")
				})
			}
		}
	}
}

func TestMailService_PrivateNetworkPolicyToggle(t *testing.T) {
	t.Parallel()

	privateHosts := []string{"10.0.0.5", "192.168.1.25", "fd00::1"}

	for _, host := range privateHosts {
		t.Run(host, func(t *testing.T) {
			t.Parallel()
			db := setupMailTestDB(t)
			svc := NewMailService(db)
			svc.envAllowHTTP = false

			require.NoError(t, svc.SaveSMTPConfig(&SMTPConfig{
				Host:        host,
				Port:        587,
				FromAddress: "sender@example.com",
				Encryption:  "starttls",
			}))

			err := svc.TestConnection()
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrSMTPPrivateDestinationDisabled)
			assert.ErrorIs(t, err, network.ErrBlockedAddress)
			assert.NotContains(t, err.Error(), host)
			assert.NotContains(t, err.Error(), "587")

			require.NoError(t, db.Create(&models.Setting{
				Key:      NotificationAllowPrivateDestinationsKey,
				Value:    "true",
				Type:     "bool",
				Category: "notifications",
			}).Error)

			dp := svc.dialPolicyFor(svc.addressPolicy())
			assert.True(t, dp.AllowRFC1918)
			assert.True(t, dp.AllowUniqueLocal)
			assert.False(t, dp.AllowLocalhost)
			assert.False(t, dp.Blocked(net.ParseIP(host)))
			assert.True(t, dp.Blocked(net.ParseIP("127.0.0.1")))
			assert.True(t, dp.Blocked(net.ParseIP("169.254.169.254")))
		})
	}
}

func TestMailService_TestConnection_UnknownEncryptionErrors(t *testing.T) {
	t.Parallel()

	db := setupMailTestDB(t)
	svc := NewMailService(db)
	require.NoError(t, svc.SaveSMTPConfig(&SMTPConfig{
		Host:        "smtp.example.com",
		Port:        587,
		FromAddress: "sender@example.com",
		Encryption:  "unknown",
	}))

	err := svc.TestConnection()
	require.ErrorIs(t, err, ErrSMTPInvalidConfig)
}

func TestMailService_ReservedPortGuardBlocksDial(t *testing.T) {
	t.Parallel()

	tlsConf, _ := newTestTLSConfig(t)
	addr, cleanup := startMockSMTPServer(t, tlsConf, false, false)
	defer cleanup()

	host, portStr, err := net.SplitHostPort(addr)
	require.NoError(t, err)
	port, err := strconv.Atoi(portStr)
	require.NoError(t, err)

	db := setupMailTestDB(t)
	svc := NewMailService(db)
	allowLoopbackForMailTest(svc)
	svc.reservedGuard.load = func(_ *gorm.DB) (map[int]struct{}, error) {
		return map[int]struct{}{port: {}}, nil
	}

	require.NoError(t, svc.SaveSMTPConfig(&SMTPConfig{
		Host:        host,
		Port:        port,
		FromAddress: "sender@example.com",
		Encryption:  "none",
	}))

	err = svc.TestConnection()
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrSMTPAddressBlocked)
	assert.ErrorIs(t, err, network.ErrBlockedAddress)
}

func TestMailService_SendEmail_NoneSuccess(t *testing.T) {
	t.Parallel()

	tlsConf, _ := newTestTLSConfig(t)
	addr, cleanup := startMockSMTPServer(t, tlsConf, false, false)
	defer cleanup()

	host, portStr, err := net.SplitHostPort(addr)
	require.NoError(t, err)
	port, err := strconv.Atoi(portStr)
	require.NoError(t, err)

	db := setupMailTestDB(t)
	svc := NewMailService(db)
	allowLoopbackForMailTest(svc)
	require.NoError(t, svc.SaveSMTPConfig(&SMTPConfig{
		Host:        host,
		Port:        port,
		FromAddress: "sender@example.com",
		Encryption:  "none",
	}))

	require.NoError(t, svc.SendEmail(context.Background(), []string{"recipient@example.com"}, "Plain", "Body"))
}

func TestMailService_TestConnection_SSLChecksAuth(t *testing.T) {
	t.Parallel()

	tlsConf := newTestTLSConfigShared(t)
	trustTestCertificate(t, nil)

	ln, err := tls.Listen("tcp", "127.0.0.1:0", tlsConf)
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()

	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = conn.Write([]byte("220 localhost ESMTP\r\n"))
		reader := bufio.NewReader(conn)
		for {
			line, readErr := reader.ReadString('\n')
			if readErr != nil {
				return
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"):
				_, _ = conn.Write([]byte("250-localhost\r\n250 AUTH PLAIN\r\n"))
			case strings.HasPrefix(cmd, "AUTH"):
				_, _ = conn.Write([]byte("535 Authentication credentials invalid\r\n"))
			case cmd == "*":
				_, _ = conn.Write([]byte("501 Authentication cancelled\r\n"))
			case strings.HasPrefix(cmd, "QUIT"):
				_, _ = conn.Write([]byte("221 Bye\r\n"))
				return
			default:
				_, _ = conn.Write([]byte("250 OK\r\n"))
			}
		}
	}()

	host, portStr, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)
	port, err := strconv.Atoi(portStr)
	require.NoError(t, err)

	db := setupMailTestDB(t)
	svc := NewMailService(db)
	allowLoopbackForMailTest(svc)
	require.NoError(t, svc.SaveSMTPConfig(&SMTPConfig{
		Host:        host,
		Port:        port,
		Username:    "user",
		Password:    "wrong",
		FromAddress: "sender@example.com",
		Encryption:  "ssl",
	}))

	err = svc.TestConnection()
	require.ErrorIs(t, err, ErrSMTPAuthFailed)
}

func TestMailService_TestConnection_RespectsContextDeadline(t *testing.T) {
	t.Parallel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()

	accepted := make(chan net.Conn, 1)
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr == nil {
			accepted <- conn
		}
	}()
	defer func() {
		select {
		case conn := <-accepted:
			_ = conn.Close()
		default:
		}
	}()

	host, portStr, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)
	port, err := strconv.Atoi(portStr)
	require.NoError(t, err)

	db := setupMailTestDB(t)
	svc := NewMailService(db)
	svc.exactAllow = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("127.0.0.1")} }
	require.NoError(t, svc.SaveSMTPConfig(&SMTPConfig{
		Host:        host,
		Port:        port,
		FromAddress: "sender@example.com",
		Encryption:  "none",
	}))

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	start := time.Now()
	err = svc.testConnection(ctx)
	elapsed := time.Since(start)
	require.Error(t, err)
	assert.Less(t, elapsed, 2*time.Second)
}

func TestReadBoolSetting_NilDB(t *testing.T) {
	t.Parallel()

	got, err := readBoolSetting(nil, NotificationAllowPrivateDestinationsKey, false)
	require.NoError(t, err)
	assert.False(t, got)
}
