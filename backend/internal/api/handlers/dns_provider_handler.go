package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/styxworks/charon/backend/internal/api/middleware"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

// DNSProviderHandler handles DNS provider API requests.
type DNSProviderHandler struct {
	service      services.DNSProviderService
	caddyManager CaddyConfigManager
}

// NewDNSProviderHandler creates a new DNS provider handler. caddyManager applies saved changes; nil applies nothing.
func NewDNSProviderHandler(service services.DNSProviderService, caddyManager CaddyConfigManager) *DNSProviderHandler {
	return &DNSProviderHandler{
		service:      service,
		caddyManager: caddyManager,
	}
}

// resolveProvider resolves a DNS provider by either numeric ID or UUID.
// It first attempts to parse as uint (backward compatibility), then tries UUID.
func (h *DNSProviderHandler) resolveProvider(ctx context.Context, idOrUUID string) (*models.DNSProvider, error) {
	// Try parsing as numeric ID first (backward compatibility)
	if id, err := strconv.ParseUint(idOrUUID, 10, 32); err == nil {
		return h.service.Get(ctx, uint(id))
	}

	// Empty string check
	if idOrUUID == "" {
		return nil, services.ErrDNSProviderNotFound
	}

	// Try as UUID
	return h.service.GetByUUID(ctx, idOrUUID)
}

// respondDNSProviderLookupError answers a failed resolveProvider call. A
// malformed ID is reported as not found, so any other error is a storage failure.
func respondDNSProviderLookupError(c *gin.Context, err error) {
	if errors.Is(err, services.ErrDNSProviderNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "DNS provider not found"})
		return
	}
	respondInternalError(c, "Failed to retrieve DNS provider", err)
}

// zoneCredentialCount returns the number of zone credentials of a provider. On failure it answers the request and returns
// false: a count of 0 would hide the warning about kept credentials (GitHub #2497).
func (h *DNSProviderHandler) zoneCredentialCount(c *gin.Context, id uint) (int64, bool) {
	counts, err := h.service.ZoneCredentialCounts(c.Request.Context(), id)
	if err != nil {
		respondInternalError(c, "Failed to retrieve DNS provider", err)
		return 0, false
	}
	return counts[id], true
}

// List handles GET /api/v1/dns-providers
// Returns all DNS providers without exposing credentials.
func (h *DNSProviderHandler) List(c *gin.Context) {
	providers, err := h.service.List(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list DNS providers"})
		return
	}

	ids := make([]uint, len(providers))
	for i := range providers {
		ids[i] = providers[i].ID
	}
	counts, err := h.service.ZoneCredentialCounts(c.Request.Context(), ids...)
	if err != nil {
		respondInternalError(c, "Failed to list DNS providers", err)
		return
	}

	// Convert to response format with has_credentials indicator
	responses := make([]services.DNSProviderResponse, len(providers))
	for i := range providers {
		responses[i] = services.NewDNSProviderResponse(&providers[i], counts[providers[i].ID])
	}

	c.JSON(http.StatusOK, gin.H{
		"providers": responses,
		"total":     len(responses),
	})
}

// Get handles GET /api/v1/dns-providers/:id
// Returns a single DNS provider without exposing credentials.
// Accepts either numeric ID or UUID for flexibility.
func (h *DNSProviderHandler) Get(c *gin.Context) {
	provider, err := h.resolveProvider(c.Request.Context(), c.Param("id"))
	if err != nil {
		respondDNSProviderLookupError(c, err)
		return
	}

	count, ok := h.zoneCredentialCount(c, provider.ID)
	if !ok {
		return
	}

	response := services.NewDNSProviderResponse(provider, count)

	c.JSON(http.StatusOK, response)
}

