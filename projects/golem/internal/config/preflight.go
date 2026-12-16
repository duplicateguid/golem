package config

import (
	"time"

	"github.com/charmbracelet/log"
	"github.com/spf13/viper"
)

// Preflight config keys. The preflight section carries only *behaviour
// policy*; the required tools and their supported ranges are compiled into the
// CLI (internal/preflight/toolreq), so Golem config does not enumerate tools.
const (
	// keyPreflightCacheTTL is how long a successful preflight stamp stays
	// valid before the checks run again. Stored as a Go duration string
	// (e.g. "24h").
	keyPreflightCacheTTL = "preflight.cacheTTL"

	// keyPreflightFailOnDrift toggles whether the report-only workspace drift
	// check escalates to a hard failure (non-zero exit) when golem-managed
	// files have drifted. It is the config equivalent of the --fail-on-drift
	// flag, letting a team enforce up-to-date workspaces in CI.
	keyPreflightFailOnDrift = "preflight.failOnDrift"
)

// Preflight defaults. These mirror the built-in fall-backs in
// internal/preflight so behaviour is identical whether or not the config
// file has been loaded.
const (
	// DefaultPreflightCacheTTL is the default for preflight.cacheTTL. It
	// matches preflight.DefaultTTL.
	DefaultPreflightCacheTTL = 24 * time.Hour

	// DefaultPreflightFailOnDrift is the default for preflight.failOnDrift.
	// Drift is report-only by default: it nags locally and warns in CI but
	// does not fail the build unless a team opts in.
	DefaultPreflightFailOnDrift = false
)

// PreflightCacheTTL returns how long a successful preflight stamp is honored
// before the checks re-run. It defaults to DefaultPreflightCacheTTL when the
// key is unset, empty, or fails to parse as a Go duration (an invalid value
// must never brick the CLI). A non-positive duration also falls back to the
// default so callers always receive a usable TTL.
func PreflightCacheTTL() time.Duration {
	raw := viper.GetString(keyPreflightCacheTTL)
	if raw == "" {
		return DefaultPreflightCacheTTL
	}
	ttl, err := time.ParseDuration(raw)
	if err != nil {
		log.Warn("invalid preflight.cacheTTL, using default",
			"value", raw, "default", DefaultPreflightCacheTTL, "err", err)
		return DefaultPreflightCacheTTL
	}
	if ttl <= 0 {
		return DefaultPreflightCacheTTL
	}
	return ttl
}

// PreflightFailOnDrift reports whether the preflight drift check should treat a
// drifted workspace as a hard failure (non-zero exit) instead of the default
// report-only nag (local) / warning (CI). It defaults to
// DefaultPreflightFailOnDrift (false); the --fail-on-drift flag ORs with it, so
// the gate is enabled when either the flag or the config key is set.
func PreflightFailOnDrift() bool {
	if !viper.IsSet(keyPreflightFailOnDrift) {
		return DefaultPreflightFailOnDrift
	}
	return viper.GetBool(keyPreflightFailOnDrift)
}
