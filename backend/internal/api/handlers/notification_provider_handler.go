package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/matrix/e2ee"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
	"github.com/styxworks/charon/backend/internal/trace"
	"gorm.io/gorm"
)

type NotificationProviderHandler struct {
	service         *services.NotificationService
	securityService *services.SecurityService
	dataRoot        string
}

type notificationProviderUpsertRequest struct {
	Name                            string                  `json:"name"`
	Type                            string                  `json:"type"`
	URL                             string                  `json:"url"`
	Config                          string                  `json:"config"`
	Template                        string                  `json:"template"`
	Token                           string                  `json:"token,omitempty"`
	ClearToken                      bool                    `json:"clear_token,omitempty"`
	Pinglet                         *models.PingletSettings `json:"pinglet,omitempty"`
	Apprise                         *models.AppriseSettings `json:"apprise,omitempty"`
	Settings                        map[string]any          `json:"settings,omitempty"`
	ClearSettings                   []string                `json:"clear_settings,omitempty"`
	Enabled                         bool                    `json:"enabled"`
	NotifyProxyHosts                bool                    `json:"notify_proxy_hosts"`
	NotifyRemoteServers             bool                    `json:"notify_remote_servers"`
	NotifyDomains                   bool                    `json:"notify_domains"`
	NotifyCerts                     bool                    `json:"notify_certs"`
	NotifyUptime                    bool                    `json:"notify_uptime"`
	NotifySecurityWAFBlocks         bool                    `json:"notify_security_waf_blocks"`
	NotifySecurityACLDenies         bool                    `json:"notify_security_acl_denies"`
	NotifySecurityRateLimitHits     bool                    `json:"notify_security_rate_limit_hits"`
	NotifySecurityCrowdSecDecisions bool                    `json:"notify_security_crowdsec_decisions"`

	Encryption *models.EncryptionRequest `json:"encryption,omitempty"`
}

type notificationProviderTestRequest struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	URL      string `json:"url"`
	Config   string `json:"config"`
	Template string `json:"template"`
	Token    string `json:"token,omitempty"`

	Settings map[string]any `json:"settings,omitempty"`

	// Encryption only matters when it is on and not saved: a test is otherwise sent with what is stored.
	Encryption json.RawMessage `json:"encryption,omitempty"`
}

func (r notificationProviderUpsertRequest) toModel() models.NotificationProvider {
	provider := models.NotificationProvider{
		Name:                            r.Name,
		Type:                            r.Type,
		URL:                             r.URL,
		Config:                          r.Config,
		Template:                        r.Template,
		Token:                           strings.TrimSpace(r.Token),
		ClearToken:                      r.ClearToken,
		Settings:                        r.Settings,
		ClearSettings:                   r.ClearSettings,
		Encryption:                      r.Encryption,
		Enabled:                         r.Enabled,
		NotifyProxyHosts:                r.NotifyProxyHosts,
		NotifyRemoteServers:             r.NotifyRemoteServers,
		NotifyDomains:                   r.NotifyDomains,
		NotifyCerts:                     r.NotifyCerts,
		NotifyUptime:                    r.NotifyUptime,
		NotifySecurityWAFBlocks:         r.NotifySecurityWAFBlocks,
		NotifySecurityACLDenies:         r.NotifySecurityACLDenies,
		NotifySecurityRateLimitHits:     r.NotifySecurityRateLimitHits,
		NotifySecurityCrowdSecDecisions: r.NotifySecurityCrowdSecDecisions,
	}
	// Each typed provider reads only its own settings object; every other type ignores both.
	providerType := strings.ToLower(strings.TrimSpace(r.Type))
	switch providerType {
	case "pinglet":
		provider.Pinglet = r.Pinglet
	case "apprise":
		provider.Apprise = r.Apprise
	}
	return provider
}

func providerRequestID(c *gin.Context) string {
	if value, ok := c.Get(string(trace.RequestIDKey)); ok {
		if requestID, ok := value.(string); ok {
			return requestID
		}
	}
	return ""
}

// providerErrorBody is the sanitized error envelope shared by every provider endpoint.
func providerErrorBody(c *gin.Context, code, category, message string) gin.H {
	response := gin.H{
		"error":    message,
		"code":     code,
		"category": category,
	}
	if requestID := providerRequestID(c); requestID != "" {
		response["request_id"] = requestID
	}
	return response
}

func respondSanitizedProviderError(c *gin.Context, status int, code, category, message string) {
	c.JSON(status, providerErrorBody(c, code, category, message))
}

// respondProviderTypeDisabled answers a create or test refused because the provider's type is switched off.
// The message is the service's fixed text for that type, so the toast shows where to switch it on.
func respondProviderTypeDisabled(c *gin.Context, err error) {
	respondSanitizedProviderError(c, http.StatusBadRequest, "PROVIDER_TYPE_DISABLED", "validation", err.Error())
}

// respondTemplateCheckFailure answers a custom template refused by the realistic check (E3.14). The code is the
// endpoint's own, and the field names config, as a save does.
func respondTemplateCheckFailure(c *gin.Context, code string, validationErr *services.ProviderValidationError) {
	response := providerErrorBody(c, code, "validation", validationErr.Message)
	response["field"] = validationErr.Field
	c.JSON(http.StatusBadRequest, response)
}

