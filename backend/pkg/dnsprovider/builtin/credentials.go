package builtin

import (
	"fmt"
	"strings"
)

// credential returns a stored value without the whitespace that pasting often adds.
func credential(creds map[string]string, field string) string {
	return strings.TrimSpace(creds[field])
}

// requireCredentials refuses the first field that is missing or blank.
func requireCredentials(creds map[string]string, fields ...string) error {
	for _, field := range fields {
		if credential(creds, field) == "" {
			return fmt.Errorf("%s is required", field)
		}
	}
	return nil
}
