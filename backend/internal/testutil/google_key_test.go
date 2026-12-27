package testutil

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGoogleServiceAccountKey(t *testing.T) {
	var key map[string]any
	require.NoError(t, json.Unmarshal([]byte(GoogleServiceAccountKey(map[string]any{"project_id": nil, "client_id": "1"})), &key))
	require.Equal(t, GoogleKeySecret, key["private_key"])
	require.Equal(t, "1", key["client_id"])
	require.NotContains(t, key, "project_id")
	require.Panics(t, func() { GoogleServiceAccountKey(map[string]any{"type": func() {}}) })
}
