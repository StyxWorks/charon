package services

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestThirdPartyNoticesVersionsMatchGoMod keeps the versions named in THIRD_PARTY_NOTICES.md
// equal to the ones built into the binary, so a dependency bump cannot leave the notice stale.
func TestThirdPartyNoticesVersionsMatchGoMod(t *testing.T) {
	gomod, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	require.NoError(t, err)
	notices, err := os.ReadFile(filepath.Join("..", "..", "..", "THIRD_PARTY_NOTICES.md"))
	require.NoError(t, err)

	for _, module := range []string{"maunium.net/go/mautrix", "go.mau.fi/util"} {
		quoted := regexp.QuoteMeta(module)
		required := regexp.MustCompile(`(?m)^(?:require)?\s+` + quoted + ` (v\S+)`).FindSubmatch(gomod)
		require.NotNil(t, required, "%s is not required in go.mod", module)
		noticed := regexp.MustCompile("(?m)^\\| `" + quoted + "` \\| (v\\S+) \\|").FindSubmatch(notices)
		require.NotNil(t, noticed, "%s has no row in THIRD_PARTY_NOTICES.md", module)
		assert.Equal(t, string(required[1]), string(noticed[1]), module)
	}
}
