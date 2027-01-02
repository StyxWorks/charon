package services

import (
	"bytes"
	"context"
	"crypto/tls"
	"embed"
	"errors"
	"fmt"
	"html"
	"html/template"
	"mime"
	"net"
	"net/mail"
	"net/netip"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/styxworks/charon/backend/internal/crypto"
	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/network"
	"github.com/styxworks/charon/backend/internal/util"
	"gorm.io/gorm"
)

var errEmailHeaderInjection = errors.New("email header value contains CR/LF")

var errInvalidBaseURLForInvite = errors.New("baseURL must start with http:// or https:// and cannot include path components")

// ErrTooManyRecipients is returned when the recipient list exceeds the maximum allowed.
var ErrTooManyRecipients = errors.New("too many recipients: maximum is 20")

// ErrInvalidRecipient is returned when a recipient address fails RFC 5322 validation.
var ErrInvalidRecipient = errors.New("invalid recipient address")

// ErrSMTPNotConfigured is returned when SMTP host configuration is missing.
var ErrSMTPNotConfigured = errors.New("SMTP not configured")

// ErrSMTPInvalidConfig is returned when saved or submitted SMTP settings are invalid.
var ErrSMTPInvalidConfig = errors.New("invalid SMTP configuration")

// ErrSMTPAddressBlocked is returned when the configured SMTP destination is refused by outbound address policy.
var ErrSMTPAddressBlocked = errors.New("SMTP server address is not allowed")

// ErrSMTPPrivateDestinationDisabled is returned when an SMTP destination is refused only because it resolves
// to a private network address and the private-network opt-in is off.
var ErrSMTPPrivateDestinationDisabled = errors.New("SMTP server is on a private network and private destinations are off")

// ErrSMTPAuthFailed is returned when SMTP authentication fails.
var ErrSMTPAuthFailed = errors.New("authentication failed")

const (
	smtpDialTimeout    = 10 * time.Second
	smtpSessionTimeout = 30 * time.Second
)

//go:embed templates/*
var emailTemplates embed.FS

type EmailTemplateData struct {
	EventType  string
	Title      string
	Message    string
	Timestamp  string
	SourceIP   string
	Domain     string
	ExpiryDate string
	HostName   string
	StatusCode string
	Content    template.HTML
}

// MailServiceInterface allows mocking MailService in tests.
type MailServiceInterface interface {
	IsConfigured() bool
	SendEmail(ctx context.Context, to []string, subject, htmlBody string) error
	RenderNotificationEmail(templateName string, data EmailTemplateData) (string, error)
}

// validateEmailRecipients validates a list of email recipients.
// It rejects lists exceeding 20, addresses containing CR/LF, and addresses failing RFC 5322 parsing.
func validateEmailRecipients(recipients []string) error {
	if len(recipients) > 20 {
		return ErrTooManyRecipients
	}
	for _, r := range recipients {
		if strings.ContainsAny(r, "\r\n") {
			return fmt.Errorf("%w: %s", ErrInvalidRecipient, r)
		}
		if _, err := mail.ParseAddress(r); err != nil {
			return fmt.Errorf("%w: %s", ErrInvalidRecipient, r)
		}
	}
	return nil
}

// encodeSubject encodes the email subject line using MIME Q-encoding (RFC 2047).
// It trims whitespace and rejects any CR/LF characters to prevent header injection.
func encodeSubject(subject string) (string, error) {
	subject = strings.TrimSpace(subject)
	if err := rejectCRLF(subject); err != nil {
		return "", err
	}
	// Use MIME Q-encoding for UTF-8 subject lines
	return mime.QEncoding.Encode("utf-8", subject), nil
}

// toHeaderUndisclosedRecipients returns the RFC 5322 header value for undisclosed recipients.
// This prevents request-derived email addresses from appearing in message headers (CodeQL go/email-injection).
func toHeaderUndisclosedRecipients() string {
	return "undisclosed-recipients:;"
}

type emailHeaderName string

const (
	headerFrom    emailHeaderName = "From"
	headerTo      emailHeaderName = "To"
	headerReplyTo emailHeaderName = "Reply-To"
	headerSubject emailHeaderName = "Subject"
)

func rejectCRLF(value string) error {
	if strings.ContainsAny(value, "\r\n") {
		return errEmailHeaderInjection
	}
	return nil
}

// sanitizeSMTPAddress strips CR and LF characters to prevent email header injection.
// This is a defense-in-depth layer; upstream validation (rejectCRLF, net/mail.ParseAddress)
// should reject any address containing these characters before reaching this point.
func sanitizeSMTPAddress(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", "")
}

