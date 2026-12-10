package service

import (
	"slices"
	"sync/atomic"
)

// Account error decisions share the settings cache without passing a service
// through the gateway and scheduler call chains.
var accountErrorPolicyDefaultsService atomic.Pointer[SettingService]

func currentAccountErrorPolicyDefaults() AccountErrorPolicyDefaults {
	if settings := accountErrorPolicyDefaultsService.Load(); settings != nil && settings.settingRepo != nil {
		return settings.accountErrorPolicyDefaultsCached()
	}
	return AccountErrorPolicyDefaults{}
}

func (a *Account) hasCustomErrorCodesEnabled() bool {
	if a.Type != AccountTypeAPIKey {
		return false
	}
	enabled, exists := a.Credentials["custom_error_codes_enabled"]
	if !exists {
		// A marker-only configuration keeps custom handling disabled on older versions.
		return a.usesSystemDefaultCustomErrorCodes()
	}
	value, _ := enabled.(bool)
	return value
}

func (a *Account) usesSystemDefaultCustomErrorCodes() bool {
	useSystemDefault, _ := a.Credentials["custom_error_codes_use_system_default"].(bool)
	return useSystemDefault
}

// customErrorCodeDecision uses one settings snapshot for the enabled and match
// checks so clearing a system list cannot turn a concurrent miss into a match.
func (a *Account) customErrorCodeDecision(statusCode int) (enabled, shouldHandle bool) {
	if !a.hasCustomErrorCodesEnabled() {
		return false, true
	}
	if a.usesSystemDefaultCustomErrorCodes() {
		codes := currentAccountErrorPolicyDefaults().CustomErrorCodes
		return len(codes) > 0, len(codes) == 0 || slices.Contains(codes, statusCode)
	}
	codes := a.GetCustomErrorCodes()
	return true, len(codes) == 0 || slices.Contains(codes, statusCode)
}
