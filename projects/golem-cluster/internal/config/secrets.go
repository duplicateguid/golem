package config

import (
	"slices"
	"strings"
)

// secretKeyFragments mark a config key as sensitive, so a secret added to the
// schema later is protected by default.
var secretKeyFragments = []string{"password", "secret", "token", "credential"}

func isSecretKey(key string) bool {
	lower := strings.ToLower(key)
	return slices.ContainsFunc(secretKeyFragments, func(f string) bool { return strings.Contains(lower, f) })
}

// hasSecretValue reports whether v holds a non-empty value under a sensitive
// key, at any depth.
func hasSecretValue(v any) bool {
	switch typed := v.(type) {
	case map[string]any:
		for key, value := range typed {
			if (isSecretKey(key) && holdsSecret(value)) || hasSecretValue(value) {
				return true
			}
		}
		return false
	case map[any]any:
		return hasSecretValue(stringKeyed(typed))
	case []any:
		return slices.ContainsFunc(typed, hasSecretValue)
	}
	return false
}

// holdsSecret reports whether a value under a sensitive key carries a secret.
// Booleans are metadata (password-required: true), never a credential.
func holdsSecret(v any) bool {
	switch typed := v.(type) {
	case nil, bool:
		return false
	case string:
		return strings.TrimSpace(typed) != ""
	case map[string]any:
		for _, inner := range typed {
			if holdsSecret(inner) {
				return true
			}
		}
		return false
	case map[any]any:
		return holdsSecret(stringKeyed(typed))
	case []any:
		return slices.ContainsFunc(typed, holdsSecret)
	}
	return true
}
