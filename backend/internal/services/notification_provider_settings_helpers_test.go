package services

import "github.com/styxworks/charon/backend/internal/models"

// storeProviderSettings puts the settings of a generated type into the stored columns of p, unencrypted form.
// Production code passes the version itself.
func (s *NotificationService) storeProviderSettings(p *models.NotificationProvider, values map[string]any) error {
	return sealSettingsIntoColumns(s.secrets, p, values, sealedSettingsVersion)
}
