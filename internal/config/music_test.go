package config

import "testing"

func musicValues(overrides map[string]string) func(string) string {
	values := map[string]string{
		emailEnvVar:       "someone@example.com",
		passwordEnvVar:    "app-specific-secret",
		readOnlyEnvVar:    "false",
		permissionsEnvVar: "",
		enableMusicEnvVar: "false",
	}
	for key, value := range overrides {
		values[key] = value
	}
	return func(key string) string { return values[key] }
}

func TestMusicGateIsOffByDefault(t *testing.T) {
	cfg, err := LoadFrom(musicValues(nil))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.EnableMusic || cfg.MusicEnabled() {
		t.Fatal("Music must be off by default")
	}
	unset, err := LoadFrom(func(key string) string { return musicValues(nil)(key) })
	if err != nil || unset.MusicEnabled() {
		t.Fatalf("unset gate: %v", err)
	}
}

func TestMusicTokensNeedTheGateAndReadForWrite(t *testing.T) {
	if _, err := LoadFrom(musicValues(map[string]string{permissionsEnvVar: "music.read"})); err == nil {
		t.Fatal("music.read without ICLOUD_MCP_ENABLE_MUSIC must fail")
	}
	if _, err := LoadFrom(musicValues(map[string]string{permissionsEnvVar: "music.write", enableMusicEnvVar: "true"})); err == nil {
		t.Fatal("music.write without music.read must fail")
	}
	if _, err := ParsePermissions("music.everything"); err == nil {
		t.Fatal("an unknown Music token must fail")
	}
	cfg, err := LoadFrom(musicValues(map[string]string{permissionsEnvVar: "music.read,music.write", enableMusicEnvVar: "true"}))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	set := cfg.Capabilities()
	if !set.MusicRead || !set.MusicWrite || !cfg.MusicEnabled() {
		t.Fatalf("set = %+v", set)
	}
}

func TestTheGateGrantsMusicReadsOnly(t *testing.T) {
	cfg, err := LoadFrom(musicValues(map[string]string{enableMusicEnvVar: "true"}))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	set := cfg.Capabilities()
	if !set.MusicRead || set.MusicWrite {
		t.Fatalf("set = %+v, want read only", set)
	}
}

func TestGlobalReadOnlyRefusesMusicWrites(t *testing.T) {
	cfg, err := LoadFrom(musicValues(map[string]string{
		readOnlyEnvVar: "true", permissionsEnvVar: "music.read,music.write", enableMusicEnvVar: "true",
	}))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	set := cfg.Capabilities()
	if !set.MusicRead || set.MusicWrite {
		t.Fatalf("set = %+v, want read without write", set)
	}
}

func TestMusicGateRejectsAnInvalidBoolean(t *testing.T) {
	if _, err := LoadFrom(musicValues(map[string]string{enableMusicEnvVar: "yes"})); err == nil {
		t.Fatal("a non boolean gate must fail")
	}
}

func TestMusicWriteScopeAcceptsPlaylistIdentifiers(t *testing.T) {
	scopes, err := ParseResourceScopes("music.write=p.AbC123,p.Def-456")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	allowed, restricted := scopes.Music(ResourceMusicWrite)
	if !restricted || len(allowed) != 2 || allowed[0] != "p.AbC123" {
		t.Fatalf("scope = %v, %v", allowed, restricted)
	}
	if _, restricted := (ResourceScopes{}).Music(ResourceMusicWrite); restricted {
		t.Fatal("no scope means no restriction")
	}
	star, _ := ParseResourceScopes("music.write=*")
	if _, restricted := star.Music(ResourceMusicWrite); restricted {
		t.Fatal("a star means no restriction")
	}
	for _, bad := range []string{"music.write=p.A/x", "music.write=a b", "music.write=p.A?x", "music.write=", "music.read=p.A"} {
		if _, err := ParseResourceScopes(bad); err == nil {
			t.Fatalf("%q must fail", bad)
		}
	}
}
