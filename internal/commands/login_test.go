package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoginNeedsATerminal(t *testing.T) {
	cmd := newLoginCmd()
	stdin, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	saved := os.Stdin
	os.Stdin = stdin
	defer func() { os.Stdin = saved }()

	err = run(t, cmd)
	if err == nil || !strings.Contains(err.Error(), "run `helo login` in their own terminal") {
		t.Errorf("got %v, want it to say who should run helo login", err)
	}
}

func TestSaveCredentialKeepsTheOtherSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "helo", "credentials")
	if err := saveCredential(path, "HELO_API_KEY", "first"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("# mine\nHELO_CHANNEL_ID=abc\nexport HELO_API_KEY=first\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := saveCredential(path, "HELO_API_KEY", "second"); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := "# mine\nHELO_CHANNEL_ID=abc\nHELO_API_KEY=second\n"; string(data) != want {
		t.Errorf("credentials = %q, want %q", data, want)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want only the owner to read it", info.Mode().Perm())
	}
}