// respondProviderValidationError answers a user-correctable configuration error. The field key is
// present only when the error names one, so legacy errors keep their original response shape.
func respondProviderValidationError(c *gin.Context, validationErr *services.ProviderValidationError) string {
	status, code, category := http.StatusBadRequest, "PROVIDER_VALIDATION_FAILED", "validation"
	if errors.Is(validationErr, services.ErrMatrixE2EENoEncryptionKey) {
		status, code, category = http.StatusConflict, "E2EE_NO_ENCRYPTION_KEY", "conflict"
	}
	response := providerErrorBody(c, code, category, validationErr.Message)
	if validationErr.Field != "" {
		response["field"] = validationErr.Field
	}
	c.JSON(status, response)
	return code
}

// presentProvider prepares a stored provider for an API response: it reports which secrets exist and never
// returns one. Dedicated types also get the typed view of their settings.
func presentProvider(p *models.NotificationProvider) {
	services.PresentProvider(p)
	switch p.Type {
	case "pinglet":
		p.Pinglet = services.PingletSettingsView(p.ServiceConfig)
	case "apprise":
		p.Apprise = services.AppriseSettingsView(p.ServiceConfig)
	}
}

var providerStatusCodePattern = regexp.MustCompile(`provider returned status\s+(\d{3})(?::\s*(.+))?`)

// providerSettingsErrorRule maps a provider's own settings or template errors (raised by Hermes before any
// request is sent) to a fixed, value-free message.
type providerSettingsErrorRule struct{ prefix, message string }

// providerSettingsErrorRules is keyed by provider type. Transport errors from a provider arrive wrapped as
// "failed to send <type> notification: ...", so the prefix keeps them out of the settings branch.
var providerSettingsErrorRules = map[string]providerSettingsErrorRule{
	"pinglet": {"pinglet ", "Pinglet settings are invalid. Edit the provider and check the namespace, topic, API key, server URL and template"},
	"apprise": {"apprise ", "Apprise settings are invalid. Edit the provider and check the server URL, config key, type, format and template"},
}

// templateRefusalMessages names the fields each type accepts, for the types the send-time guard covers.
var templateRefusalMessages = map[string]string{
	"apprise": services.CustomTemplateRefusalMessage + " and set only body, title, type, format, tag and template",
	"pinglet": services.CustomTemplateRefusalMessage + ". Set a message, and a priority (silent, normal or urgent) and level (info, success, warning or error) only when you need them",
}

// genericSettingsMessage answers a refused setting that has no wording of its own. It never names the setting or its value.
const genericSettingsMessage = "Provider settings are invalid. Edit the provider and check its values, then test again"

// providerURLInvalidMessage answers a provider address that the module or the transport refuses.
const providerURLInvalidMessage = "Provider URL is invalid or blocked. Verify the URL and try again"

// ntfyTopicSettingMessage answers an ntfy URL the module refuses, which covers a URL with no usable topic.
const ntfyTopicSettingMessage = "The ntfy server URL is invalid or gives no usable ntfy topic. Edit the provider and check the URL, then test again"

// providerSettingMessages gives the fixed answer for a refused setting of a type that has its own wording. Pinglet and
// Apprise are in providerSettingsErrorRules instead.
var providerSettingMessages = map[string]string{
	"ntfy":     ntfyTopicSettingMessage,
	"telegram": "Telegram settings are invalid. Check the bot token and chat ID, then test again",
	"pushover": "Pushover settings are invalid. Check the user key and API token, then test again",
	"webpush":  "Web Push settings are invalid. Check the Web Push keys, or enable push on this device again, then test again",
}

// urlSettingKeys are the config keys that hold a provider address.
var urlSettingKeys = map[string]bool{"url": true, "base_url": true, "webhook_url": true, "broker_url": true}

// classifySettingError answers a *notify.SettingError. The message is fixed and never quotes the setting or its value.
func classifySettingError(settingErr *notify.SettingError) (code, category, message string) {
	if rule, ok := providerSettingsErrorRules[settingErr.Provider]; ok {
		return "PROVIDER_TEST_VALIDATION_FAILED", "validation", rule.message
	}
	if text, ok := providerSettingMessages[settingErr.Provider]; ok {
		return "PROVIDER_TEST_VALIDATION_FAILED", "validation", text
	}
	if urlSettingKeys[settingErr.Key] {
		return "PROVIDER_TEST_URL_INVALID", "validation", providerURLInvalidMessage
	}
	return "PROVIDER_TEST_VALIDATION_FAILED", "validation", genericSettingsMessage
}

// providerStatusRule is the fixed answer for one HTTP status that a provider type's own server returns.
type providerStatusRule struct{ code, message string }

// ntfyProxyHint tells the user what a reverse proxy or firewall in front of ntfy must allow. Since ntfy posts to the
// server root or sub-path with the topic in the body, a rule that allows only the topic path rejects the request.
const ntfyProxyHint = "If a proxy or firewall sits in front of ntfy, it must allow POSTs to the server root or sub-path, not only the topic path"

