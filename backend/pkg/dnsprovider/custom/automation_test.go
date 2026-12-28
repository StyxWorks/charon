package custom

import (
	"testing"

	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

// Only types with a module in the bundled Caddy may claim automatic certificates (GitHub #2488).
func TestSupportsAutomaticCertificates(t *testing.T) {
	for _, tt := range []struct {
		provider dnsprovider.ProviderPlugin
		want     bool
	}{
		{NewManualProvider(), false},
		{NewScriptProvider(), false},
		{NewWebhookProvider(), false},
		{NewRFC2136Provider(), true}, // does not implement AutomationReporter
	} {
		if got := dnsprovider.SupportsAutomaticCertificates(tt.provider); got != tt.want {
			t.Errorf("SupportsAutomaticCertificates(%s) = %v, want %v", tt.provider.Type(), got, tt.want)
		}
	}
}