func normalizeBaseURLForInvite(raw string) (string, error) {
	if raw == "" {
		return "", errInvalidBaseURLForInvite
	}
	if err := rejectCRLF(raw); err != nil {
		return "", errInvalidBaseURLForInvite
	}

	// Remember if URL had trailing slash before parsing
	hadTrailingSlash := strings.HasSuffix(raw, "/")

	parsed, err := url.Parse(raw)
	if err != nil {
		return "", errInvalidBaseURLForInvite
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", errInvalidBaseURLForInvite
	}
	if parsed.Host == "" {
		return "", errInvalidBaseURLForInvite
	}

	// Normalize path: remove trailing slash if present
	normalizedPath := strings.TrimSuffix(parsed.Path, "/")

	// Allow paths only if the original URL had a trailing slash
	// Otherwise, only allow empty path or "/" (base URLs)
	if !hadTrailingSlash && normalizedPath != "" && normalizedPath != "/" {
		return "", errInvalidBaseURLForInvite
	}

	if parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil {
		return "", errInvalidBaseURLForInvite
	}

	// Rebuild from validated components with normalized path (no trailing slash)
	return (&url.URL{Scheme: parsed.Scheme, Host: parsed.Host, Path: normalizedPath}).String(), nil
}

// SMTPConfig holds the SMTP server configuration.
type SMTPConfig struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	FromAddress string `json:"from_address"`
	Encryption  string `json:"encryption"` // "none", "ssl", "starttls"
}

// MailService handles sending emails via SMTP.
type MailService struct {
	db *gorm.DB
	// secrets seals and opens the stored SMTP password. Nil when no encryption key is configured.
	secrets       crypto.VersionedCipher
	envAllowHTTP  bool
	reservedGuard *ReservedListenerGuard
	// exactAllow is a test-only per-instance seam for local listener tests; nil in production.
	exactAllow func() []netip.Addr
	// lookupIP is a test-only per-instance seam for DNS resolution tests; nil in production.
	lookupIP func(ctx context.Context, host string) ([]netip.Addr, error)
}

// MailServiceOption configures a MailService at construction time.
type MailServiceOption func(*MailService)

// WithMailSecretCipher sets the cipher used for the stored SMTP password. Without it
// the password is kept as entered.
func WithMailSecretCipher(c crypto.VersionedCipher) MailServiceOption {
	return func(s *MailService) {
		s.secrets = c
	}
}