// respondDNSProviderSaveError answers a failed create or update. The service
// wraps its sentinels, so they are matched with errors.Is. A validation error is
// returned with its detail; anything else is logged and answered with a fixed text
// only.
func respondDNSProviderSaveError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, services.ErrDNSProviderNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "DNS provider not found"})
	case errors.Is(err, services.ErrInvalidProviderType):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Unsupported DNS provider type"})
	case errors.Is(err, services.ErrEncryptionFailed):
		respondInternalError(c, "Failed to encrypt credentials", err)
	case errors.Is(err, services.ErrInvalidCredentials), errors.Is(err, services.ErrInvalidPropagationTimeout),
		errors.Is(err, services.ErrUseEnableMultiCredentials), errors.Is(err, services.ErrSavedCredentialsUnusable):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	default:
		respondInternalError(c, "Could not save the DNS provider.", err)
	}
}

// applyDNSChange applies the proxy config when change affects it. When Caddy refuses, it undoes the change, answers the
// request and returns false (GitHub #2490).
func applyDNSChange(c *gin.Context, mgr CaddyConfigManager, change services.DNSChange) bool {
	if !change.NeedsApply {
		return true
	}
	if err := applyOrRestore(c.Request.Context(), mgr, change.Undo); err != nil {
		respondProxyApplyFailed(c, err, nil)
		return false
	}
	return true
}

// Create handles POST /api/v1/dns-providers
// Creates a new DNS provider with encrypted credentials.
func (h *DNSProviderHandler) Create(c *gin.Context) {
	var req services.CreateDNSProviderRequest
	if !bindJSON(c, &req) {
		return
	}

	provider, err := h.service.Create(c.Request.Context(), req)
	if err != nil {
		respondDNSProviderSaveError(c, err)
		return
	}

	response := services.NewDNSProviderResponse(provider, 0) // a new provider has no zone credentials

	c.JSON(http.StatusCreated, response)
}

// Update handles PUT /api/v1/dns-providers/:id
// Updates an existing DNS provider and applies the proxy config when the change affects it.
// Accepts either numeric ID or UUID for flexibility.
func (h *DNSProviderHandler) Update(c *gin.Context) {
	// Resolve provider first to get internal ID
	provider, err := h.resolveProvider(c.Request.Context(), c.Param("id"))
	if err != nil {
		respondDNSProviderLookupError(c, err)
		return
	}

	var req services.UpdateDNSProviderRequest
	if !bindJSON(c, &req) {
		return
	}

	// The update does not change the count, so read it first: a failure then saves nothing.
	count, ok := h.zoneCredentialCount(c, provider.ID)
	if !ok {
		return
	}

	updatedProvider, change, err := h.service.Update(c.Request.Context(), provider.ID, req)
	if err != nil {
		respondDNSProviderSaveError(c, err)
		return
	}
	if !applyDNSChange(c, h.caddyManager, change) {
		return
	}
	if change.NeedsApply {
		// The apply records why a provider is left out of the config, so the answer needs a fresh read.
		if fresh, readErr := h.service.Get(c.Request.Context(), provider.ID); readErr == nil {
			updatedProvider = fresh
		} else {
			middleware.GetRequestLogger(c).WithError(readErr).Warn("Could not read the DNS provider after the apply")
		}
	}

	response := services.NewDNSProviderResponse(updatedProvider, count)

	c.JSON(http.StatusOK, response)
}

// Delete handles DELETE /api/v1/dns-providers/:id
// Deletes a DNS provider.
// Accepts either numeric ID or UUID for flexibility.
func (h *DNSProviderHandler) Delete(c *gin.Context) {
	// Resolve provider first to get internal ID
	provider, err := h.resolveProvider(c.Request.Context(), c.Param("id"))
	if err != nil {
		respondDNSProviderLookupError(c, err)
		return
	}

	err = h.service.Delete(c.Request.Context(), provider.ID)
	if err != nil {
		if errors.Is(err, services.ErrDNSProviderNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "DNS provider not found"})
			return
		}
		var inUse *services.DNSProviderInUseError
		if errors.As(err, &inUse) {
			c.JSON(http.StatusConflict, gin.H{
				"error":      fmt.Sprintf("This DNS provider is used by %d host(s). Choose another provider for those hosts first.", inUse.HostCount),
				"error_code": "dns_provider_in_use",
			})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete DNS provider"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "DNS provider deleted successfully"})
}

