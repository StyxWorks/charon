package handlers

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/styxworks/charon/backend/internal/services"
)

// A test send refused only because the server is private and the opt-in is off gets its own code, not the
// generic "URL invalid" text.
func TestClassifyProviderTestFailure_PrivateDestinationDisabled(t *testing.T) {
	code, category, message := classifyProviderTestFailure("webhook", fmt.Errorf("test send: %w", services.ErrPrivateDestinationDisabled))

	assert.Equal(t, "PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED", code)
	assert.Equal(t, "validation", category)
	assert.Equal(t, `This server is on a private network. An admin can turn on "Allow notification servers on my private network" on the Notifications page.`, message)
}
