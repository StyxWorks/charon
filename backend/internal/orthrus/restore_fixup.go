package orthrus

import (
	"context"

	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/logger"
)

// RestoreFixup runs after a live restore and closes every live agent session. A session is checked against its key only
// when it connects, so a session that outlives a replaced credential would keep running on it. Agents reconnect with the
// key they hold.
func (s *OrthrusServer) RestoreFixup(_ context.Context, _ *gorm.DB) error {
	if s == nil {
		return nil // the agent tunnel feature is unavailable when its server did not start
	}
	s.sessions.Range(func(key, _ any) bool {
		agentUUID, _ := key.(string)
		if err := s.DisconnectAgent(agentUUID); err != nil {
			logger.Log().WithError(err).Warn("Agent session could not be closed after a restore")
		}
		return true
	})
	return nil
}