// NewMailService creates a new mail service instance.
func NewMailService(db *gorm.DB, opts ...MailServiceOption) *MailService {
	s := &MailService{
		db:           db,
		envAllowHTTP: resolveNotifyAllowHTTP(),
	}
	if db != nil {
		s.reservedGuard = NewReservedListenerGuard(db)
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *MailService) RenderNotificationEmail(templateName string, data EmailTemplateData) (string, error) {
	contentBytes, err := emailTemplates.ReadFile("templates/" + templateName)
	if err != nil {
		return "", fmt.Errorf("template %q not found: %w", templateName, err)
	}

	baseBytes, err := emailTemplates.ReadFile("templates/email_base.html")
	if err != nil {
		return "", fmt.Errorf("base template not found: %w", err)
	}

	contentTmpl, err := template.New(templateName).Funcs(emailTemplateFuncs).Parse(string(contentBytes))
	if err != nil {
		return "", fmt.Errorf("failed to parse template %q: %w", templateName, err)
	}

	var contentBuf bytes.Buffer
	err = contentTmpl.Execute(&contentBuf, data)
	if err != nil {
		return "", fmt.Errorf("failed to render template %q: %w", templateName, err)
	}

	// html/template.Execute already escapes all EmailTemplateData fields; the
	// template.HTML cast here prevents double-escaping in the outer layout template.
	// #nosec G203 -- html/template.Execute auto-escapes all EmailTemplateData fields; this cast prevents double-escaping in the outer layout.
	data.Content = template.HTML(contentBuf.String()) //nolint:gosec // see above

	baseTmpl, err := template.New("email_base.html").Parse(string(baseBytes))
	if err != nil {
		return "", fmt.Errorf("failed to parse base template: %w", err)
	}

	var baseBuf bytes.Buffer
	err = baseTmpl.Execute(&baseBuf, data)
	if err != nil {
		return "", fmt.Errorf("failed to render base template: %w", err)
	}

	return baseBuf.String(), nil
}

// GetSMTPConfig retrieves SMTP settings from the database.
func (s *MailService) GetSMTPConfig() (*SMTPConfig, error) {
	var settings []models.Setting
	if err := s.db.Where("category = ?", "smtp").Find(&settings).Error; err != nil {
		return nil, fmt.Errorf("failed to load SMTP settings: %w", err)
	}

	config := &SMTPConfig{
		Port:       587, // Default port
		Encryption: "starttls",
	}

	var encryptedPassword, legacyPassword string
	for _, setting := range settings {
		switch setting.Key {
		case "smtp_host":
			config.Host = setting.Value
		case "smtp_port":
			if _, err := fmt.Sscanf(setting.Value, "%d", &config.Port); err != nil {
				config.Port = 587
			}
		case "smtp_username":
			config.Username = setting.Value
		case SettingKeySMTPPasswordEnc:
			encryptedPassword = setting.Value
		case SettingKeySMTPPassword:
			legacyPassword = setting.Value
		case "smtp_from_address":
			config.FromAddress = setting.Value
		case "smtp_encryption":
			config.Encryption = setting.Value
		}
	}

	// The settings rows carry no key version, so the ciphertext is tried against every loaded key.
	password, err := openValue(s.secrets, sealedValue{Cipher: encryptedPassword, Legacy: legacyPassword})
	if err != nil {
		return nil, fmt.Errorf("failed to open SMTP password: %w", err)
	}
	config.Password = password

	return config, nil
}

// Settings keys of the SMTP password. The value as entered is kept under SettingKeySMTPPassword
// when no encryption key is configured; otherwise its ciphertext is kept under
// SettingKeySMTPPasswordEnc and the value as entered is removed.
const (
	SettingKeySMTPPassword    = "smtp_password"
	SettingKeySMTPPasswordEnc = "smtp_password_enc"
)

// SaveSMTPConfig saves SMTP settings to the database using a transaction.
func (s *MailService) SaveSMTPConfig(config *SMTPConfig) error {
	settings := map[string]string{
		"smtp_host":         config.Host,
		"smtp_port":         fmt.Sprintf("%d", config.Port),
		"smtp_username":     config.Username,
		"smtp_from_address": config.FromAddress,
		"smtp_encryption":   config.Encryption,
	}
	passwordKey, passwordValue, staleKey, err := s.smtpPasswordRow(config.Password)
	if err != nil {
		return err
	}

	return s.db.Transaction(func(tx *gorm.DB) error {
		for key, value := range settings {
			if err := upsertSMTPSetting(tx, key, value); err != nil {
				return err
			}
		}
		if err := upsertSMTPSetting(tx, passwordKey, passwordValue); err != nil {
			return err
		}
		if err := tx.Where("key = ?", staleKey).Delete(&models.Setting{}).Error; err != nil {
			return fmt.Errorf("failed to remove setting %s: %w", staleKey, err)
		}
		return nil
	})
}

// smtpPasswordRow returns the settings row that holds the password and the row that must not
// hold it, for the current key configuration.
func (s *MailService) smtpPasswordRow(password string) (key, value, stale string, err error) {
	if s.secrets == nil {
		return SettingKeySMTPPassword, password, SettingKeySMTPPasswordEnc, nil
	}
	sealed, err := sealValue(s.secrets, password)
	if err != nil {
		return "", "", "", fmt.Errorf("failed to seal SMTP password: %w", err)
	}
	return SettingKeySMTPPasswordEnc, sealed.Cipher, SettingKeySMTPPassword, nil
}

// upsertSMTPSetting creates or updates one SMTP settings row within tx.
func upsertSMTPSetting(tx *gorm.DB, key, value string) error {
	var existing models.Setting
	result := tx.Where("key = ?", key).First(&existing)

	switch result.Error {
	case gorm.ErrRecordNotFound:
		setting := models.Setting{
			Key:      key,
			Value:    value,
			Type:     "string",
			Category: "smtp",
		}
		if err := tx.Create(&setting).Error; err != nil {
			return fmt.Errorf("failed to create setting %s: %w", key, err)
		}
	case nil:
		existing.Value = value
		existing.Category = "smtp"
		if err := tx.Save(&existing).Error; err != nil {
			return fmt.Errorf("failed to update setting %s: %w", key, err)
		}
	default:
		return fmt.Errorf("failed to query setting %s: %w", key, result.Error)
	}
	return nil
}

// IsConfigured returns true if SMTP is properly configured.
func (s *MailService) IsConfigured() bool {
	config, err := s.GetSMTPConfig()
	if err != nil {
		return false
	}
	return config.Host != "" && config.FromAddress != ""
}

// ValidateSMTPHost validates and normalizes an SMTP host name or IP literal.
// Matched brackets around a valid IPv6 literal are stripped so net.JoinHostPort
// and TLS ServerName receive the canonical address form.
func ValidateSMTPHost(raw string) (string, error) {
	host := strings.TrimSpace(raw)
	if host == "" {
		return "", ErrSMTPNotConfigured
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		inner := host[1 : len(host)-1]
		if net.ParseIP(inner) == nil {
			return "", fmt.Errorf("%w: invalid SMTP host", ErrSMTPInvalidConfig)
		}
		return inner, nil
	}
	for _, r := range host {
		if r <= 0x20 || r == 0x7f || r == '/' || r == '\\' || r == '@' {
			return "", fmt.Errorf("%w: invalid SMTP host", ErrSMTPInvalidConfig)
		}
	}
	return host, nil
}

func normalizeSMTPConfig(config *SMTPConfig) (host string, port int, encryption string, err error) {
	host, err = ValidateSMTPHost(config.Host)
	if err != nil {
		return "", 0, "", err
	}
	if config.Port < 1 || config.Port > 65535 {
		return "", 0, "", fmt.Errorf("%w: invalid SMTP port", ErrSMTPInvalidConfig)
	}
	switch config.Encryption {
	case "ssl", "starttls", "none":
		encryption = config.Encryption
	case "":
		encryption = "none"
	default:
		return "", 0, "", fmt.Errorf("%w: unsupported SMTP encryption mode", ErrSMTPInvalidConfig)
	}
	return host, config.Port, encryption, nil
}

func (s *MailService) privateDestinationsAllowed() bool {
	if s.db == nil {
		return false
	}
	allow, _ := readBoolSetting(s.db, NotificationAllowPrivateDestinationsKey, false)
	return allow
}

func (s *MailService) addressPolicy() notifyAddressPolicy {
	return resolveNotifyAddressPolicy(s.envAllowHTTP, true, s.privateDestinationsAllowed())
}

func (s *MailService) dialPolicyFor(policy notifyAddressPolicy) network.AddressPolicy {
	dp := policy.dialPolicy()
	if s.exactAllow != nil {
		extra := s.exactAllow()
		combined := make([]netip.Addr, 0, len(dp.AllowExact)+len(extra))
		combined = append(combined, dp.AllowExact...)
		combined = append(combined, extra...)
		dp.AllowExact = combined
	}
	return dp
}

func (s *MailService) dialGuards() []network.DialGuard {
	if s.reservedGuard == nil {
		return nil
	}
	return []network.DialGuard{s.reservedGuard.Check}
}

func (s *MailService) dialSMTPConn(ctx context.Context, host string, port int, policy notifyAddressPolicy) (net.Conn, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := network.NewGuardedDialer(
		smtpDialTimeout,
		func() network.AddressPolicy { return s.dialPolicyFor(policy) },
		s.dialGuards()...,
	)
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		if errors.Is(err, network.ErrBlockedAddress) {
			return nil, s.classifyBlockedSMTPAddress(ctx, host, port, policy)
		}
		return nil, err
	}
	return conn, nil
}

