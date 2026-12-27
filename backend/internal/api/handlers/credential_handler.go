package handlers

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/styxworks/charon/backend/internal/services"
)

// CredentialHandler handles HTTP requests for DNS provider credentials.
type CredentialHandler struct {
	credentialService  services.CredentialService
	dnsProviderService services.DNSProviderService
	caddyManager       CaddyConfigManager
}

// NewCredentialHandler creates a new credential handler. caddyManager applies saved changes; nil applies nothing.
func NewCredentialHandler(credentialService services.CredentialService, dnsProviderService services.DNSProviderService, caddyManager CaddyConfigManager) *CredentialHandler {
	return &CredentialHandler{
		credentialService:  credentialService,
		dnsProviderService: dnsProviderService,
		caddyManager:       caddyManager,
	}
}

// resolveProviderID resolves the :id path param — accepting either a legacy
// numeric ID (back-compat) or the DNS provider's UUID, since DNSProviderResponse
// never exposes the internal numeric ID to clients — to the provider's internal
// numeric ID. On failure it writes the appropriate error response itself and
// returns ok=false so the caller can return immediately: 400 for a value that
// is neither a valid numeric ID nor a syntactically valid UUID, 404 for a
// well-formed but nonexistent one, and 500 for any other (e.g. storage) error.
func (h *CredentialHandler) resolveProviderID(c *gin.Context) (uint, bool) {
	providerID, err := h.dnsProviderService.ResolveID(c.Request.Context(), c.Param("id"))
	if err != nil {
		switch {
		case errors.Is(err, services.ErrDNSProviderNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "DNS provider not found"})
		case errors.Is(err, services.ErrInvalidDNSProviderIdentifier):
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid provider ID"})
		default:
			respondInternalError(c, "Could not look up the DNS provider.", err)
		}
		return 0, false
	}
	return providerID, true
}

// resolveCredentialID resolves the :cred_id path param — accepting either a
// legacy numeric ID (back-compat) or the credential's UUID, since
// DNSProviderCredential never exposes its internal numeric ID to clients —
// to the credential's internal numeric ID, scoped to providerID. On failure
// it writes the appropriate error response itself and returns ok=false so
// the caller can return immediately: 400 for a value that is neither a
// valid numeric ID nor a syntactically valid UUID, 404 for a well-formed
// but nonexistent one (including a UUID that belongs to a different
// provider), and 500 for any other (e.g. storage) error.
func (h *CredentialHandler) resolveCredentialID(c *gin.Context, providerID uint) (uint, bool) {
	credentialID, err := h.credentialService.ResolveID(c.Request.Context(), providerID, c.Param("cred_id"))
	if err != nil {
		switch {
		case errors.Is(err, services.ErrCredentialNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "Credential not found"})
		case errors.Is(err, services.ErrInvalidCredentialIdentifier):
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid credential ID"})
		default:
			respondInternalError(c, "Could not look up the credential.", err)
		}
		return 0, false
	}
	return credentialID, true
}

// List handles GET /api/v1/dns-providers/:id/credentials
func (h *CredentialHandler) List(c *gin.Context) {
	providerID, ok := h.resolveProviderID(c)
	if !ok {
		return
	}

	credentials, err := h.credentialService.List(c.Request.Context(), providerID)
	if err != nil {
		if errors.Is(err, services.ErrDNSProviderNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "DNS provider not found"})
			return
		}
		if errors.Is(err, services.ErrMultiCredentialNotEnabled) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Multi-credential mode not enabled for this provider"})
			return
		}
		respondInternalError(c, "Could not load the credentials.", err)
		return
	}

	jsonListForRole(c, http.StatusOK, credentials, credentialRedactedFields, nil)
}

// respondCredentialSaveError answers a failed create or update. A refused value is answered with its detail; any other
// error is logged and answered with fallback only.
func respondCredentialSaveError(c *gin.Context, err error, fallback string) {
	switch {
	case errors.Is(err, services.ErrDNSProviderNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "DNS provider not found"})
	case errors.Is(err, services.ErrCredentialNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Credential not found"})
	case errors.Is(err, services.ErrMultiCredentialNotEnabled):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Multi-credential mode not enabled for this provider"})
	case errors.Is(err, services.ErrInvalidProviderType), errors.Is(err, services.ErrInvalidCredentials), errors.Is(err, services.ErrInvalidPropagationTimeout):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, services.ErrEncryptionFailed):
		respondInternalError(c, "Failed to encrypt credentials", err)
	default:
		respondInternalError(c, fallback, err)
	}
}

