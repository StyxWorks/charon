package testutil

import (
	"regexp"
	"testing"
)

func TestCloudflareToken(t *testing.T) {
	format := regexp.MustCompile(`^[A-Za-z0-9_-]{35,50}$`)
	for _, label := range []string{"", "token", "a-label-of-exactly-33-characters-"} {
		if token := CloudflareToken(label); !format.MatchString(token) {
			t.Errorf("CloudflareToken(%q) = %q is not well formed", label, token)
		}
	}
	if CloudflareToken("a") == CloudflareToken("b") {
		t.Error("different labels must give different tokens")
	}
}
