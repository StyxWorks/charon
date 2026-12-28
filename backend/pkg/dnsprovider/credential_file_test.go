package dnsprovider

import "testing"

func TestCredentialPathKey(t *testing.T) {
	key := CredentialPathKey("service_account_json")
	if key == CredentialPathKey("other") {
		t.Error("two fields share one key")
	}
	if !IsCredentialPathKey(key) {
		t.Errorf("%q is not recognized as reserved", key)
	}
	for _, field := range []string{"service_account_json", "api_token", ""} {
		if IsCredentialPathKey(field) {
			t.Errorf("the field name %q is taken as reserved", field)
		}
	}
}