// Test handles POST /api/v1/dns-providers/:id/test
// Tests a saved DNS provider's credentials.
// Accepts either numeric ID or UUID for flexibility.
func (h *DNSProviderHandler) Test(c *gin.Context) {
	// Resolve provider first to get internal ID
	provider, err := h.resolveProvider(c.Request.Context(), c.Param("id"))
	if err != nil {
		respondDNSProviderLookupError(c, err)
		return
	}

	result, err := h.service.Test(c.Request.Context(), provider.ID)
	if err != nil {
		if errors.Is(err, services.ErrDNSProviderNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "DNS provider not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to test DNS provider"})
		return
	}

	c.JSON(http.StatusOK, result)
}

// TestCredentials handles POST /api/v1/dns-providers/test
// Tests DNS provider credentials without saving them.
func (h *DNSProviderHandler) TestCredentials(c *gin.Context) {
	var req services.CreateDNSProviderRequest
	if !bindJSON(c, &req) {
		return
	}

	result, err := h.service.TestCredentials(c.Request.Context(), req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to test credentials"})
		return
	}

	c.JSON(http.StatusOK, result)
}

// GetTypes handles GET /api/v1/dns-providers/types
// Returns the list of supported DNS provider types with their required fields.
// Types are sourced from the provider registry (built-in, custom, and external plugins).
func (h *DNSProviderHandler) GetTypes(c *gin.Context) {
	// Get all registered providers from the global registry
	providers := dnsprovider.Global().List()

	// Build response with provider metadata and fields
	types := make([]gin.H, 0, len(providers))
	for _, provider := range providers {
		metadata := provider.Metadata()

		// Combine required and optional fields
		requiredFields := provider.RequiredCredentialFields()
		optionalFields := provider.OptionalCredentialFields()

		// Convert fields to response format with required flag
		fields := make([]gin.H, 0, len(requiredFields)+len(optionalFields))

		for _, f := range requiredFields {
			field := gin.H{
				"name":     f.Name,
				"label":    f.Label,
				"type":     f.Type,
				"required": true,
			}
			if f.Placeholder != "" {
				field["placeholder"] = f.Placeholder
			}
			if f.Hint != "" {
				field["hint"] = f.Hint
			}
			if len(f.Options) > 0 {
				field["options"] = f.Options
			}
			fields = append(fields, field)
		}

		for _, f := range optionalFields {
			field := gin.H{
				"name":     f.Name,
				"label":    f.Label,
				"type":     f.Type,
				"required": false,
			}
			if f.Placeholder != "" {
				field["placeholder"] = f.Placeholder
			}
			if f.Hint != "" {
				field["hint"] = f.Hint
			}
			if len(f.Options) > 0 {
				field["options"] = f.Options
			}
			fields = append(fields, field)
		}

		providerType := gin.H{
			"type":                            metadata.Type,
			"name":                            metadata.Name,
			"description":                     metadata.Description,
			"is_built_in":                     metadata.IsBuiltIn,
			"fields":                          fields,
			"supports_automatic_certificates": dnsprovider.SupportsAutomaticCertificates(provider),
		}

		if metadata.DocumentationURL != "" {
			providerType["documentation_url"] = metadata.DocumentationURL
		}

		types = append(types, providerType)
	}

	// Sort by type for stable, predictable output (registry.List already sorts, but explicit for safety)
	sort.Slice(types, func(i, j int) bool {
		return types[i]["type"].(string) < types[j]["type"].(string)
	})

	c.JSON(http.StatusOK, gin.H{
		"types": types,
	})
}
