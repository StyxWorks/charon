package services

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/models"
)

// settingsRequest is what a create or update asks for: checked values, and the stored secrets to remove.
type settingsRequest struct {
	values map[string]any
	clear  []string
	// replace: values are the whole set of non-secret settings, so one that is missing is unset.
	replace bool
	// legacy: the client did not send settings, so errors name the url and token fields it knows.
	legacy bool
	// reseal: encryption is turned on or off, so the settings are stored again even when none changed.
	reseal bool
}

func (r *settingsRequest) accountsFor(key string) bool {
	return settingIsSet(r.values, key) || slices.Contains(r.clear, key)
}

// currentSettings are the settings of a stored provider. unreadable names the saved secrets that could not be
// opened, which values lacks.
type currentSettings struct {
	values     map[string]any
	unreadable []string
	// sealedKeys are the settings kept in the credential. A client sees only their names, so one it does not
	// send is kept, even when the current description no longer marks it secret.
	sealedKeys []string
}

func (c *currentSettings) hasSecret(key string) bool {
	return settingIsSet(c.values, key) || slices.Contains(c.unreadable, key)
}

// newSettingsRequest reads the settings of a request in either shape: settings and clear_settings, or the older
// url, token and clear_token. sealedKeys names the settings the stored row keeps in its credential.
func newSettingsRequest(spec providerTypeSpec, p *models.NotificationProvider, sealedKeys []string) (settingsRequest, error) {
	sentSettings := p.Settings != nil || len(p.ClearSettings) > 0
	sentColumns := strings.TrimSpace(p.URL) != "" || strings.TrimSpace(p.Token) != "" || p.ClearToken
	switch {
	case sentSettings && sentColumns:
		return settingsRequest{}, &ProviderValidationError{Field: "settings", Message: "Send settings, or url and token, not both"}
	case sentSettings:
		return readSettingsRequest(spec, p, sealedKeys)
	default:
		return readColumnsRequest(spec, p)
	}
}

func readSettingsRequest(spec providerTypeSpec, p *models.NotificationProvider, sealedKeys []string) (settingsRequest, error) {
	req := settingsRequest{replace: p.Settings != nil, clear: p.ClearSettings}
	var err error
	if req.values, err = normalizeProviderSettings(spec, p.Settings); err != nil {
		return req, err
	}
	for _, key := range req.clear {
		setting, ok := findSetting(spec, key)
		switch {
		case !ok:
			return req, settingError(key, "This provider type has no such setting")
		case !setting.Secret && !slices.Contains(sealedKeys, key):
			return req, settingError(key, "Only a saved secret can be removed this way. Leave the field blank instead")
		case setting.Required:
			return req, settingError(key, "This provider needs this value, so it cannot be removed")
		case settingIsSet(req.values, key):
			return req, settingError(key, "Remove the saved value or enter a new one, not both")
		}
	}
	return req, nil
}

// readColumnsRequest maps the older request shape. A blank value counts as not sent, so a client that reads a
// provider and writes it back erases nothing.
func readColumnsRequest(spec providerTypeSpec, p *models.NotificationProvider) (settingsRequest, error) {
	req := settingsRequest{legacy: true}
	if _, established := establishedGeneratedTypes[spec.Type]; !established {
		if strings.TrimSpace(p.URL) != "" || strings.TrimSpace(p.Token) != "" || p.ClearToken {
			return req, &ProviderValidationError{Field: "settings", Message: "This provider type takes its values in settings"}
		}
		req.legacy = false
	}
	sent := legacyProviderSettings(spec.Type, p.URL, p.Token)
	maps.DeleteFunc(sent, func(_ string, value any) bool { return isBlankText(value) })
	var err error
	if req.values, err = normalizeProviderSettings(spec, sent); err != nil {
		return req, err
	}
	if !p.ClearToken {
		return req, nil
	}
	if strings.TrimSpace(p.Token) != "" {
		return req, &ProviderValidationError{Field: "token", Message: "Clear the saved token or enter a new one, not both"}
	}
	for _, key := range legacyCredentialKeys(spec.Type) {
		if setting, ok := findSetting(spec, key); ok && setting.Required {
			return req, &ProviderValidationError{Field: "token", Message: "This provider needs its token, so the token cannot be removed"}
		}
		req.clear = append(req.clear, key)
	}
	return req, nil
}

// legacyCredentialKeys returns the settings that an older row of the type keeps in its credential.
func legacyCredentialKeys(providerType string) []string {
	const marker = "x"
	var keys []string
	for key, value := range legacyProviderSettings(providerType, "", marker) {
		if value == marker {
			keys = append(keys, key)
		}
	}
	return keys
}

