package caddy

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/sirupsen/logrus"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

// Tables an apply reads, next to models.SettingsTable. A table that does not exist yet reads as one without rows; see
// models.IsMissingTable.
const (
	redirectionHostsTable  = "redirection_hosts"
	securityConfigsTable   = "security_configs"
	securityRuleSetsTable  = "security_rule_sets"
	securityDecisionsTable = "security_decisions"
)

// moduleFlags says which parts of the security suite an apply switches on. Every module is off while Cerberus is off.
type moduleFlags struct {
	Cerberus  bool
	ACL       bool
	WAF       bool
	RateLimit bool
	CrowdSec  bool
}

// securityState is the stored security configuration one apply is built from.
type securityState struct {
	// config is the default SecurityConfig row, or the zero value when there is none.
	config    models.SecurityConfig
	flags     moduleFlags
	ruleSets  []models.SecurityRuleSet
	decisions []models.SecurityDecision
	// trustedProxies is the proxy-layer trust list in force, loopback included.
	trustedProxies []string
	// cookieDomain is the sign-in gateway cookie domain, or "" when none is set.
	cookieDomain string
}

// readSecurityState reads the stored security configuration. A missing row, key or table means "not set", and the next
// source in the precedence decides. Every other read error is returned, because a configuration built without the
// unread value could leave out a protection that is switched on. A failed read of rule sets that the configuration for
// hosts does not use is only logged. This function writes nothing.
func (m *Manager) readSecurityState(hosts []models.ProxyHost) (securityState, error) {
	var state securityState

	row, err := m.defaultSecurityRow()
	if err != nil {
		return securityState{}, fmt.Errorf("read security settings: %w", err)
	}
	if row != nil {
		state.config = *row
	}

	state.flags, err = m.computeEffectiveFlags(row)
	if err != nil {
		return securityState{}, fmt.Errorf("read security settings: %w", err)
	}

	err = m.db.Find(&state.ruleSets).Error
	if err != nil && !models.IsMissingTable(err, securityRuleSetsTable) {
		if needsRuleSets(state.flags, hosts) {
			return securityState{}, fmt.Errorf("read WAF rule sets: %w", err)
		}
		logger.Log().WithError(err).Warn("WAF rule sets could not be read; the WAF is off, so the proxy does not need them")
		state.ruleSets = nil
	}
	err = m.db.Order("created_at desc").Find(&state.decisions).Error
	if err != nil && !models.IsMissingTable(err, securityDecisionsTable) {
		return securityState{}, fmt.Errorf("read security decisions: %w", err)
	}
	state.trustedProxies, err = m.trustedProxyRanges()
	if err != nil {
		return securityState{}, fmt.Errorf("read trusted proxies: %w", err)
	}
	if m.forwardAuthCookieDomain != nil {
		state.cookieDomain, err = m.forwardAuthCookieDomain()
		if err != nil && !models.IsMissingTable(err, models.SettingsTable) {
			return securityState{}, fmt.Errorf("read sign-in cookie domain: %w", err)
		}
	}
	return state, nil
}

// needsRuleSets reports whether the configuration uses the stored rule sets: the WAF is on, or an enabled host names
// one in its own advanced configuration, which the WAF switch does not govern.
func needsRuleSets(flags moduleFlags, hosts []models.ProxyHost) bool {
	return flags.WAF || slices.ContainsFunc(hosts, func(host models.ProxyHost) bool {
		return host.Enabled && hostNamesRuleset(&host)
	})
}

// defaultSecurityRow returns the default SecurityConfig row, or nil when there is none.
func (m *Manager) defaultSecurityRow() (*models.SecurityConfig, error) {
	row, err := models.FindDefaultSecurityConfig(m.db)
	switch {
	case err == nil:
		return &row, nil
	case errors.Is(err, gorm.ErrRecordNotFound), models.IsMissingTable(err, securityConfigsTable):
		return nil, nil
	default:
		return nil, err
	}
}

// computeEffectiveFlags decides which modules are on. For each one the settings key wins, then the default row (row is
// nil when there is none), then the static configuration. An error means a key could not be read and no flag is usable.
func (m *Manager) computeEffectiveFlags(row *models.SecurityConfig) (moduleFlags, error) {
	// Boot reads the same Cerberus decision through CerberusEnabledForProxy.
	cerberusOn, err := CerberusEnabledForProxy(m.db, m.securityCfg, row)
	if err != nil {
		return moduleFlags{}, err
	}

	// Without a row defaultRow is zero, which has no opinion on any module, and CrowdSec follows the static mode.
	defaultRow := models.SecurityConfig{}
	crowdSecRow := models.SecurityConfig{CrowdSecMode: m.securityCfg.CrowdSecMode}
	if row != nil {
		defaultRow, crowdSecRow = *row, *row
	}

	// Each resolver returns a fallback decision next to a read error. An apply does not use it.
	waf, err := models.WAFEnabled(m.db, defaultRow, models.StaticWAFEnabled(m.securityCfg.WAFMode))
	if err != nil {
		return moduleFlags{}, err
	}
	rateLimit, err := models.RateLimitEnabled(m.db, defaultRow, m.securityCfg.RateLimitMode == "enabled")
	if err != nil {
		return moduleFlags{}, err
	}
	acl, err := models.ACLEnabled(m.db, m.securityCfg.ACLMode == "enabled")
	if err != nil {
		return moduleFlags{}, err
	}
	crowdSec, err := models.CrowdSecEnabled(m.db, crowdSecRow)
	if err != nil {
		return moduleFlags{}, err
	}

	if !cerberusOn {
		return moduleFlags{}, nil
	}
	return moduleFlags{Cerberus: true, ACL: acl, WAF: waf, RateLimit: rateLimit, CrowdSec: crowdSec}, nil
}

// refuseUnreadableSecurity ends an apply whose security state could not be read, and returns its error.
//
// When this process has applied a configuration, Caddy keeps running it untouched. Before that Caddy runs the empty
// configuration the container starts it with, so the last saved configuration is loaded instead. Caddy accepted that
// one, so the protections it was saved with are in force. The result is still an error, because the configuration does
// not come from the current settings. It wraps ErrRollbackFailed when nothing could be loaded.
func (m *Manager) refuseUnreadableSecurity(ctx context.Context, readErr error) error {
	if m.lastApplied.Load() != nil {
		return readErr
	}
	if err := m.rollback(ctx); err != nil {
		m.logStartNotice(logger.Log().WithError(readErr).WithField("restore_error", err.Error()), logrus.ErrorLevel,
			"Security settings could not be read and no saved proxy configuration could be loaded; "+
				"sites may stay offline until the settings can be read")
		return fmt.Errorf("%w, %w: %v", readErr, ErrRollbackFailed, err)
	}
	m.logStartNotice(logger.Log().WithError(readErr), logrus.WarnLevel,
		"Security settings could not be read; the last saved proxy configuration is in use until an apply can read them")
	return fmt.Errorf("%w (the last saved configuration is in use)", readErr)
}

// logStartNotice logs message unless it was the last one logged here. Start-up tries a refused apply several times.
func (m *Manager) logStartNotice(entry *logrus.Entry, level logrus.Level, message string) {
	if m.startNotice == message {
		return
	}
	m.startNotice = message
	entry.Log(level, message)
}