func (s *MailService) classifyBlockedSMTPAddress(ctx context.Context, host string, port int, policy notifyAddressPolicy) error {
	if !policy.privateNetworks && s.blockedOnlyByPrivatePolicy(ctx, host, port, policy) {
		return fmt.Errorf("%w: %w", ErrSMTPPrivateDestinationDisabled, network.ErrBlockedAddress)
	}
	return fmt.Errorf("%w: %w", ErrSMTPAddressBlocked, network.ErrBlockedAddress)
}

func (s *MailService) blockedOnlyByPrivatePolicy(ctx context.Context, host string, port int, current notifyAddressPolicy) bool {
	if port < 1 || port > 65535 {
		return false
	}
	widened := current
	widened.privateNetworks = true
	currentDial := s.dialPolicyFor(current)
	widenedDial := s.dialPolicyFor(widened)
	guards := s.dialGuards()
	portNum := uint16(port)

	if addr, err := netip.ParseAddr(host); err == nil {
		dest := netip.AddrPortFrom(addr, portNum)
		return network.CheckDestination(dest, currentDial, guards...) != nil &&
			network.CheckDestination(dest, widenedDial, guards...) == nil
	}

	lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	lookup := s.lookupIP
	if lookup == nil {
		lookup = func(ctx context.Context, h string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", h)
		}
	}
	addrs, err := lookup(lookupCtx, host)
	if err != nil || len(addrs) == 0 {
		return false
	}

	var allowedWithWidened bool
	for _, addr := range addrs {
		dest := netip.AddrPortFrom(addr, portNum)
		if network.CheckDestination(dest, currentDial, guards...) == nil {
			return false
		}
		if network.CheckDestination(dest, widenedDial, guards...) == nil {
			allowedWithWidened = true
		}
	}
	return allowedWithWidened
}

