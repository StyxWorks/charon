package handlers

import (
	"errors"
	"log"
	"maps"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
)

// FeatureFlagsHandler exposes simple DB-backed feature flags with env fallback. The Cerberus flag is a security switch and
// is written through the same switch writer as the settings API.
type FeatureFlagsHandler struct {
	DB       *gorm.DB
	switches switchWriter
}

// NewFeatureFlagsHandler returns the handler. caddyMgr and cerberus are the proxy apply and the Cerberus cache that a
// Cerberus flag write uses; either may be nil.
func NewFeatureFlagsHandler(db *gorm.DB, caddyMgr CaddyConfigManager, cerberus CacheInvalidator) *FeatureFlagsHandler {
	return &FeatureFlagsHandler{
		DB:       db,
		switches: switchWriter{db: db, caddy: caddyMgr, cerberus: cerberus},
	}
}

// coreFlagDefaults are the non-notification flags the endpoint exposes, with the value used when no setting exists.
var coreFlagDefaults = map[string]bool{
	"feature.cerberus.enabled":            false, // Cerberus OFF by default (per diagnostic fix)
	"feature.uptime.enabled":              true,  // Uptime enabled by default
	"feature.crowdsec.console_enrollment": false,
}

// notificationFlagDefaults are the provider type switches. They come from the same table dispatch reads, so the
// endpoint reports the value sending uses.
var notificationFlagDefaults = services.NotificationFeatureFlagDefaults()

// defaultFlagValues maps every flag the endpoint reports to its default.
var defaultFlagValues = buildDefaultFlagValues()

// defaultFlags lists the exposed flag keys in sorted order.
var defaultFlags = sortedFlagKeys(defaultFlagValues)

func buildDefaultFlagValues() map[string]bool {
	values := maps.Clone(coreFlagDefaults)
	maps.Copy(values, notificationFlagDefaults)
	return values
}

func sortedFlagKeys(values map[string]bool) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// envFlagValue reads a core flag from the environment. It tries the full key, then the key without its "feature."
// prefix. Provider switches never reach it, because sending does not read the environment.
func envFlagValue(key string) (value, found bool) {
	names := []string{strings.ToUpper(strings.ReplaceAll(key, ".", "_"))}
	if short, ok := strings.CutPrefix(key, "feature."); ok {
		names = append(names, strings.ToUpper(strings.ReplaceAll(short, ".", "_")))
	}
	for _, name := range names {
		if ev, ok := os.LookupEnv(name); ok {
			if bv, err := strconv.ParseBool(ev); err == nil {
				return bv, true
			}
			return ev == "1", true
		}
	}
	return false, false
}

// GetFlags returns a map of feature flag -> bool. DB setting takes precedence
// and falls back to environment variables if present.
func (h *FeatureFlagsHandler) GetFlags(c *gin.Context) {
	// Phase 0: Performance instrumentation
	startTime := time.Now()
	defer func() {
		latency := time.Since(startTime).Milliseconds()
		log.Printf("[METRICS] GET /feature-flags: %dms", latency)
	}()

	result := make(map[string]bool)

	// Phase 1: Batch query optimization - fetch all flags in single query (eliminating N+1)
	var settings []models.Setting
	if err := h.DB.Where("key IN ?", defaultFlags).Find(&settings).Error; err != nil {
		log.Printf("[ERROR] Failed to fetch feature flags: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch feature flags"})
		return
	}

	// Build map for O(1) lookup
	settingsMap := make(map[string]models.Setting)
	for _, s := range settings {
		settingsMap[s.Key] = s
	}

	// Process all flags using the map
	for _, key := range defaultFlags {
		// Check if flag exists in DB
		if s, exists := settingsMap[key]; exists {
			v := strings.ToLower(strings.TrimSpace(s.Value))
			result[key] = v == "1" || v == "true" || v == "yes"
			continue
		}

		// Provider switches read only the stored setting, as sending does. Environment variables are not consulted.
		if _, isProviderSwitch := notificationFlagDefaults[key]; !isProviderSwitch {
			if bv, ok := envFlagValue(key); ok {
				result[key] = bv
				continue
			}
		}

		result[key] = defaultFlagValues[key]
	}

	c.JSON(http.StatusOK, result)
}

// UpdateFlags accepts a JSON object map[string]bool and upserts settings. The batch is atomic. When it includes the
// Cerberus flag, the flag goes through the switch writer together with the other flags, in one write-locked
// transaction, so a failed flag write rolls the switch back and a refused proxy apply restores every key in the batch.
func (h *FeatureFlagsHandler) UpdateFlags(c *gin.Context) {
	// Phase 0: Performance instrumentation
	startTime := time.Now()
	defer func() {
		latency := time.Since(startTime).Milliseconds()
		log.Printf("[METRICS] PUT /feature-flags: %dms", latency)
	}()

	var payload map[string]bool
	if !bindJSON(c, &payload) {
		return
	}

	cerberusOn, cerberusRequested := payload[models.CerberusFeatureSettingKey]
	delete(payload, models.CerberusFeatureSettingKey)
	writeFlags := func(tx *gorm.DB) error { return upsertFlags(tx, payload) }

	if !cerberusRequested {
		if err := h.DB.Transaction(writeFlags); err != nil {
			log.Printf("[ERROR] Failed to update feature flags: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update feature flags"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
		return
	}

	batchKeys := make([]string, 0, len(payload))
	for key := range payload {
		batchKeys = append(batchKeys, key)
	}
	err := h.switches.writeBatch(c.Request.Context(), auditActor(c), models.CerberusFeatureSettingKey, cerberusOn, batchKeys, writeFlags)
	switch {
	case errors.Is(err, errSwitchApplyFailed):
		log.Printf("[ERROR] Failed to apply feature flags: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": msgModuleApplyFailed})
		return
	case err != nil:
		log.Printf("[ERROR] Failed to update feature flags: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update feature flags"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// upsertFlags stores the flags in payload that are declared in defaultFlags, as feature settings. Other keys are ignored,
// so the handler cannot write arbitrary settings.
func upsertFlags(tx *gorm.DB, payload map[string]bool) error {
	for k, v := range payload {
		if !slices.Contains(defaultFlags, k) {
			continue
		}
		s := models.Setting{Key: k, Value: strconv.FormatBool(v), Type: "bool", Category: "feature"}
		if err := tx.Where(models.Setting{Key: k}).Assign(s).FirstOrCreate(&s).Error; err != nil {
			return err
		}
	}
	return nil
}
