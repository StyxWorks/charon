package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"github.com/styxworks/hermes/transport"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
)

// matrixBotUserID asks the homeserver whose access token p has. The encryption module knows, but does not tell.
// It returns "" when there is no usable answer: a setup that worked does not fail because of this.
func (s *NotificationService) matrixBotUserID(ctx context.Context, p models.NotificationProvider) string {
	userID, err := s.matrixWhoami(ctx, settingText(p.OpenedSettings, "base_url"), settingText(p.OpenedSettings, "access_token"))
	if err != nil {
		logger.Log().WithError(err).WithField("provider_id", p.ID).Warn("Matrix encryption: the bot's own user ID could not be read")
		return ""
	}
	return userID
}

// matrixWhoami returns the user of an access token. Its errors hold no text of the server and no address.
func (s *NotificationService) matrixWhoami(ctx context.Context, baseURL, accessToken string) (string, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	client, err := s.matrixE2EEWrapper().HTTPClient(baseURL, transport.HTTPClientLimits{})
	if err != nil {
		return "", fmt.Errorf("homeserver client: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/_matrix/client/v3/account/whoami", http.NoBody)
	if err != nil {
		return "", errors.New("the whoami request could not be made")
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("the whoami request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("whoami answered with status %d", resp.StatusCode)
	}
	var who struct {
		UserID string `json:"user_id"`
	}
	if json.NewDecoder(resp.Body).Decode(&who) != nil || !isMatrixUserID(who.UserID) {
		return "", errors.New("whoami answered with no user ID")
	}
	return who.UserID, nil
}

// canResetMatrixUser reports whether forgetting the pinned identity of a skipped recipient may help. It is false
// for the bot itself, and for everyone while the bot's ID is not known.
func canResetMatrixUser(row *models.MatrixE2EEState, skipped e2ee.Skipped) bool {
	return (skipped.Reason == e2ee.SkipIdentityChanged || skipped.Reason == e2ee.SkipDeviceKeyChanged) &&
		row != nil && row.BotUserID != "" && row.BotUserID != skipped.UserID &&
		slices.Contains(row.AllowedUsers, skipped.UserID)
}