// Create handles POST /api/v1/dns-providers/:id/credentials
func (h *CredentialHandler) Create(c *gin.Context) {
	providerID, ok := h.resolveProviderID(c)
	if !ok {
		return
	}

	var req services.CreateCredentialRequest
	if !bindJSON(c, &req) {
		return
	}

	credential, change, err := h.credentialService.Create(c.Request.Context(), providerID, req)
	if err != nil {
		respondCredentialSaveError(c, err, "Could not create the credential.")
		return
	}
	if !applyDNSChange(c, h.caddyManager, change) {
		return
	}

	c.JSON(http.StatusCreated, credential)
}

// Get handles GET /api/v1/dns-providers/:id/credentials/:cred_id
func (h *CredentialHandler) Get(c *gin.Context) {
	providerID, ok := h.resolveProviderID(c)
	if !ok {
		return
	}

	credentialID, ok := h.resolveCredentialID(c, providerID)
	if !ok {
		return
	}

	credential, err := h.credentialService.Get(c.Request.Context(), providerID, credentialID)
	if err != nil {
		if errors.Is(err, services.ErrCredentialNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Credential not found"})
			return
		}
		respondInternalError(c, "Could not load the credential.", err)
		return
	}

	jsonForRole(c, http.StatusOK, *credential, credentialRedactedFields, nil)
}

// Update handles PUT /api/v1/dns-providers/:id/credentials/:cred_id
func (h *CredentialHandler) Update(c *gin.Context) {
	providerID, ok := h.resolveProviderID(c)
	if !ok {
		return
	}

	credentialID, ok := h.resolveCredentialID(c, providerID)
	if !ok {
		return
	}

	var req services.UpdateCredentialRequest
	if !bindJSON(c, &req) {
		return
	}

	credential, change, err := h.credentialService.Update(c.Request.Context(), providerID, credentialID, req)
	if err != nil {
		respondCredentialSaveError(c, err, "Could not update the credential.")
		return
	}
	if !applyDNSChange(c, h.caddyManager, change) {
		return
	}

	c.JSON(http.StatusOK, credential)
}

// Delete handles DELETE /api/v1/dns-providers/:id/credentials/:cred_id
func (h *CredentialHandler) Delete(c *gin.Context) {
	providerID, ok := h.resolveProviderID(c)
	if !ok {
		return
	}

	credentialID, ok := h.resolveCredentialID(c, providerID)
	if !ok {
		return
	}

	change, err := h.credentialService.Delete(c.Request.Context(), providerID, credentialID)
	if err != nil {
		if errors.Is(err, services.ErrCredentialNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Credential not found"})
			return
		}
		respondInternalError(c, "Could not delete the credential.", err)
		return
	}
	if !applyDNSChange(c, h.caddyManager, change) {
		return
	}

	c.JSON(http.StatusNoContent, nil)
}

// Test handles POST /api/v1/dns-providers/:id/credentials/:cred_id/test
func (h *CredentialHandler) Test(c *gin.Context) {
	providerID, ok := h.resolveProviderID(c)
	if !ok {
		return
	}

	credentialID, ok := h.resolveCredentialID(c, providerID)
	if !ok {
		return
	}

	result, err := h.credentialService.Test(c.Request.Context(), providerID, credentialID)
	if err != nil {
		if errors.Is(err, services.ErrCredentialNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Credential not found"})
			return
		}
		respondInternalError(c, "Could not test the credential.", err)
		return
	}

	c.JSON(http.StatusOK, result)
}

// EnableMultiCredentials handles POST /api/v1/dns-providers/:id/enable-multi-credentials
func (h *CredentialHandler) EnableMultiCredentials(c *gin.Context) {
	providerID, ok := h.resolveProviderID(c)
	if !ok {
		return
	}

	change, err := h.credentialService.EnableMultiCredentials(c.Request.Context(), providerID)
	if err != nil {
		if errors.Is(err, services.ErrDNSProviderNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "DNS provider not found"})
			return
		}
		if errors.Is(err, services.ErrNoCredentialsToMigrate) {
			c.JSON(http.StatusBadRequest, gin.H{"error": services.ErrNoCredentialsToMigrate.Error()})
			return
		}
		respondInternalError(c, "Could not enable multiple credentials.", err)
		return
	}
	if !applyDNSChange(c, h.caddyManager, change) {
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Multi-credential mode enabled successfully"})
}

// credentialRedactedFields are the DNS credential metadata fields that only
// administrators may read: the raw last error and the zone scope.
var credentialRedactedFields = []string{"last_error", "zone_filter"}