// requestFieldError names a refused setting the way the client sent it: url or token for the older request
// shape, settings.<key> otherwise.
func requestFieldError(spec providerTypeSpec, legacy bool, err error) error {
	var validationErr *ProviderValidationError
	if err == nil || !errors.As(err, &validationErr) {
		return err
	}
	renamed := *validationErr
	if !legacy {
		// The topic check is shared with Send Test and names the url column.
		if validationErr.Field == providerURLField {
			renamed.Field = settingFieldPrefix + providerURLField
		}
		return &renamed
	}
	key, isSetting := strings.CutPrefix(validationErr.Field, settingFieldPrefix)
	if !isSetting {
		return err
	}
	if slices.Contains(legacyCredentialKeys(spec.Type), key) {
		renamed.Field = "token"
	} else {
		renamed.Field = providerURLField
	}
	return &renamed
}

// currentProviderSettings opens the settings of a stored provider. A credential that cannot be opened is not an
// error here: the names of the secrets it holds are reported instead.
func (s *NotificationService) currentProviderSettings(spec providerTypeSpec, stored models.NotificationProvider) (currentSettings, error) {
	sealedKeys := storedSecretKeys(spec, stored)
	opened, err := s.providerWithCredential(stored)
	if err == nil {
		return currentSettings{values: opened.OpenedSettings, sealedKeys: sealedKeys}, nil
	}
	if !errors.Is(err, ErrProviderCredentialUnreadable) {
		return currentSettings{}, err
	}
	readable, err := readProviderSettings(stored, "")
	if err != nil {
		return currentSettings{}, err
	}
	current := currentSettings{values: readable, sealedKeys: sealedKeys}
	for _, key := range sealedKeys {
		if !settingIsSet(readable, key) {
			current.unreadable = append(current.unreadable, key)
		}
	}
	return current, nil
}

// mergeSettings applies a request to the current settings and reports whether anything changed. A change must
// account for every saved secret that could not be read, so none is dropped silently.
func mergeSettings(spec providerTypeSpec, current *currentSettings, req *settingsRequest) (merged map[string]any, changed bool, err error) {
	merged = make(map[string]any, len(current.values)+len(req.values))
	for i := range spec.Settings {
		key := spec.Settings[i].Key
		value, set := current.values[key]
		unset := req.replace && !spec.Settings[i].Secret && !slices.Contains(current.sealedKeys, key)
		if !set || unset || slices.Contains(req.clear, key) {
			continue
		}
		merged[key] = value
	}
	maps.Copy(merged, req.values)

	changed = req.reseal || !settingsEqual(spec, current.values, merged) || slices.ContainsFunc(current.unreadable, req.accountsFor)
	if !changed {
		return merged, false, nil
	}
	for _, key := range current.unreadable {
		if req.accountsFor(key) {
			continue
		}
		message := "The saved value could not be read. Enter it again, or remove it"
		if setting, ok := findSetting(spec, key); ok && setting.Required {
			message = "The saved value could not be read. Enter it again"
		}
		return nil, true, settingError(key, message)
	}
	return merged, true, nil
}

// prepareGeneratedSave checks a create or update of a generated type and puts what will be stored into the
// columns of provider. existing is the stored row on update and nil on create. It reports whether the settings
// changed; when they did not, provider carries the stored columns untouched and its settings were not checked
// again, so a provider with an old invalid value can still be renamed or switched off. rebound reports that the
// access token or homeserver of an existing Matrix provider changed.
func (s *NotificationService) prepareGeneratedSave(ctx context.Context, spec providerTypeSpec, provider, existing *models.NotificationProvider) (changed, rebound bool, err error) {
	var current currentSettings
	if existing != nil {
		if current, err = s.currentProviderSettings(spec, *existing); err != nil {
			return false, false, err
		}
	}
	version := settingsVersionFor(spec.Type, provider.Encryption, existing)
	req, err := newSettingsRequest(spec, provider, current.sealedKeys)
	if err != nil {
		return false, false, requestFieldError(spec, req.legacy, err)
	}
	if existing == nil {
		req.clear = nil // nothing is stored yet
	}
	req.reseal = existing != nil && (version == encryptedSettingsVersion) != (existing.SettingsVersion == encryptedSettingsVersion)
	merged, changed, err := mergeSettings(spec, &current, &req)
	if err != nil {
		return false, false, requestFieldError(spec, req.legacy, err)
	}
	changed = changed || existing == nil
	if changed {
		if err := s.checkChangedSettings(spec, provider, &current, merged, &req); err != nil {
			return false, false, requestFieldError(spec, req.legacy, err)
		}
	}

	// The topic depends on the address and the template, so a change to either checks it. The selection is compared
	// first, because the template check rewrites the selector.
	checkTopic := changed || (!templateSelectionUnchanged(provider, existing) && len(current.unreadable) == 0)
	if err := s.validateCustomProviderTemplate(ctx, provider, existing); err != nil {
		return false, false, err
	}
	if checkTopic && spec.Type == "ntfy" {
		form := *provider
		form.OpenedSettings = merged
		if err := s.checkNtfyTopic(form, realisticProbeMessages(form.Type)); err != nil {
			return false, false, requestFieldError(spec, req.legacy, err)
		}
	}

	provider.Settings, provider.ClearSettings, provider.OpenedSettings = nil, nil, nil
	if changed {
		rebound = existing != nil && spec.Type == matrixProviderType && matrixConnectionChanged(&current, merged)
		return true, rebound, sealSettingsIntoColumns(s.secrets, provider, merged, version)
	}
	provider.URL, provider.LegacyURL, provider.Token = existing.URL, existing.LegacyURL, ""
	provider.ServiceConfig, provider.SettingsVersion = existing.ServiceConfig, existing.SettingsVersion
	provider.TokenEnc, provider.TokenKeyVersion, provider.LegacyToken = existing.TokenEnc, existing.TokenKeyVersion, existing.LegacyToken
	return false, false, nil
}