func smtpConnectErrorPrefix(encryption string) string {
	if encryption == "ssl" {
		return "SSL connection failed"
	}
	return "SMTP connection failed"
}

func closeSMTPConn(conn net.Conn) {
	if err := conn.Close(); err != nil {
		logger.Log().WithError(err).Warn("failed to close smtp conn")
	}
}

func closeSMTPClient(client *smtp.Client) {
	if err := client.Close(); err != nil {
		logger.Log().WithError(err).Warn("failed to close smtp client")
	}
}

func (s *MailService) openSMTPClient(ctx context.Context, host string, port int, encryption string) (*smtp.Client, func(), error) {
	prefix := smtpConnectErrorPrefix(encryption)
	conn, err := s.dialSMTPConn(ctx, host, port, s.addressPolicy())
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", prefix, err)
	}

	deadline := time.Now().Add(smtpSessionTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	if deadlineErr := conn.SetDeadline(deadline); deadlineErr != nil {
		closeSMTPConn(conn)
		return nil, nil, fmt.Errorf("%s: %w", prefix, deadlineErr)
	}
	rawConn := conn
	stopCancel := context.AfterFunc(ctx, func() {
		_ = rawConn.SetDeadline(time.Now())
	})

	if encryption == "ssl" {
		tlsConn := tls.Client(conn, &tls.Config{
			ServerName: host,
			MinVersion: tls.VersionTLS12,
		})
		if handshakeErr := tlsConn.HandshakeContext(ctx); handshakeErr != nil {
			stopCancel()
			closeSMTPConn(tlsConn)
			return nil, nil, fmt.Errorf("SSL connection failed: %w", handshakeErr)
		}
		conn = tlsConn
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		stopCancel()
		closeSMTPConn(conn)
		return nil, nil, fmt.Errorf("%s: %w", prefix, err)
	}

	if encryption == "starttls" {
		tlsConfig := &tls.Config{
			ServerName: host,
			MinVersion: tls.VersionTLS12,
		}
		if err := client.StartTLS(tlsConfig); err != nil {
			stopCancel()
			closeSMTPClient(client)
			return nil, nil, fmt.Errorf("STARTTLS failed: %w", err)
		}
	}

	cleanup := func() {
		stopCancel()
		closeSMTPClient(client)
	}
	return client, cleanup, nil
}

// TestConnection tests the SMTP connection without sending an email.
func (s *MailService) TestConnection() error {
	return s.testConnection(context.Background())
}

func (s *MailService) testConnection(ctx context.Context) error {
	config, err := s.GetSMTPConfig()
	if err != nil {
		return err
	}

	host, port, encryption, err := normalizeSMTPConfig(config)
	if err != nil {
		return err
	}

	testCtx, cancel := context.WithTimeout(ctx, smtpSessionTimeout)
	defer cancel()

	client, cleanup, err := s.openSMTPClient(testCtx, host, port, encryption)
	if err != nil {
		return err
	}
	defer cleanup()

	// Try authentication if credentials are provided
	if config.Username != "" && config.Password != "" {
		auth := smtp.PlainAuth("", config.Username, config.Password, host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("%w: %w", ErrSMTPAuthFailed, err)
		}
	}

	return nil
}

