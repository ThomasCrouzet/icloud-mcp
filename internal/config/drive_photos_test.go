package config

import "testing"

func drivePhotosValues(overrides map[string]string) func(string) string {
	values := map[string]string{
		emailEnvVar:        "someone@example.com",
		passwordEnvVar:     "app-specific-secret",
		readOnlyEnvVar:     "false",
		permissionsEnvVar:  "",
		enableDriveEnvVar:  "false",
		enablePhotosEnvVar: "false",
	}
	for key, value := range overrides {
		values[key] = value
	}
	return func(key string) string { return values[key] }
}

func TestParsePermissionsAcceptsTheDriveAndPhotosTokens(t *testing.T) {
	permissions, err := ParsePermissions("drive.read,drive.write,drive.delete,photos.read,photos.write")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !permissions.RequestsDrive() || !permissions.RequestsPhotos() {
		t.Fatalf("permissions = %+v", permissions)
	}
	if _, err := ParsePermissions("drive.everything"); err == nil {
		t.Fatal("an unknown Drive token must fail")
	}
	if _, err := ParsePermissions("photos.everything"); err == nil {
		t.Fatal("an unknown Photos token must fail")
	}
}

func TestDriveAndPhotosCapabilitiesNeedTheirGate(t *testing.T) {
	permissions, err := ParsePermissions("drive.read,photos.read")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !permissions.RequestsDrive() || !permissions.RequestsPhotos() {
		t.Fatal("the token list must request both domains")
	}
	if _, err := LoadFrom(drivePhotosValues(map[string]string{
		permissionsEnvVar: "drive.read",
	})); err == nil {
		t.Fatal("drive.read without ICLOUD_MCP_ENABLE_DRIVE must fail")
	}
	if _, err := LoadFrom(drivePhotosValues(map[string]string{
		permissionsEnvVar: "photos.read",
	})); err == nil {
		t.Fatal("photos.read without ICLOUD_MCP_ENABLE_PHOTOS must fail")
	}
	cfg, err := LoadFrom(drivePhotosValues(map[string]string{
		permissionsEnvVar:  "drive.read,drive.write,drive.delete,photos.read,photos.write",
		enableDriveEnvVar:  "true",
		enablePhotosEnvVar: "true",
	}))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	effective := cfg.Capabilities()
	if !effective.DriveRead || !effective.DriveWrite || !effective.DriveDelete {
		t.Fatalf("drive set = %+v", effective)
	}
	if !effective.PhotosRead || !effective.PhotosWrite {
		t.Fatalf("photos set = %+v", effective)
	}
}

func TestGatesAloneGrantReadsOnly(t *testing.T) {
	cfg, err := LoadFrom(drivePhotosValues(map[string]string{
		enableDriveEnvVar:  "true",
		enablePhotosEnvVar: "true",
	}))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	effective := cfg.Capabilities()
	if !effective.DriveRead || effective.DriveWrite || effective.DriveDelete {
		t.Fatalf("drive set = %+v", effective)
	}
	if !effective.PhotosRead || effective.PhotosWrite {
		t.Fatalf("photos set = %+v", effective)
	}
	if !cfg.DriveEnabled() || !cfg.PhotosEnabled() {
		t.Fatal("both domains must report enabled")
	}
	off, err := LoadFrom(drivePhotosValues(nil))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if off.DriveEnabled() || off.PhotosEnabled() {
		t.Fatal("a disabled gate must report no capability")
	}
}

func TestGlobalReadOnlyRemovesEveryDriveAndPhotosEffect(t *testing.T) {
	cfg, err := LoadFrom(drivePhotosValues(map[string]string{
		readOnlyEnvVar:     "true",
		permissionsEnvVar:  "drive.read,drive.write,drive.delete,photos.read,photos.write",
		enableDriveEnvVar:  "true",
		enablePhotosEnvVar: "true",
	}))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	effective := cfg.Capabilities()
	if !effective.DriveRead || effective.DriveWrite || effective.DriveDelete {
		t.Fatalf("drive set = %+v", effective)
	}
	if !effective.PhotosRead || effective.PhotosWrite {
		t.Fatalf("photos set = %+v", effective)
	}
}

