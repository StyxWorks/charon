package services

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/security/forwardauth"
)

// createAccountWithID stores an enabled account with an explicit ID, so a test can set the ID explicitly.
func createAccountWithID(t *testing.T, service *AuthService, id uint, email string) *models.User {
	t.Helper()
	user := &models.User{ID: id, UUID: uuid.NewString(), Email: email, Name: email, Role: models.RoleUser}
	require.NoError(t, service.db.Create(user).Error)
	require.NoError(t, service.db.Model(&models.User{}).Where("id = ?", id).Update("enabled", true).Error)
	user.Enabled = true
	return user
}

// TestAuthService_SessionToken_CarriesAccountUUID proves a session token names the account it was issued to.
func TestAuthService_SessionToken_CarriesAccountUUID(t *testing.T) {
	service, user, session := newForwardAuthTestService(t)

	claims, err := service.ValidateToken(session)
	require.NoError(t, err)
	assert.Equal(t, user.UUID, claims.UserUUID)
}

// TestAuthService_ForwardAuthToken_CarriesAccountUUID proves a forward-auth token names the account it was issued to.
func TestAuthService_ForwardAuthToken_CarriesAccountUUID(t *testing.T) {
	service, user, _ := newForwardAuthTestService(t)
	token, err := service.GenerateForwardAuthToken(user, forwardAuthTestDomain)
	require.NoError(t, err)

	claims, err := service.ParseForwardAuthToken(token)
	require.NoError(t, err)
	assert.Equal(t, user.UUID, claims.UserUUID)
}

// TestAuthService_SessionToken_BoundToAccountUUID proves a session token authenticates only the account whose UUID it names.
// An account stored later under the same numeric ID does not match it.
func TestAuthService_SessionToken_BoundToAccountUUID(t *testing.T) {
	service, _, _ := newForwardAuthTestService(t)
	first := createAccountWithID(t, service, 40, "first@example.com")
	token, err := service.GenerateToken(first)
	require.NoError(t, err)

	require.NoError(t, service.db.Delete(&models.User{}, first.ID).Error)
	createAccountWithID(t, service, 40, "second@example.com")

	_, _, err = service.AuthenticateToken(token)
	assert.Error(t, err, "a token for the deleted account must not authenticate a different account")
}

// TestAuthService_ForwardAuthToken_BoundToAccountUUID is the forward-auth counterpart.
func TestAuthService_ForwardAuthToken_BoundToAccountUUID(t *testing.T) {
	service, _, _ := newForwardAuthTestService(t)
	first := createAccountWithID(t, service, 41, "first-fa@example.com")
	token, err := service.GenerateForwardAuthToken(first, forwardAuthTestDomain)
	require.NoError(t, err)

	require.NoError(t, service.db.Delete(&models.User{}, first.ID).Error)
	createAccountWithID(t, service, 41, "second-fa@example.com")

	_, _, err = service.AuthenticateForwardAuthToken(token)
	assert.Error(t, err, "a forward-auth token for the deleted account must not authenticate a different account")
}

// TestAuthService_SessionToken_WithoutAccountUUIDRefused proves a session token that names no account is refused, even
// when its ID and session version match the account.
func TestAuthService_SessionToken_WithoutAccountUUIDRefused(t *testing.T) {
	service, user, _ := newForwardAuthTestService(t)
	token := signTestToken(t, jwt.SigningMethodHS256, []byte(forwardAuthTestSecret), &Claims{
		UserID:           user.ID,
		Role:             string(user.Role),
		SessionVersion:   user.SessionVersion,
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)), Issuer: "charon"},
	})

	_, _, err := service.AuthenticateToken(token)
	assert.Error(t, err)
}

// TestAuthService_ForwardAuthToken_WithoutAccountUUIDRefused is the forward-auth counterpart.
func TestAuthService_ForwardAuthToken_WithoutAccountUUIDRefused(t *testing.T) {
	service, user, _ := newForwardAuthTestService(t)
	token := forwardAuthTokenFor(t, forwardAuthTestSecret, &Claims{
		UserID:           user.ID,
		Role:             string(user.Role),
		SessionVersion:   user.SessionVersion,
		CookieDomain:     forwardAuthTestDomain,
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)), Audience: jwt.ClaimStrings{forwardauth.Audience}},
	})

	_, _, err := service.AuthenticateForwardAuthToken(token)
	assert.Error(t, err)
}

// TestAuthService_TokenForAccountWithoutUUIDRefused proves that a token for an account whose row has no UUID is refused,
// since an empty claim cannot name it.
func TestAuthService_TokenForAccountWithoutUUIDRefused(t *testing.T) {
	db := setupAuthTestDB(t)
	service := NewAuthService(db, config.Config{JWTSecret: forwardAuthTestSecret})
	require.NoError(t, db.Create(&models.User{ID: 50, Email: "nouuid@example.com", Role: models.RoleUser, Enabled: true}).Error)
	require.NoError(t, db.Model(&models.User{}).Where("id = ?", 50).Update("uuid", nil).Error)
	user, err := service.GetUserByID(50)
	require.NoError(t, err)

	session, err := service.GenerateToken(user)
	require.NoError(t, err)
	_, _, err = service.AuthenticateToken(session)
	assert.Error(t, err)
}