// SendEmail sends an email using the configured SMTP settings to each recipient.
// One email is sent per recipient (no BCC). The context is checked between sends.
func (s *MailService) SendEmail(ctx context.Context, to []string, subject, htmlBody string) error {
	if err := validateEmailRecipients(to); err != nil {
		return err
	}

	config, err := s.GetSMTPConfig()
	if err != nil {
		return err
	}

	host, port, encryption, err := normalizeSMTPConfig(config)
	if err != nil {
		return err
	}

	// Validate and encode subject once for all recipients
	encodedSubject, err := encodeSubject(subject)
	if err != nil {
		return fmt.Errorf("invalid subject: %w", err)
	}

	fromAddr, err := parseEmailAddressForHeader(headerFrom, config.FromAddress)
	if err != nil {
		return fmt.Errorf("invalid from address: %w", err)
	}

	fromEnvelope := fromAddr.Address
	if err := rejectCRLF(fromEnvelope); err != nil {
		return fmt.Errorf("invalid from address: %w", err)
	}

	var auth smtp.Auth
	if config.Username != "" && config.Password != "" {
		auth = smtp.PlainAuth("", config.Username, config.Password, host)
	}

	htmlBody = sanitizeEmailContent(htmlBody)

	for _, recipient := range to {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("context cancelled: %w", err)
		}

		toAddr, err := parseEmailAddressForHeader(headerTo, recipient)
		if err != nil {
			return fmt.Errorf("invalid recipient address: %w", err)
		}

		// Build the email message (headers are validated and formatted)
		// Note: toAddr is only used for SMTP envelope; message headers use undisclosed recipients
		msg, err := s.buildEmail(fromAddr, toAddr, nil, encodedSubject, htmlBody)
		if err != nil {
			return err
		}

		// Re-parse using mail.ParseAddress directly; CodeQL models the result (index 0)
		// of net/mail.ParseAddress as a sanitized value, breaking the taint chain from
		// the original recipient input through to the SMTP envelope address.
		parsedEnvAddr, parsedEnvErr := mail.ParseAddress(toAddr.Address)
		if parsedEnvErr != nil {
			return fmt.Errorf("invalid recipient address: %w", parsedEnvErr)
		}
		toEnvelope := parsedEnvAddr.Address

		if err := s.sendMessage(ctx, host, port, encryption, auth, fromEnvelope, toEnvelope, msg); err != nil {
			return err
		}
	}

	return nil
}

// buildEmail constructs a properly formatted email message with validated headers.
//
// Security note:
// - Rejects CR/LF in header values to prevent email header injection (CWE-93).
// - Uses undisclosed recipients in To: header to prevent request-derived data in message headers (CodeQL go/email-injection).
// - toAddr parameter is only for SMTP envelope validation; actual recipients are in SMTP RCPT TO command.
// - Uses net/mail parsing/formatting for address headers.
// - Body is dot-stuffed once, by the net/smtp DATA writer that sends it.
func (s *MailService) buildEmail(fromAddr, toAddr, replyToAddr *mail.Address, subject, htmlBody string) ([]byte, error) {
	if fromAddr == nil {
		return nil, errors.New("from address is required")
	}
	if toAddr == nil {
		return nil, errors.New("to address is required")
	}
	if strings.ContainsAny(subject, "\r\n") {
		return nil, fmt.Errorf("invalid subject: %w", errEmailHeaderInjection)
	}

	fromHeader, err := formatEmailAddressForHeader(headerFrom, fromAddr)
	if err != nil {
		return nil, fmt.Errorf("invalid from address: %w", err)
	}
	// Use undisclosed recipients instead of request-derived email (CodeQL go/email-injection remediation)
	toHeader := toHeaderUndisclosedRecipients()

	var replyToHeader string
	if replyToAddr != nil {
		replyToHeader, err = formatEmailAddressForHeader(headerReplyTo, replyToAddr)
		if err != nil {
			return nil, fmt.Errorf("invalid reply-to address: %w", err)
		}
	}

	var msg bytes.Buffer
	if err := writeEmailHeader(&msg, headerFrom, fromHeader); err != nil {
		return nil, err
	}
	if err := writeEmailHeader(&msg, headerTo, toHeader); err != nil {
		return nil, err
	}
	if replyToHeader != "" {
		if err := writeEmailHeader(&msg, headerReplyTo, replyToHeader); err != nil {
			return nil, err
		}
	}
	if err := writeEmailHeader(&msg, headerSubject, subject); err != nil {
		return nil, err
	}
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/html; charset=UTF-8\r\n")
	msg.WriteString("\r\n")

	// The SMTP DATA writer in net/smtp applies RFC 5321 dot-stuffing to this body, so it is written as it is.
	msg.WriteString(htmlBody)

	return msg.Bytes(), nil
}

func parseEmailAddressForHeader(_ emailHeaderName, raw string) (*mail.Address, error) {
	if raw == "" {
		return nil, errors.New("email address is empty")
	}
	if strings.ContainsAny(raw, "\r\n") {
		return nil, errEmailHeaderInjection
	}
	addr, err := mail.ParseAddress(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid email address: %w", err)
	}
	if strings.ContainsAny(addr.String(), "\r\n") {
		return nil, errEmailHeaderInjection
	}
	return addr, nil
}