func TestWriteTokensNeedTheirReadToken(t *testing.T) {
	if _, err := LoadFrom(drivePhotosValues(map[string]string{
		permissionsEnvVar:  "drive.write",
		enableDriveEnvVar:  "true",
		enablePhotosEnvVar: "true",
	})); err == nil {
		t.Fatal("drive.write without drive.read must fail")
	}
	if _, err := LoadFrom(drivePhotosValues(map[string]string{
		permissionsEnvVar:  "photos.write",
		enableDriveEnvVar:  "true",
		enablePhotosEnvVar: "true",
	})); err == nil {
		t.Fatal("photos.write without photos.read must fail")
	}
}

func TestInvalidGateValueFailsAtBoot(t *testing.T) {
	for _, key := range []string{enableDriveEnvVar, enablePhotosEnvVar, photosLocationEnvVar} {
		if _, err := LoadFrom(drivePhotosValues(map[string]string{key: "yes"})); err == nil {
			t.Fatalf("%s=yes must fail", key)
		}
	}
}

func TestDriveScopesAreNFCAndHaveNoTrailingSlash(t *testing.T) {
	// A decomposed folder name and its NFC form are one scope, and a trailing
	// slash must not stop a match.
	decomposed := "/Re\u0301sume\u0301/"
	scopes, err := ParseResourceScopes("drive.read=" + decomposed)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	allowed, restricted := scopes.Drive(ResourceDriveRead)
	if !restricted || len(allowed) != 1 {
		t.Fatalf("drive read = %v, %v", allowed, restricted)
	}
	if allowed[0] != "/R\u00e9sum\u00e9" {
		t.Fatalf("scope = %q, want the NFC form without a trailing slash", allowed[0])
	}
	// The two spellings of one folder are one scope, so the pair is a
	// duplicate, not two entries.
	if _, err := ParseResourceScopes("drive.read=/Reports/,/Reports"); err == nil {
		t.Fatal("a duplicate scope must be refused")
	}
	trailing, err := ParseResourceScopes("drive.read=/Reports/,/Shared/")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	allowed, _ = trailing.Drive(ResourceDriveRead)
	if len(allowed) != 2 || allowed[0] != "/Reports" || allowed[1] != "/Shared" {
		t.Fatalf("scope = %v", allowed)
	}
	// The root keeps its single slash.
	root, err := ParseResourceScopes("drive.read=/")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	allowed, _ = root.Drive(ResourceDriveRead)
	if len(allowed) != 1 || allowed[0] != "/" {
		t.Fatalf("scope = %v", allowed)
	}
}

func TestDriveAndPhotosScopes(t *testing.T) {
	scopes, err := ParseResourceScopes("drive.read=/Reports,/Shared;photos.read=ALBUM/1")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	allowed, restricted := scopes.Drive(ResourceDriveRead)
	if !restricted || len(allowed) != 2 || allowed[0] != "/Reports" {
		t.Fatalf("drive read = %v, %v", allowed, restricted)
	}
	// Write falls back to the read scope.
	allowed, restricted = scopes.Drive(ResourceDriveWrite)
	if !restricted || len(allowed) != 2 {
		t.Fatalf("drive write fallback = %v, %v", allowed, restricted)
	}
	allowed, restricted = scopes.Photos(ResourcePhotosRead)
	if !restricted || len(allowed) != 1 || allowed[0] != "ALBUM/1" {
		t.Fatalf("photos read = %v, %v", allowed, restricted)
	}

	for _, value := range []string{
		"drive.read=Reports",
		"drive.read=/a/../b",
		"drive.read=/a://b",
		"photos.read=not an identifier",
	} {
		if _, err := ParseResourceScopes(value); err == nil {
			t.Fatalf("%s must fail", value)
		}
	}
	unrestricted, err := ParseResourceScopes("drive.read=*;photos.read=*")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, restricted := unrestricted.Drive(ResourceDriveRead); restricted {
		t.Fatal("* must impose no restriction")
	}
}

func TestPhotosLocationIsOffUnlessTheOperatorSetsIt(t *testing.T) {
	for value, want := range map[string]bool{"": false, "false": false, "true": true} {
		cfg, err := LoadFrom(drivePhotosValues(map[string]string{
			enablePhotosEnvVar:   "true",
			photosLocationEnvVar: value,
		}))
		if err != nil {
			t.Fatalf("%q: %v", value, err)
		}
		if cfg.PhotosLocation != want {
			t.Errorf("%q: PhotosLocation = %v, want %v", value, cfg.PhotosLocation, want)
		}
	}
}
