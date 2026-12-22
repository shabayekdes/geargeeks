package app

import (
	"fmt"

	"github.com/shabayekdes/geargeeks/internal/contracts"
)

// ErrProviderNotFound is returned when a provider ID is not in the registry.
var ErrProviderNotFound = fmt.Errorf("app: provider not found")

// ProviderRegistry is the compiled-in, read-only provider registry.
//
// Providers describe and validate cache candidates; they never perform
// filesystem mutations. The registry is closed by default: only providers
// compiled into the release and enabled for the current platform are
// considered. No provider is enabled for cleanup until its exact paths,
// platform/filesystem coverage, preserved entries, symlink/hard-link behavior,
// and positive/negative fixtures are verified and recorded (D-22, L-04).
//
// Phase 5A implements only the registry data model and the npm-cache readiness
// assessment. No provider is activated for cleanup in Phase 5A.
type ProviderRegistry struct {
	providers map[string]contracts.ProviderInfo
}

// NewProviderRegistry returns the Phase 5A provider registry containing the
// sole initial provider candidate (npm-cache), registered but disabled for
// cleanup.
func NewProviderRegistry() *ProviderRegistry {
	p := &ProviderRegistry{providers: make(map[string]contracts.ProviderInfo)}
	p.register(npmCacheProvider())
	return p
}

// register inserts a provider into the registry.
func (r *ProviderRegistry) register(provider contracts.ProviderInfo) {
	r.providers[provider.ID] = provider
}

// ListProviders returns all registered providers, sorted by ID for deterministic
// output. Cleanup enablement status is reported per provider via Enabled.
func (r *ProviderRegistry) ListProviders() []contracts.ProviderInfo {
	out := make([]contracts.ProviderInfo, 0, len(r.providers))
	for _, provider := range r.providers {
		out = append(out, provider)
	}
	sortProviders(out)
	return out
}

// GetProvider returns the provider with the given ID, or ErrProviderNotFound.
func (r *ProviderRegistry) GetProvider(id string) (contracts.ProviderInfo, error) {
	provider, ok := r.providers[id]
	if !ok {
		return contracts.ProviderInfo{}, ErrProviderNotFound
	}
	return provider, nil
}

// IsEnabled reports whether the provider is enabled for cleanup. All Phase 5A
// providers are disabled until their provider-specific safety gates pass.
func (r *ProviderRegistry) IsEnabled(id string) (bool, error) {
	provider, err := r.GetProvider(id)
	if err != nil {
		return false, err
	}
	return provider.Enabled, nil
}

// IsDiscoveryReadOnly reports whether provider discovery is read-only (always
// true for compiled-in providers; no shell/exec is used).
func (r *ProviderRegistry) IsDiscoveryReadOnly(id string) (bool, error) {
	_, err := r.GetProvider(id)
	if err != nil {
		return false, err
	}
	return true, nil
}

// npmCacheProvider returns the npm-cache provider readiness assessment.
//
// SOLE INITIAL PROVIDER CANDIDATE (Phase 5A/E). Registered but DISABLED for
// cleanup until all provider-specific safety gates pass.
//
// Evidence basis: docs/specifications/storage-management/cache-providers.md
// (seed catalog §4.1) and docs/testing/ubuntu-cleanup-reference-scenarios.md.
// All paths below are CANDIDATES pending per-platform validation; nothing is
// verified or enabled for cleanup in Phase 5A.
//
// Unresolved (verification pending):
//   - Exact cache path on current npm versions (~/.npm/_cacache default;
//     relocation via npm config not yet validated).
//   - Symlink/hard-link/mount negative fixtures on ext4 (P0 filesystem).
//   - Allocation measurement method (statx blocks vs logical fallback).
//   - Recovery (trash) availability and behavior on the P0 platform.
//   - Preserved-entry enumeration completeness (_logs, _npx, global bins).
func npmCacheProvider() contracts.ProviderInfo {
	return contracts.ProviderInfo{
		ID:       "npm-cache",
		Name:     "npm download cache",
		Version:  "1.0.0-proposed",
		Tier:     contracts.Tier1KnownSafeCache,
		Platform: "linux",
		Enabled:  false, // disabled until provider-specific safety gates pass
		Description: "npm's content-addressable package download cache. " +
			"Removing it forces re-download of packages; it does not uninstall " +
			"global packages or alter project node_modules.",
		Rationale: "Regenerable cache data; removal costs time/bandwidth, not " +
			"user-authored data, configuration, credentials, or installed apps.",
		// NOTE: The following fields are documented as a readiness assessment,
		// not as enforced behavior. The provider registry stores descriptive
		// metadata only; enforcement lives in the safety layer (Phase 5B-5G).
	}
}

// sortProviders orders providers by ID for deterministic output.
func sortProviders(providers []contracts.ProviderInfo) {
	for i := 0; i < len(providers); i++ {
		for j := i + 1; j < len(providers); j++ {
			if providers[j].ID < providers[i].ID {
				providers[i], providers[j] = providers[j], providers[i]
			}
		}
	}
}
