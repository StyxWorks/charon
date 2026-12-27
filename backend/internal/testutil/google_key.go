package testutil

import "encoding/json"

// GoogleKeySecret is the private key text in every fake Google service account key.
const GoogleKeySecret = "fake-google-private-key" // #nosec G101 -- fake fixture, holds no key

// GoogleServiceAccountKey returns a fake Google service account key file. Each change sets a field, or removes it when
// the value is nil.
func GoogleServiceAccountKey(changes map[string]any) string {
	key := map[string]any{ // #nosec G101 -- fake fixture, holds no key
		"type":         "service_account", // nosemgrep: generic.secrets.security.detected-google-gcm-service-account.detected-google-gcm-service-account -- fake fixture, holds no key
		"project_id":   "key-project",
		"private_key":  GoogleKeySecret,
		"client_email": "charon@key-project.iam.gserviceaccount.com",
		"token_uri":    "https://oauth2.googleapis.com/token",
	}
	for field, value := range changes {
		if value == nil {
			delete(key, field)
		} else {
			key[field] = value
		}
	}
	raw, err := json.Marshal(key)
	if err != nil {
		panic("testutil: marshal the fake Google key: " + err.Error())
	}
	return string(raw)
}