// webPushTimeoutMessage answers a Web Push test in which no device answered within its limits.
const webPushTimeoutMessage = "No subscribed device answered in time. Make sure the device is online, then test again"

// webPushAuthRejectedMessage answers a 401 or 403 from a push service. The server makes the VAPID key, so the user has
// no credential to check.
const webPushAuthRejectedMessage = "The push service rejected the signed request. Charon creates this provider's signing key itself, so there is nothing for you to enter. Test again; if it keeps failing, create the Web Push provider again"

// providerStatusMessages gives per-type hints for statuses whose meaning depends on the type. Apprise's 404 means no
// configuration is saved under the key, and its 424 means nothing was delivered or no destination matched the tag.
// ntfy's 403 and 404 name the proxy rule, because its requests go to the root, not the topic path. Web Push's 404 and
// 410 mean the push service has dropped the device's subscription, which the test has already removed; its 401 and 403
// never blame credentials, because the server makes the VAPID key. Other types keep the generic auth and not-found messages.
var providerStatusMessages = map[string]map[string]providerStatusRule{
	"apprise": {
		"404": {"PROVIDER_TEST_ENDPOINT_NOT_FOUND", "Your Apprise server has no configuration saved under this key. Check the config key"},
		"424": {"PROVIDER_TEST_REMOTE_REJECTED", "Your Apprise server could not deliver to at least one destination, or no destination matched the tag. Check the Apprise server's logs and the tag"},
	},
	"ntfy": {
		"403": {"PROVIDER_TEST_AUTH_REJECTED", "ntfy rejected the request. Verify your credentials. " + ntfyProxyHint},
		"404": {"PROVIDER_TEST_ENDPOINT_NOT_FOUND", "ntfy answered that the address was not found. Verify the server URL. " + ntfyProxyHint},
	},
	"webpush": {
		"401": {"PROVIDER_TEST_AUTH_REJECTED", webPushAuthRejectedMessage},
		"403": {"PROVIDER_TEST_AUTH_REJECTED", webPushAuthRejectedMessage},
		"404": {"PROVIDER_TEST_SUBSCRIPTION_GONE", "The push service no longer has this device's subscription, so Charon removed it. Enable push on this device again, then test again"},
		"410": {"PROVIDER_TEST_SUBSCRIPTION_GONE", "The push service no longer has this device's subscription, so Charon removed it. Enable push on this device again, then test again"},
	},
}

// brokerFailureRules maps what the MQTT sender reports, after its "mqtt: " prefix, to a fixed answer. The first match
// counts. The sender's own text never holds a setting or anything the broker sent.
var brokerFailureRules = []struct{ text, code, category, message string }{
	{"payload: ", "PROVIDER_TEST_VALIDATION_FAILED", "validation", services.CustomTemplateRefusalMessage},
	{"address not allowed", "PROVIDER_TEST_URL_INVALID", "validation", providerURLInvalidMessage},
	{"bad user name or password", "PROVIDER_TEST_AUTH_REJECTED", "dispatch", "The broker rejected the user name or password. Check both, then test again"},
	{"not authorized", "PROVIDER_TEST_AUTH_REJECTED", "dispatch", "The broker does not allow this user to connect. Check the user name, the password and the broker's access rules"},
	{"client identifier rejected", "PROVIDER_TEST_REMOTE_REJECTED", "dispatch", "The broker rejected the client ID. Change it, or leave it empty"},
	{"websocket handshake failed", "PROVIDER_TEST_ENDPOINT_NOT_FOUND", "dispatch", "The server did not answer as a WebSocket broker. Check the port, and the path, which is often /mqtt"},
	{"delivery unknown", "PROVIDER_TEST_REMOTE_REJECTED", "dispatch", "The broker did not confirm the message, so it may not have arrived. Check that this user may publish to the topic"},
	{"dns lookup failed", "PROVIDER_TEST_DNS_FAILED", "dispatch", "The broker's name could not be found. Check the host name in the broker URL"},
	{"connection refused", "PROVIDER_TEST_CONNECTION_REFUSED", "dispatch", "The broker refused the connection. Check the port and that the broker is running"},
	{"request timed out", "PROVIDER_TEST_TIMEOUT", "dispatch", "The broker did not answer in time. Check the address and the network route"},
	{"tls handshake failed", "PROVIDER_TEST_TLS_FAILED", "dispatch", "The secure connection failed. Check the port, and add the CA certificate if the broker uses its own"},
	{"", "PROVIDER_TEST_UNREACHABLE", "dispatch", "Could not connect to the broker. Check the broker URL and that the broker accepts MQTT 3.1.1"},
}

// classifyBrokerFailure answers a failed MQTT send. errText is the error in lower case.
func classifyBrokerFailure(errText string) (code, category, message string, ok bool) {
	reason, isBroker := strings.CutPrefix(errText, "mqtt: ")
	if !isBroker {
		return "", "", "", false
	}
	for _, rule := range brokerFailureRules {
		if strings.Contains(reason, rule.text) {
			return rule.code, rule.category, rule.message, true
		}
	}
	return "", "", "", false
}