func formatEmailAddressForHeader(_ emailHeaderName, addr *mail.Address) (string, error) {
	if addr == nil {
		return "", errors.New("email address is nil")
	}
	// Check the name field directly before encoding (CodeQL go/email-injection)
	// net/mail.Address.String() MIME-encodes special chars, but we reject them upfront
	if strings.ContainsAny(addr.Name, "\r\n") {
		return "", errEmailHeaderInjection
	}
	formatted := addr.String()
	if strings.ContainsAny(formatted, "\r\n") {
		return "", errEmailHeaderInjection
	}
	return formatted, nil
}

func writeEmailHeader(buf *bytes.Buffer, header emailHeaderName, value string) error {
	if strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("invalid %s header: %w", header, errEmailHeaderInjection)
	}
	buf.WriteString(string(header))
	buf.WriteString(": ")
	buf.WriteString(value)
	buf.WriteString("\r\n")
	return nil
}

// sanitizeEmailContent strips ASCII control characters from an HTML body string
// before it is passed to buildEmail. This prevents CR/LF injection in the DATA
// command even if a caller omits sanitization, and removes other control chars
// that have no valid use in an HTML email body.
func sanitizeEmailContent(body string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7F {
			return -1
		}
		return r
	}, body)
}

func (s *MailService) sendMessage(ctx context.Context, host string, port int, encryption string, auth smtp.Auth, fromEnvelope, toEnvelope string, msg []byte) error {
	sendCtx, cancel := context.WithTimeout(ctx, smtpSessionTimeout)
	defer cancel()

	client, cleanup, err := s.openSMTPClient(sendCtx, host, port, encryption)
	if err != nil {
		return err
	}
	defer cleanup()

	if auth != nil {
		if authErr := client.Auth(auth); authErr != nil {
			return fmt.Errorf("%w: %w", ErrSMTPAuthFailed, authErr)
		}
	}

	if mailErr := client.Mail(fromEnvelope); mailErr != nil {
		return fmt.Errorf("MAIL FROM failed: %w", mailErr)
	}

	if rcptErr := client.Rcpt(sanitizeSMTPAddress(toEnvelope)); rcptErr != nil {
		return fmt.Errorf("RCPT TO failed: %w", rcptErr)
	}

	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("DATA failed: %w", err)
	}

	if _, writeErr := w.Write(msg); writeErr != nil {
		return fmt.Errorf("failed to write message: %w", writeErr)
	}

	if err := w.Close(); err != nil {
		return fmt.Errorf("failed to close data writer: %w", err)
	}

	return client.Quit()
}

func parseLegacySMTPAddr(addr string, config *SMTPConfig) (host string, port int, err error) {
	rawHost, portStr, splitErr := net.SplitHostPort(addr)
	if splitErr != nil {
		return "", 0, fmt.Errorf("%w: invalid SMTP host", ErrSMTPInvalidConfig)
	}
	port, err = strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("%w: invalid SMTP port", ErrSMTPInvalidConfig)
	}
	if config != nil && strings.TrimSpace(config.Host) != "" {
		host, err = ValidateSMTPHost(config.Host)
		if err != nil {
			return "", 0, err
		}
		return host, port, nil
	}
	host, err = ValidateSMTPHost(rawHost)
	if err != nil {
		return "", 0, err
	}
	return host, port, nil
}

// sendSSL sends email using direct SSL/TLS connection.
func (s *MailService) sendSSL(addr string, config *SMTPConfig, auth smtp.Auth, fromEnvelope, toEnvelope string, msg []byte) error {
	host, port, err := parseLegacySMTPAddr(addr, config)
	if err != nil {
		return fmt.Errorf("SSL connection failed: %w", err)
	}
	return s.sendMessage(context.Background(), host, port, "ssl", auth, fromEnvelope, toEnvelope, msg)
}

// sendSTARTTLS sends email using STARTTLS.
func (s *MailService) sendSTARTTLS(addr string, config *SMTPConfig, auth smtp.Auth, fromEnvelope, toEnvelope string, msg []byte) error {
	host, port, err := parseLegacySMTPAddr(addr, config)
	if err != nil {
		return fmt.Errorf("SMTP connection failed: %w", err)
	}
	return s.sendMessage(context.Background(), host, port, "starttls", auth, fromEnvelope, toEnvelope, msg)
}

