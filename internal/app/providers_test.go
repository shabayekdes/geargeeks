package app

import (
	"errors"
	"testing"

	"github.com/shabayekdes/geargeeks/internal/contracts"
)

func TestProviderRegistryListProvidersReturnsNpmCacheDisabled(t *testing.T) {
	registry := NewProviderRegistry()
	providers := registry.ListProviders()
	if len(providers) != 1 {
		t.Fatalf("ListProviders = %d providers, want 1 (npm-cache)", len(providers))
	}
	p := providers[0]
	if p.ID != "npm-cache" {
		t.Fatalf("provider ID = %q, want npm-cache", p.ID)
	}
	if p.Tier != contracts.Tier1KnownSafeCache {
		t.Fatalf("provider tier = %q, want tier_1_known_safe_cache", p.Tier)
	}
	if p.Enabled {
		t.Fatal("provider Enabled = true, want false (disabled until safety gates pass)")
	}
	if p.Platform != "linux" {
		t.Fatalf("provider platform = %q, want linux", p.Platform)
	}
	if p.Version == "" {
		t.Fatal("provider Version is empty")
	}
}

func TestProviderRegistryGetProviderAndNotFound(t *testing.T) {
	registry := NewProviderRegistry()
	p, err := registry.GetProvider("npm-cache")
	if err != nil {
		t.Fatalf("GetProvider(npm-cache) = %v, want nil", err)
	}
	if p.ID != "npm-cache" {
		t.Fatalf("provider ID = %q, want npm-cache", p.ID)
	}
	_, err = registry.GetProvider("nonexistent")
	if !errors.Is(err, ErrProviderNotFound) {
		t.Fatalf("GetProvider(nonexistent) = %v, want ErrProviderNotFound", err)
	}
}

func TestProviderRegistryIsEnabledFalse(t *testing.T) {
	registry := NewProviderRegistry()
	enabled, err := registry.IsEnabled("npm-cache")
	if err != nil {
		t.Fatalf("IsEnabled = %v, want nil", err)
	}
	if enabled {
		t.Fatal("IsEnabled = true, want false (npm-cache disabled in Phase 5A)")
	}
	_, err = registry.IsEnabled("nonexistent")
	if !errors.Is(err, ErrProviderNotFound) {
		t.Fatalf("IsEnabled(nonexistent) = %v, want ErrProviderNotFound", err)
	}
}

func TestProviderRegistryIsDiscoveryReadOnly(t *testing.T) {
	registry := NewProviderRegistry()
	readOnly, err := registry.IsDiscoveryReadOnly("npm-cache")
	if err != nil {
		t.Fatalf("IsDiscoveryReadOnly = %v, want nil", err)
	}
	if !readOnly {
		t.Fatal("IsDiscoveryReadOnly = false, want true (discovery is read-only)")
	}
	_, err = registry.IsDiscoveryReadOnly("nonexistent")
	if !errors.Is(err, ErrProviderNotFound) {
		t.Fatalf("IsDiscoveryReadOnly(nonexistent) = %v, want ErrProviderNotFound", err)
	}
}

func TestProviderRegistryDeterministicOrdering(t *testing.T) {
	registry := NewProviderRegistry()
	providers := registry.ListProviders()
	for i := 1; i < len(providers); i++ {
		if providers[i].ID < providers[i-1].ID {
			t.Fatalf("providers not sorted: %q before %q", providers[i-1].ID, providers[i].ID)
		}
	}
}