func classifyProviderTestFailure(providerType string, err error) (code, category, message string) {
	providerType = strings.ToLower(strings.TrimSpace(providerType))

	if err == nil {
		return "PROVIDER_TEST_FAILED", "dispatch", "Provider test failed"
	}

	if errors.Is(err, services.ErrProviderCredentialUnreadable) {
		return "PROVIDER_CREDENTIAL_UNREADABLE", "validation", services.CredentialUnreadableMessage
	}

	// Checked before the generic URL branch: the wrapper reduces validator errors to "destination url
	// validation failed", so the specific diagnosis must be matched on the sentinel.
	if errors.Is(err, services.ErrPrivateDestinationDisabled) {
		return "PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED", "validation", services.PrivateDestinationMessage
	}

	if errors.Is(err, services.ErrWebPushTestTimedOut) {
		return "PROVIDER_TEST_TIMEOUT", "dispatch", webPushTimeoutMessage
	}

	// A refused custom template is checked before the settings rules. The guard runs before Hermes, so its refusal
	// never reaches the Hermes errors that the settings rules match.
	if errors.Is(err, services.ErrCustomTemplatePayloadRefused) {
		message, ok := templateRefusalMessages[providerType]
		if !ok {
			message = services.CustomTemplateRefusalMessage
		}
		return "PROVIDER_TEST_VALIDATION_FAILED", "validation", message
	}

	// A template over a rendering limit is refused before any payload is built, so it gets its own message.
	if services.IsTemplateLimitError(err) {
		return "PROVIDER_TEST_VALIDATION_FAILED", "validation", services.CustomTemplateLimitMessage
	}

	// Settings refused when the sender is built come back wrapped, so the prefix rules below never see them.
	var settingErr *notify.SettingError
	if errors.As(err, &settingErr) {
		return classifySettingError(settingErr)
	}

	errText := strings.ToLower(strings.TrimSpace(err.Error()))

	if code, category, message, ok := classifyBrokerFailure(errText); ok {
		return code, category, message
	}

	// Gotify's base URL is checked by Hermes before the transport validator runs, so its rejections of a
	// missing scheme, userinfo or fragment name the Gotify base URL rather than the destination.
	if strings.Contains(errText, "destination url validation failed") ||
		strings.Contains(errText, "invalid webhook url") ||
		strings.Contains(errText, "invalid discord webhook url") ||
		strings.Contains(errText, "gotify base url is invalid") ||
		strings.Contains(errText, "gotify base url must not contain") {
		return "PROVIDER_TEST_URL_INVALID", "validation", "Provider URL is invalid or blocked. Verify the URL and try again"
	}

	if statusMatch := providerStatusCodePattern.FindStringSubmatch(errText); len(statusMatch) >= 2 {
		hint := ""
		if len(statusMatch) >= 3 && strings.TrimSpace(statusMatch[2]) != "" {
			hint = ": " + strings.TrimSpace(statusMatch[2])
		}
		if rule, ok := providerStatusMessages[providerType][statusMatch[1]]; ok {
			return rule.code, "dispatch", rule.message
		}
		switch statusMatch[1] {
		case "401", "403":
			return "PROVIDER_TEST_AUTH_REJECTED", "dispatch", "Provider rejected authentication. Verify your credentials"
		case "404":
			return "PROVIDER_TEST_ENDPOINT_NOT_FOUND", "dispatch", "Provider endpoint was not found. Verify the provider URL path"
		case "301", "302", "303", "307", "308":
			// Only these statuses point to another address. Hermes's hint is dropped: it adds nothing the user can act on.
			return "PROVIDER_TEST_REDIRECTED", "dispatch", fmt.Sprintf("The server answered with a redirect (HTTP %s), which Charon did not follow. Enter the address that answers directly, not a sign-in page, then test again", statusMatch[1])
		default:
			return "PROVIDER_TEST_REMOTE_REJECTED", "dispatch", fmt.Sprintf("Provider rejected the test request (HTTP %s)%s", statusMatch[1], hint)
		}
	}

	if strings.Contains(errText, "outbound request failed") || strings.Contains(errText, "failed to send webhook") {
		switch {
		case strings.Contains(errText, "dns lookup failed"):
			return "PROVIDER_TEST_DNS_FAILED", "dispatch", "DNS lookup failed for provider host. Verify the hostname in the provider URL"
		case strings.Contains(errText, "connection refused"):
			return "PROVIDER_TEST_CONNECTION_REFUSED", "dispatch", "Provider host refused the connection. Verify port and service availability"
		case strings.Contains(errText, "request timed out"):
			return "PROVIDER_TEST_TIMEOUT", "dispatch", "Provider request timed out. Verify network route and provider responsiveness"
		case strings.Contains(errText, "tls handshake failed"):
			return "PROVIDER_TEST_TLS_FAILED", "dispatch", "TLS handshake failed. Verify HTTPS certificate and URL scheme"
		}
		return "PROVIDER_TEST_UNREACHABLE", "dispatch", "Could not reach provider endpoint. Verify URL, DNS, and network connectivity"
	}

	// "invalid json payload" is Hermes' rendered-template error for any provider type, so it only counts as a
	// settings error for a type that has a rule; every other type falls through to the generic failure.
	if rule, ok := providerSettingsErrorRules[providerType]; ok &&
		(strings.HasPrefix(errText, rule.prefix) || strings.HasPrefix(errText, "invalid json payload")) {
		return "PROVIDER_TEST_VALIDATION_FAILED", "validation", rule.message
	}

	if strings.Contains(errText, "invalid_payload") ||
		strings.Contains(errText, "missing_text_or_fallback") {
		return "PROVIDER_TEST_VALIDATION_FAILED", "validation",
			"Slack rejected the payload. Ensure your template includes a 'text' or 'blocks' field"
	}
	if strings.Contains(errText, "no_service") {
		return "PROVIDER_TEST_AUTH_REJECTED", "dispatch",
			"Slack webhook is revoked or the app is disabled. Create a new webhook"
	}

	return "PROVIDER_TEST_FAILED", "dispatch", "Provider test failed"
}

