package config

import "testing"

func mapsValues(overrides map[string]string) func(string) string {
	values := map[string]string{
		emailEnvVar:       "someone@example.com",
		passwordEnvVar:    "app-specific-secret",
		readOnlyEnvVar:    "false",
		permissionsEnvVar: "",
		enableMapsEnvVar:  "false",
	}
	for key, value := range overrides {
		values[key] = value
	}
	return func(key string) string { return values[key] }
}

func TestParsePermissionsAcceptsTheMapsToken(t *testing.T) {
	permissions, err := ParsePermissions("maps.read")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !permissions.RequestsMaps() {
		t.Fatalf("permissions = %+v", permissions)
	}
	if _, err := ParsePermissions("maps.write"); err == nil {
		t.Fatal("maps.write is not a token and must fail")
	}
	if _, err := ParsePermissions("maps.read,maps.read"); err == nil {
		t.Fatal("a duplicate Maps token must fail")
	}
}

func TestMapsIsOffByDefault(t *testing.T) {
	cfg, err := LoadFrom(mapsValues(nil))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.EnableMaps || cfg.MapsEnabled() || cfg.Capabilities().MapsRead {
		t.Fatal("Maps must be off when ICLOUD_MCP_ENABLE_MAPS is unset or false")
	}
	unset, err := LoadFrom(func(key string) string {
		if key == enableMapsEnvVar {
			return ""
		}
		return mapsValues(nil)(key)
	})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if unset.MapsEnabled() {
		t.Fatal("an empty gate must keep Maps off")
	}
}

func TestMapsTokenNeedsItsGate(t *testing.T) {
	if _, err := LoadFrom(mapsValues(map[string]string{permissionsEnvVar: "maps.read"})); err == nil {
		t.Fatal("maps.read without ICLOUD_MCP_ENABLE_MAPS must fail")
	}
	cfg, err := LoadFrom(mapsValues(map[string]string{
		permissionsEnvVar: "maps.read",
		enableMapsEnvVar:  "true",
	}))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.Capabilities().MapsRead || !cfg.MapsEnabled() {
		t.Fatalf("set = %+v", cfg.Capabilities())
	}
}

func TestTheMapsGateAloneGrantsTheReadWhenNoListIsSet(t *testing.T) {
	cfg, err := LoadFrom(mapsValues(map[string]string{enableMapsEnvVar: "true"}))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.Capabilities().MapsRead {
		t.Fatal("the gate must grant the read when no permission list is set")
	}
}

func TestAnExplicitListWithoutTheMapsTokenKeepsMapsOff(t *testing.T) {
	cfg, err := LoadFrom(mapsValues(map[string]string{
		permissionsEnvVar: "calendar.read",
		enableMapsEnvVar:  "true",
	}))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.MapsEnabled() {
		t.Fatal("the gate without the token must not enable Maps under an explicit list")
	}
}

func TestGlobalReadOnlyKeepsTheMapsRead(t *testing.T) {
	for _, list := range []string{"", "maps.read"} {
		cfg, err := LoadFrom(mapsValues(map[string]string{
			readOnlyEnvVar:    "true",
			permissionsEnvVar: list,
			enableMapsEnvVar:  "true",
		}))
		if err != nil {
			t.Fatalf("load %q: %v", list, err)
		}
		if !cfg.Capabilities().MapsRead || !cfg.MapsEnabled() {
			t.Fatalf("read-only must keep the Maps read, list %q, set %+v", list, cfg.Capabilities())
		}
	}
}

func TestMapsHasNoResourceScope(t *testing.T) {
	if _, err := ParseResourceScopes("maps.read=anything"); err == nil {
		t.Fatal("ICLOUD_MCP_RESOURCE_SCOPES must refuse a maps action")
	}
}