// checkChangedSettings runs every check on settings that are about to be stored.
func (s *NotificationService) checkChangedSettings(spec providerTypeSpec, provider *models.NotificationProvider, current *currentSettings, merged map[string]any, req *settingsRequest) error {
	if err := checkRequiredSettings(spec, merged); err != nil {
		return err
	}
	if spec.Type == matrixProviderType {
		if err := checkMatrixAccessToken(merged); err != nil {
			return err
		}
	}
	if err := s.checkSettingsOffline(spec, provider, merged); err != nil {
		return err
	}
	if err := s.checkAddressSettings(spec, merged); err != nil {
		return err
	}
	return checkSecretsAfterMove(spec, current, merged, req)
}

// checkSettingsOffline builds the real sender from the settings, without sending or resolving anything, so a
// value the provider can never use is refused on save (GitHub #2439).
func (s *NotificationService) checkSettingsOffline(spec providerTypeSpec, provider *models.NotificationProvider, merged map[string]any) error {
	probe, err := s.resolveSavedTemplate(*provider)
	if err != nil {
		// The template check reports this. A send falls back to the same built-in template.
		probe.Template, probe.Config = "minimal", ""
	}
	probe.OpenedSettings = merged
	w, _ := newPreviewCaptureWrapper()
	_, err = buildNotifySender(probe, w)
	if err == nil || isNtfyURLSettingError(err) {
		// An ntfy address the module refuses is answered by the address check or the topic check, which both
		// follow and say more.
		return nil
	}
	var settingErr *notify.SettingError
	if errors.As(err, &settingErr) && offersSetting(spec, settingErr.Key) {
		return &ProviderValidationError{Field: settingFieldPrefix + settingErr.Key, Message: settingErr.Error(), Err: err}
	}
	return legacyProviderValidationError(err)
}

// checkAddressSettings checks every server address. The scheme, name and address policy apply where the admin
// types in the server; the module fixes the host of every other type.
func (s *NotificationService) checkAddressSettings(spec providerTypeSpec, values map[string]any) error {
	for i := range spec.Settings {
		setting := &spec.Settings[i]
		if setting.Type != notify.InputURL || roleOfSetting(spec.Type, setting) != roleAddress || !settingIsSet(values, setting.Key) {
			continue
		}
		field := settingFieldPrefix + setting.Key
		address := settingText(values, setting.Key)
		var err error
		direct, isDirect := directProviderFor(spec.Type)
		switch {
		case isDirect:
			err = validateDirectDestination(direct, address, s.addressPolicyFor(spec.Type), field)
		case spec.SelfHosted:
			err = validateProviderDestination(address, s.addressPolicyFor(spec.Type), field)
		default:
			_, err = checkDestinationShape(address, field)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// checkSecretsAfterMove refuses a change of server that would send a saved secret to the new one. Each other
// stored secret must be in the request again, or be removed by it. A changed recipient, such as a chat ID, is
// no such change: the credential still goes to the same server.
func checkSecretsAfterMove(spec providerTypeSpec, current *currentSettings, merged map[string]any, req *settingsRequest) error {
	for i := range spec.Settings {
		address := &spec.Settings[i]
		if roleOfSetting(spec.Type, address) != roleAddress {
			continue
		}
		before, after := addressText(address, current.values), addressText(address, merged)
		moved := before != after
		if address.Type == notify.InputURL {
			moved = originChanged(before, after)
		}
		if !moved {
			continue
		}
		for j := range spec.Settings {
			secret := &spec.Settings[j]
			if j == i || !secret.Secret || !current.hasSecret(secret.Key) || req.accountsFor(secret.Key) {
				continue
			}
			message := fmt.Sprintf("Enter this value again when changing %q", settingLabel(spec, address.Key))
			if !secret.Required {
				message = fmt.Sprintf("Enter this value again, or remove it, when changing %q", settingLabel(spec, address.Key))
			}
			return settingError(secret.Key, message)
		}
	}
	return nil
}