// SendInvite sends an invitation email to a new user.
func (s *MailService) SendInvite(email, inviteToken, appName, baseURL string) error {
	if _, err := parseEmailAddressForHeader(headerTo, email); err != nil {
		return fmt.Errorf("invalid email address: %w", err)
	}

	appName = strings.TrimSpace(appName)
	if appName == "" {
		appName = "Application"
	}
	// Validate appName to prevent CRLF injection in subject line (CodeQL go/email-injection)
	if err := rejectCRLF(appName); err != nil {
		return fmt.Errorf("invalid app name: %w", err)
	}

	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return errors.New("baseURL cannot be empty")
	}

	normalizedBaseURL, err := normalizeBaseURLForInvite(baseURL)
	if err != nil {
		return err
	}
	baseURL = normalizedBaseURL

	inviteURL := fmt.Sprintf("%s/accept-invite?token=%s", strings.TrimSuffix(baseURL, "/"), inviteToken)

	tmpl := `
<!DOCTYPE html>
<html>
<head>
    <meta charset="UTF-8">
    <title>You've been invited to {{.AppName}}</title>
</head>
<body style="font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif; line-height: 1.6; color: #333; max-width: 600px; margin: 0 auto; padding: 20px;">
    <div style="background: linear-gradient(135deg, #667eea 0%, #764ba2 100%); padding: 30px; border-radius: 10px 10px 0 0; text-align: center;">
        <h1 style="color: white; margin: 0;">{{.AppName}}</h1>
    </div>
    <div style="background: #f9f9f9; padding: 30px; border-radius: 0 0 10px 10px; border: 1px solid #e0e0e0; border-top: none;">
        <h2 style="margin-top: 0;">You've Been Invited!</h2>
        <p>You've been invited to join <strong>{{.AppName}}</strong>. Click the button below to set up your account:</p>
        <div style="text-align: center; margin: 30px 0;">
            <a href="{{.InviteURL}}" style="background: linear-gradient(135deg, #667eea 0%, #764ba2 100%); color: white; padding: 15px 30px; text-decoration: none; border-radius: 5px; font-weight: bold; display: inline-block;">Accept Invitation</a>
        </div>
        <p style="color: #666; font-size: 14px;">This invitation link will expire in 48 hours.</p>
        <p style="color: #666; font-size: 14px;">If you didn't expect this invitation, you can safely ignore this email.</p>
        <hr style="border: none; border-top: 1px solid #e0e0e0; margin: 20px 0;">
        <p style="color: #999; font-size: 12px;">If the button doesn't work, copy and paste this link into your browser:<br>
        <a href="{{.InviteURL}}" style="color: #667eea;">{{.InviteURL}}</a></p>
    </div>
</body>
</html>
`

	t, err := template.New("invite").Parse(tmpl)
	if err != nil {
		return fmt.Errorf("failed to parse email template: %w", err)
	}

	var body bytes.Buffer
	data := map[string]string{
		"AppName":   appName,
		"InviteURL": inviteURL,
	}

	if err := t.Execute(&body, data); err != nil {
		return fmt.Errorf("failed to execute email template: %w", err)
	}

	subject := fmt.Sprintf("You've been invited to %s", appName)

	logger.Log().WithField("email", util.SanitizeForLog(email)).Info("Sending invite email")
	// SendEmail will validate and encode the subject
	return s.SendEmail(context.Background(), []string{email}, subject, body.String())
}

// Compile-time assertion: MailService must satisfy MailServiceInterface.
var _ MailServiceInterface = (*MailService)(nil)

// emailTemplateFuncs are the template functions the branded email templates use.
var emailTemplateFuncs = template.FuncMap{
	"lineBreaks": func(text string) template.HTML {
		// emailMessageLineBreaks escapes text before it adds the <br> tags, so the result is safe HTML.
		return template.HTML(emailMessageLineBreaks(text)) //nolint:gosec // G203: escaped by emailMessageLineBreaks
	},
}

// emailMessageLineBreaks escapes a message for an HTML email and turns its line breaks into <br>. The line breaks
// are converted after escaping, so markup in the message stays text. The SMTP path strips raw newlines from the
// finished HTML, which is why the breaks are written as tags here.
func emailMessageLineBreaks(text string) string {
	return lineBreakToBR.Replace(html.EscapeString(text))
}

var lineBreakToBR = strings.NewReplacer("\r\n", "<br>", "\r", "<br>", "\n", "<br>")