func NewNotificationProviderHandler(service *services.NotificationService) *NotificationProviderHandler {
	return NewNotificationProviderHandlerWithDeps(service, nil, "")
}

func NewNotificationProviderHandlerWithDeps(service *services.NotificationService, securityService *services.SecurityService, dataRoot string) *NotificationProviderHandler {
	return &NotificationProviderHandler{service: service, securityService: securityService, dataRoot: dataRoot}
}

func (h *NotificationProviderHandler) List(c *gin.Context) {
	providers, err := h.service.ListProviders()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list providers"})
		return
	}
	for i := range providers {
		presentProvider(&providers[i])
	}
	views := make([]*models.NotificationProvider, len(providers))
	for i := range providers {
		views[i] = &providers[i]
	}
	h.attachEncryption(views...)
	jsonListForRole(c, http.StatusOK, providers, notificationProviderRedactedFields, notificationProviderFlags)
}

// ListTypes returns every provider type Charon can offer, with what a client needs to draw its form. It holds no
// saved value, so every management role gets the same answer.
func (h *NotificationProviderHandler) ListTypes(c *gin.Context) {
	types, err := h.service.ProviderTypes()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list provider types"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"types": types})
}

// updateProviderTypeRequest is the PUT body. The pointer distinguishes a missing field from false.
type updateProviderTypeRequest struct {
	Enabled *bool `json:"enabled"`
}

// providerTypeSwitch is a provider type with its switch, as UpdateType answers it and the audit log records it.
type providerTypeSwitch struct {
	Type    string `json:"type"`
	Enabled bool   `json:"enabled"`
}

// UpdateType switches one provider type on or off. Only admins may write it, and a change is audited.
// PUT /api/v1/notifications/provider-types/:type (admin only)
func (h *NotificationProviderHandler) UpdateType(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}

	const invalidMessage = "enabled must be true or false"
	var req updateProviderTypeRequest
	if !bindProviderJSON(c, &req, invalidMessage) {
		return
	}
	if req.Enabled == nil {
		respondSanitizedProviderError(c, http.StatusBadRequest, "INVALID_REQUEST", "validation", invalidMessage)
		return
	}

	providerType, changed, err := h.service.SetProviderTypeEnabled(c.Param("type"), *req.Enabled)
	if errors.Is(err, services.ErrUnsupportedProviderType) {
		respondSanitizedProviderError(c, http.StatusNotFound, "UNSUPPORTED_PROVIDER_TYPE", "validation", "Unsupported notification provider type")
		return
	}
	if err != nil {
		if respondPermissionError(c, h.securityService, "notification_provider_type_save_failed", err, h.dataRoot) {
			return
		}
		respondSanitizedProviderError(c, http.StatusInternalServerError, "PROVIDER_TYPE_UPDATE_FAILED", "internal", "Failed to save provider type")
		return
	}

	result := providerTypeSwitch{Type: providerType, Enabled: *req.Enabled}
	if changed {
		logNotificationAudit(c, h.securityService, "notifications_provider_type", result)
	}
	c.JSON(http.StatusOK, result)
}

// bindProviderJSON binds the request body into obj. A body over its limit is answered 413 request_too_large; any other
// failure is answered 400 with invalidMessage. It returns false once a response has been sent.
func bindProviderJSON(c *gin.Context, obj any, invalidMessage string) bool {
	err := c.ShouldBindJSON(obj)
	if err == nil {
		return true
	}
	if respondIfBodyTooLarge(c, err) {
		return false
	}
	respondSanitizedProviderError(c, http.StatusBadRequest, "INVALID_REQUEST", "validation", invalidMessage)
	return false
}

// bindProviderUpsertWithKeys decodes the request body into req and returns the top-level keys the client sent. The keys
// tell an event box sent as false apart from one left out, which a Go bool cannot (see services.CreateKeepingSent).
// On failure it answers 400 (or 413 over the body limit) and returns false.
func bindProviderUpsertWithKeys(c *gin.Context, req *notificationProviderUpsertRequest) ([]string, bool) {
	raw, err := c.GetRawData()
	if err != nil {
		if respondIfBodyTooLarge(c, err) {
			return nil, false
		}
		respondSanitizedProviderError(c, http.StatusBadRequest, "INVALID_REQUEST", "validation", "Invalid notification provider payload")
		return nil, false
	}
	if err := json.Unmarshal(raw, req); err != nil {
		respondSanitizedProviderError(c, http.StatusBadRequest, "INVALID_REQUEST", "validation", "Invalid notification provider payload")
		return nil, false
	}
	var sent map[string]json.RawMessage
	if err := json.Unmarshal(raw, &sent); err != nil {
		respondSanitizedProviderError(c, http.StatusBadRequest, "INVALID_REQUEST", "validation", "Invalid notification provider payload")
		return nil, false
	}
	return requestKeys(sent), true
}

