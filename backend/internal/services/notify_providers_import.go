package services

// The blank import registers every provider the Hermes module ships, so that notify.New can construct it and
// notify.Describe can describe it. Registering a type does not switch it on: the provider catalogue
// (notification_provider_catalog.go) decides which registered types Charon can offer, and a type that is new to
// Charon starts switched off until an admin switches it on.
import _ "github.com/styxworks/hermes/providers/all"
