package onboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileStoreWritesMode0600(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "nested", "password")
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if store.Kind() != CredentialStoreFile {
		t.Fatalf("Kind = %q", store.Kind())
	}
	if store.CredentialSource() != "file:"+path {
		t.Fatalf("CredentialSource = %q", store.CredentialSource())
	}
	if err := store.Save("owner@example.invalid", "app-specific-password"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}
	directoryInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if directoryInfo.Mode().Perm() != 0o700 {
		t.Fatalf("directory mode = %v, want 0700", directoryInfo.Mode().Perm())
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "app-specific-password\n" {
		t.Fatalf("content = %q", string(content))
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("the temporary file was left behind")
	}
}

func TestFileStoreReplacesContentAndRejectsControlCharacters(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "password")
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save("", "first-password"); err != nil {
		t.Fatal(err)
	}
	if err := store.Save("", "second-password"); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "second-password\n" {
		t.Fatalf("content = %q", string(content))
	}
	if err := store.Save("", "line\nbreak"); err == nil {
		t.Fatal("a secret with a newline was accepted")
	}
}

func TestFileStoreNeedsAnAbsolutePath(t *testing.T) {
	if _, err := NewFileStore("relative/password"); err == nil {
		t.Fatal("a relative path was accepted")
	}
}

func TestStoreByName(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "password")
	store, err := StoreByName(CredentialStoreFile, path)
	if err != nil || store.Kind() != CredentialStoreFile {
		t.Fatalf("StoreByName(file) = %v, %v", store, err)
	}
	if _, err := StoreByName("keyring", path); err == nil {
		t.Fatal("an unknown store name was accepted")
	}
	automatic, err := StoreByName(CredentialStoreAuto, path)
	if err != nil {
		t.Fatal(err)
	}
	if automatic == nil {
		t.Fatal("the automatic store is missing")
	}
}

func TestFileStoreLocationNamesThePathOnly(t *testing.T) {
	store, err := NewFileStore(filepath.Join(t.TempDir(), "password"))
	if err != nil {
		t.Fatal(err)
	}
	location := store.Location()
	if !strings.Contains(location, store.Path) {
		t.Fatalf("Location = %q", location)
	}
	if strings.Contains(location, "password=") {
		t.Fatalf("Location mentions a value: %q", location)
	}
}