func (h *NotificationProviderHandler) Create(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}

	var req notificationProviderUpsertRequest
	sentKeys, ok := bindProviderUpsertWithKeys(c, &req)
	if !ok {
		return
	}

	providerType := strings.ToLower(strings.TrimSpace(req.Type))
	// Web Push is set up through its own endpoint.
	if !services.IsSupportedNotificationProviderType(providerType) || providerType == "webpush" {
		respondSanitizedProviderError(c, http.StatusBadRequest, "UNSUPPORTED_PROVIDER_TYPE", "validation", "Unsupported notification provider type")
		return
	}

	provider := req.toModel()
	// Server-managed migration fields are set by the migration reconciliation logic
	// and must not be set from user input
	provider.Engine = ""
	provider.MigrationState = ""
	provider.MigrationError = ""
	provider.LastMigratedAt = nil
	provider.LegacyURL = ""

	sentColumns, err := services.SentDefaultColumns(h.service.DB, &models.NotificationProvider{}, sentKeys, reflect.Bool)
	if err != nil {
		respondSanitizedProviderError(c, http.StatusInternalServerError, "PROVIDER_CREATE_FAILED", "internal", "Failed to create provider")
		return
	}
	if err := h.service.CreateProviderContext(c.Request.Context(), &provider, sentColumns...); err != nil {
		var validationErr *services.ProviderValidationError
		if errors.As(err, &validationErr) {
			respondProviderValidationError(c, validationErr)
			return
		}
		if errors.Is(err, services.ErrProviderTypeDisabled) {
			respondProviderTypeDisabled(c, err)
			return
		}
		if respondPermissionError(c, h.securityService, "notification_provider_save_failed", err, h.dataRoot) {
			return
		}
		respondSanitizedProviderError(c, http.StatusInternalServerError, "PROVIDER_CREATE_FAILED", "internal", "Failed to create provider")
		return
	}
	presentProvider(&provider)
	h.attachEncryption(&provider)
	h.auditEncryptionChange(c, nil, provider)
	c.JSON(http.StatusCreated, provider)
}

func (h *NotificationProviderHandler) Update(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}

	id := c.Param("id")
	var req notificationProviderUpsertRequest
	if !bindProviderJSON(c, &req, "Invalid notification provider payload") {
		return
	}

	// Check if existing provider is non-Discord (deprecated)
	var existing models.NotificationProvider
	if err := h.service.DB.Where("id = ?", id).First(&existing).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			respondSanitizedProviderError(c, http.StatusNotFound, "PROVIDER_NOT_FOUND", "validation", "Provider not found")
			return
		}
		respondSanitizedProviderError(c, http.StatusInternalServerError, "PROVIDER_READ_FAILED", "internal", "Failed to read provider")
		return
	}

	if strings.TrimSpace(req.Type) != "" && strings.TrimSpace(req.Type) != existing.Type {
		respondSanitizedProviderError(c, http.StatusBadRequest, "PROVIDER_TYPE_IMMUTABLE", "validation", "Provider type cannot be changed")
		return
	}

	providerType := strings.ToLower(strings.TrimSpace(existing.Type))
	if !services.IsSupportedNotificationProviderType(providerType) {
		respondSanitizedProviderError(c, http.StatusBadRequest, "UNSUPPORTED_PROVIDER_TYPE", "validation", "Unsupported notification provider type")
		return
	}

	req.Type = existing.Type

	provider := req.toModel()
	provider.ID = id
	// Server-managed migration fields must not be modified via user input
	provider.Engine = ""
	provider.MigrationState = ""
	provider.MigrationError = ""
	provider.LastMigratedAt = nil
	provider.LegacyURL = ""

	h.attachEncryption(&existing) // what it was, for the audit log

	if err := h.service.UpdateProviderContext(c.Request.Context(), &provider); err != nil {
		var validationErr *services.ProviderValidationError
		if errors.As(err, &validationErr) {
			respondProviderValidationError(c, validationErr)
			return
		}
		if errors.Is(err, services.ErrProviderChanged) {
			respondSanitizedProviderError(c, http.StatusConflict, "PROVIDER_CHANGED", "conflict", "The provider changed while you were saving. Reload it and try again")
			return
		}
		if respondPermissionError(c, h.securityService, "notification_provider_save_failed", err, h.dataRoot) {
			return
		}
		respondSanitizedProviderError(c, http.StatusInternalServerError, "PROVIDER_UPDATE_FAILED", "internal", "Failed to update provider")
		return
	}
	presentProvider(&provider)
	h.attachEncryption(&provider)
	h.auditEncryptionChange(c, existing.EncryptionView, provider)
	c.JSON(http.StatusOK, provider)
}

