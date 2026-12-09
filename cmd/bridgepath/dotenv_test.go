package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLoadDotEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	content := "# comment\n\nexport BP_TEST_A=\"quoted value\"\nBP_TEST_B = plain\nBP_TEST_KEEP=from-file\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BP_TEST_KEEP", "from-shell")
	for _, k := range []string{"BP_TEST_A", "BP_TEST_B"} {
		t.Setenv(k, "") // registers cleanup
		os.Unsetenv(k)
	}

	set, err := loadDotEnv(path)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(set, []string{"BP_TEST_A", "BP_TEST_B"}) {
		t.Errorf("set = %v", set)
	}
	for k, want := range map[string]string{"BP_TEST_A": "quoted value", "BP_TEST_B": "plain", "BP_TEST_KEEP": "from-shell"} {
		if got := os.Getenv(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestLoadDotEnvMissingFileIsFine(t *testing.T) {
	if _, err := loadDotEnv(filepath.Join(t.TempDir(), "nope")); err != nil {
		t.Fatal(err)
	}
}

func TestLoadDotEnvRejectsGarbage(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(path, []byte("not a pair\n"), 0o600)
	if _, err := loadDotEnv(path); err == nil {
		t.Fatal("want error")
	}
}
