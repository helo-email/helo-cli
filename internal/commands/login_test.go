package commands

import (
	"bytes"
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
	if err == nil || !strings.Contains(err.Error(), "run `helo login` in your own terminal") {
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

func TestReadMaskedEchoesAStarPerCharacter(t *testing.T) {
	var out bytes.Buffer
	got, err := readMaskedFrom(strings.NewReader("key1\x1b[Dx\x7f23\r"), &out, 40)
	if err != nil {
		t.Fatal(err)
	}
	if got != "key123" {
		t.Errorf("got %q, want the key without the arrow key or the deleted character", got)
	}
	if want := "*****\b \b**"; out.String() != want {
		t.Errorf("echoed %q, want %q", out.String(), want)
	}
}

func TestReadMaskedClearsTheLineOnCtrlU(t *testing.T) {
	got, err := readMaskedFrom(strings.NewReader("wrong\x15right\r"), &bytes.Buffer{}, 40)
	if err != nil {
		t.Fatal(err)
	}
	if got != "right" {
		t.Errorf("got %q, want %q", got, "right")
	}
}

func TestReadMaskedStopsOnCtrlC(t *testing.T) {
	if _, err := readMaskedFrom(strings.NewReader("key\x03"), &bytes.Buffer{}, 40); err == nil {
		t.Error("got no error, want Ctrl-C to stop helo login")
	}
}

func TestReadMaskedStopsTheStarsAtTheEndOfTheLine(t *testing.T) {
	var out bytes.Buffer
	got, err := readMaskedFrom(strings.NewReader("abcdef\x7f\x7f\x7f\x15\r"), &out, 4)
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Errorf("got %q, want Ctrl-U to clear it", got)
	}
	if want := "****\b \b" + strings.Repeat("\b \b", 3); out.String() != want {
		t.Errorf("echoed %q, want %q", out.String(), want)
	}
}
