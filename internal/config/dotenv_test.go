package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnv(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".env")
	body := "# comment\n\nBFF_T_A=plain\nexport BFF_T_B='quoted value'\nBFF_T_C=\"p@ss$word\"\nBFF_T_KEEP=file\nBFF_T_EMPTY=\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BFF_T_KEEP", "shell")
	for _, k := range []string{"BFF_T_A", "BFF_T_B", "BFF_T_C", "BFF_T_EMPTY"} {
		os.Unsetenv(k)
		t.Cleanup(func() { os.Unsetenv(k) })
	}
	if _, err := LoadDotEnv(p); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"BFF_T_A": "plain", "BFF_T_B": "quoted value", "BFF_T_C": "p@ss$word", "BFF_T_KEEP": "shell", "BFF_T_EMPTY": ""}
	for k, v := range want {
		if got := os.Getenv(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if _, err := LoadDotEnv(filepath.Join(t.TempDir(), "missing")); err != nil {
		t.Errorf("missing file should be fine: %v", err)
	}
	bad := filepath.Join(t.TempDir(), "bad")
	_ = os.WriteFile(bad, []byte("NOEQUALS\n"), 0o600)
	if _, err := LoadDotEnv(bad); err == nil {
		t.Error("a line without = should fail")
	}
}
