package config

import (
	"strings"
	"testing"
)

// TestParseConfirmEffects pins the accepted values of
// ICLOUD_MCP_CONFIRM_EFFECTS. Only the three documented levels parse; every
// other value fails boot instead of silently asking no confirmation.
func TestParseConfirmEffects(t *testing.T) {
	cases := []struct {
		value string
		want  ConfirmPolicy
		ok    bool
	}{
		{"", ConfirmOff, true},
		{"off", ConfirmOff, true},
		{"OFF", ConfirmOff, true},
		{"  off  ", ConfirmOff, true},
		{"destructive", ConfirmDestructive, true},
		{"Destructive", ConfirmDestructive, true},
		{"all", ConfirmAll, true},
		{"ALL", ConfirmAll, true},
		{"on", "", false},
		{"1", "", false},
		{"true", "", false},
		{"destructive,all", "", false},
		{"send", "", false},
	}
	for _, tc := range cases {
		got, err := ParseConfirmEffects(tc.value)
		if tc.ok {
			if err != nil {
				t.Errorf("ParseConfirmEffects(%q) error = %v", tc.value, err)
				continue
			}
			if got != tc.want {
				t.Errorf("ParseConfirmEffects(%q) = %q, want %q", tc.value, got, tc.want)
			}
			continue
		}
		if err == nil {
			t.Errorf("ParseConfirmEffects(%q) accepted an invalid value", tc.value)
			continue
		}
		if !strings.Contains(err.Error(), "ICLOUD_MCP_CONFIRM_EFFECTS") {
			t.Errorf("error %q does not name the variable", err)
		}
		if strings.Contains(err.Error(), tc.value) {
			t.Errorf("error %q repeats the rejected value", err)
		}
	}
}

// TestLoadConfirmEffects covers the boot path: unset asks for no confirmation,
// and each accepted level reaches Config.
func TestLoadConfirmEffects(t *testing.T) {
	cases := []struct {
		name  string
		set   bool
		value string
		want  ConfirmPolicy
	}{
		{name: "unset", want: ConfirmOff},
		{name: "off", set: true, value: "off", want: ConfirmOff},
		{name: "destructive", set: true, value: "destructive", want: ConfirmDestructive},
		{name: "all", set: true, value: "all", want: ConfirmAll},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("ICLOUD_EMAIL", "user@example.com")
			t.Setenv("ICLOUD_PASSWORD", "app-specific-password")
			if tc.set {
				t.Setenv("ICLOUD_MCP_CONFIRM_EFFECTS", tc.value)
			}
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.ConfirmEffects != tc.want {
				t.Fatalf("ConfirmEffects = %q, want %q", cfg.ConfirmEffects, tc.want)
			}
		})
	}
}

// TestLoadConfirmEffectsRejectsInvalidValue keeps a typo a boot error. The
// message must not echo the value, because boot logging runs before the
// Redactor is installed.
func TestLoadConfirmEffectsRejectsInvalidValue(t *testing.T) {
	clearEnv(t)
	t.Setenv("ICLOUD_EMAIL", "user@example.com")
	t.Setenv("ICLOUD_PASSWORD", "app-specific-password")
	t.Setenv("ICLOUD_MCP_CONFIRM_EFFECTS", "sometimes")
	_, err := Load()
	if err == nil {
		t.Fatal("Load() accepted an invalid confirmation policy")
	}
	if !strings.Contains(err.Error(), "ICLOUD_MCP_CONFIRM_EFFECTS") {
		t.Fatalf("error %q does not name the variable", err)
	}
	if strings.Contains(err.Error(), "sometimes") {
		t.Fatalf("error %q repeats the rejected value", err)
	}
}