func (h *NotificationProviderHandler) Delete(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}

	id := c.Param("id")
	if err := h.service.DeleteProvider(id); err != nil {
		if respondPermissionError(c, h.securityService, "notification_provider_delete_failed", err, h.dataRoot) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete provider"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Provider deleted"})
}

// providerWriteOnlyFieldMessage is the generic TOKEN_WRITE_ONLY text, the same for every provider type.
const providerWriteOnlyFieldMessage = "Provider credentials are accepted only on provider create/update"

// webPushNoDeviceMessage tells the administrator how to make a device available for the Web Push test.
const webPushNoDeviceMessage = "No Web Push device is subscribed for your account. Open Charon in the browser you want to test, and use Enable push notifications on this device in the Web Push section, then test again"

// rejectCredentialInBody answers 400 TOKEN_WRITE_ONLY and reports true when the body carries a
// non-blank token, or a setting that providerType's description marks secret. Credentials are accepted only on
// create/update, whatever type the body claims. A type with no described settings accepts no settings here.
func rejectCredentialInBody(c *gin.Context, token, providerType string, settings map[string]any) bool {
	if strings.TrimSpace(token) == "" && !services.SettingsCarrySecret(providerType, settings) {
		return false
	}
	respondSanitizedProviderError(c, http.StatusBadRequest, "TOKEN_WRITE_ONLY", "validation", providerWriteOnlyFieldMessage)
	return true
}

func (h *NotificationProviderHandler) Test(c *gin.Context) {
	var req notificationProviderTestRequest
	if !bindProviderJSON(c, &req, "Invalid test payload") {
		return
	}

	if rejectCredentialInBody(c, req.Token, req.Type, req.Settings) {
		return
	}

	providerType := strings.ToLower(strings.TrimSpace(req.Type))
	// Email providers use global SMTP + recipients from the URL field; they don't require a saved provider ID.
	if providerType == "email" {
		if err := h.service.CheckProviderTypeSwitch(providerType); err != nil {
			respondProviderTypeDisabled(c, err)
			return
		}
		provider := models.NotificationProvider{
			ID:   strings.TrimSpace(req.ID),
			Name: req.Name,
			Type: req.Type,
			URL:  req.URL,
		}
		if err := h.service.TestEmailProvider(provider); err != nil {
			code, category, message := classifyProviderTestFailure("email", err)
			respondSanitizedProviderError(c, http.StatusBadRequest, code, category, message)
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "Test notification sent"})
		return
	}

	providerID := strings.TrimSpace(req.ID)
	if providerID == "" {
		// An unsaved provider with encryption on has nothing to encrypt with, and is never tested in plain text.
		if providerType == "matrix" && asksForEncryption(req.Encryption) {
			h.respondEncryptionRequestError(c, e2ee.ErrNotSetUp)
			return
		}
		respondSanitizedProviderError(c, http.StatusBadRequest, "MISSING_PROVIDER_ID", "validation", "Trusted provider ID is required for test dispatch")
		return
	}

	var provider models.NotificationProvider
	if err := h.service.DB.Where("id = ?", providerID).First(&provider).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			respondSanitizedProviderError(c, http.StatusNotFound, "PROVIDER_NOT_FOUND", "validation", "Provider not found")
			return
		}
		respondSanitizedProviderError(c, http.StatusInternalServerError, "PROVIDER_READ_FAILED", "internal", "Failed to read provider")
		return
	}

	// Checked on the stored row's type, before the configuration check, so a switched-off type sends nothing.
	if err := h.service.CheckProviderTypeSwitch(provider.Type); err != nil {
		respondProviderTypeDisabled(c, err)
		return
	}

	storedType := strings.ToLower(strings.TrimSpace(provider.Type))
	// Encryption ticked but not saved: the stored provider would post in plain text, so the test is refused.
	if storedType == "matrix" && !services.ProviderEncrypted(provider) && asksForEncryption(req.Encryption) {
		respondSanitizedProviderError(c, http.StatusBadRequest, "E2EE_NOT_SET_UP", "validation", "Save the provider and set up encryption before you test it.")
		return
	}
	if !services.ProviderConfigured(provider) {
		respondSanitizedProviderError(c, http.StatusBadRequest, "PROVIDER_CONFIG_MISSING", "validation", "Trusted provider configuration is incomplete")
		return
	}

	var err error
	if storedType == "webpush" {
		// Web Push reaches only the caller's own devices, so the test needs the caller's ID.
		userID, ok := webPushUserID(c)
		if !ok {
			return
		}
		err = h.service.TestWebPushProvider(c.Request.Context(), provider, userID)
	} else {
		err = h.service.TestProviderContext(c.Request.Context(), provider)
	}
	if err != nil {
		// Nothing was sent when the caller has no device, so no failure is recorded for it.
		if errors.Is(err, services.ErrWebPushNoDevice) {
			respondSanitizedProviderError(c, http.StatusBadRequest, "WEBPUSH_NO_DEVICE", "validation", webPushNoDeviceMessage)
			return
		}
		// Create internal notification for the failure
		_, _ = h.service.Create(models.NotificationTypeError, "Test Failed", fmt.Sprintf("Provider %s test failed", provider.Name))
		// A custom template refused before any send answers with the config field, as a save does.
		var validationErr *services.ProviderValidationError
		if errors.As(err, &validationErr) {
			respondTemplateCheckFailure(c, "PROVIDER_TEST_VALIDATION_FAILED", validationErr)
			return
		}
		if errors.Is(err, services.ErrSavedTemplateUnreadable) {
			respondSanitizedProviderError(c, http.StatusInternalServerError, "TEMPLATE_READ_FAILED", "internal", "Failed to read the saved template")
			return
		}
		if fault, ok := services.ClassifyMatrixEncryptionError(err); ok {
			message := fault.Message
			var fallback *services.MatrixFallbackError
			if errors.As(err, &fallback) {
				message += " " + fallback.Note + "."
			}
			respondEncryptionFault(c, fault, message)
			return
		}
		// Classify on the stored row's type: req.Type is client-supplied and must not steer the message.
		code, category, message := classifyProviderTestFailure(provider.Type, err)
		respondSanitizedProviderError(c, http.StatusBadRequest, code, category, message)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Test notification sent"})
}

// asksForEncryption reports whether a request's encryption object turns encryption on.
func asksForEncryption(raw json.RawMessage) bool {
	var req models.EncryptionRequest
	return json.Unmarshal(raw, &req) == nil && req.Enabled != nil && *req.Enabled
}

// Templates returns a list of built-in templates a provider can use.
func (h *NotificationProviderHandler) Templates(c *gin.Context) {
	c.JSON(http.StatusOK, []gin.H{
		{"id": "minimal", "name": "Minimal", "description": "Small JSON payload with title, message and time."},
		{"id": "detailed", "name": "Detailed", "description": "Full JSON payload with host, services and all data."},
		{"id": "custom", "name": "Custom", "description": "Use your own JSON template in the Config field."},
	})
}

// Preview renders the template for a provider and returns the resulting JSON object or an error.
func (h *NotificationProviderHandler) Preview(c *gin.Context) {
	var raw map[string]any
	if !bindProviderJSON(c, &raw, "Invalid preview payload") {
		return
	}
	tokenText, _ := raw["token"].(string)
	providerType, _ := raw["type"].(string)
	settings, isObject := raw["settings"].(map[string]any)
	if !isObject && raw["settings"] != nil {
		respondSanitizedProviderError(c, http.StatusBadRequest, "INVALID_REQUEST", "validation", "Invalid preview payload")
		return
	}
	if rejectCredentialInBody(c, tokenText, providerType, settings) {
		return
	}

	var provider models.NotificationProvider
	// Marshal raw into provider to get proper types
	if b, err := json.Marshal(raw); err == nil {
		_ = json.Unmarshal(b, &provider)
	}
	var payload map[string]any
	if d, ok := raw["data"].(map[string]any); ok {
		payload = d
	}
	// A custom template or an ntfy topic that is refused is not previewed, so the answer matches what a send would do.
	err := h.service.CheckPreviewForm(provider)
	if err == nil {
		err = h.service.CheckProviderTemplateContext(c.Request.Context(), provider)
	}
	if err == nil {
		err = h.service.CheckProviderTopic(provider)
	}
	if err != nil {
		var validationErr *services.ProviderValidationError
		if errors.As(err, &validationErr) {
			respondTemplateCheckFailure(c, "TEMPLATE_PREVIEW_FAILED", validationErr)
			return
		}
		if errors.Is(err, services.ErrProviderCredentialUnreadable) {
			code, category, message := classifyProviderTestFailure(provider.Type, err)
			respondSanitizedProviderError(c, http.StatusBadRequest, code, category, message)
			return
		}
		if errors.Is(err, services.ErrSavedTemplateUnreadable) {
			respondSanitizedProviderError(c, http.StatusInternalServerError, "TEMPLATE_READ_FAILED", "internal", "Failed to read the saved template")
			return
		}
		respondSanitizedProviderError(c, http.StatusBadRequest, "TEMPLATE_PREVIEW_FAILED", "validation", templatePreviewFailedMessage)
		return
	}
	payload = services.PreviewSampleData(payload)

	rendered, parsed, err := h.service.RenderTemplate(provider, payload)
	if errors.Is(err, services.ErrPreviewUnavailable) {
		respondSanitizedProviderError(c, http.StatusBadRequest, "PREVIEW_UNAVAILABLE", "validation", "This provider type sends no JSON body, so there is nothing to preview")
		return
	}
	if err != nil {
		_ = rendered
		respondSanitizedProviderError(c, http.StatusBadRequest, "TEMPLATE_PREVIEW_FAILED", "validation", templatePreviewFailedMessage)
		return
	}
	c.JSON(http.StatusOK, gin.H{"rendered": rendered, "parsed": parsed})
}

// notificationProviderRedactedFields are the provider fields that can carry a
// webhook secret or a destination. Only administrators receive them.
var notificationProviderRedactedFields = []string{"url", "config", "service_config", "legacy_url", "pinglet", "apprise", "settings", "stored_secrets", "encryption"}

// notificationProviderFlags tells non-admin callers whether a destination is set without revealing it.
func notificationProviderFlags(p models.NotificationProvider) map[string]any {
	return map[string]any{"has_url": services.ProviderHasDestination(p)}
}
