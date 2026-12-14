package commands

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// Adds helo login, and points to it when there's no API key.
func init() {
	extensions = append(extensions, func(root *cobra.Command) {
		root.AddCommand(newLoginCmd())
	})
	credentialsHint = "run `helo login` in a terminal, "
}

func newLoginCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "login",
		Short: "Save an API key for helo to use",
		Long:  "Asks for an API key and saves it in the credentials file, where every helo command finds it.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stderr.Fd())) {
				return errors.New("helo login asks you to type or paste an API key, so run `helo login` in your own terminal")
			}

			const prompt = "API key: "
			fmt.Fprint(cmd.ErrOrStderr(), "Use an existing API key or create a new one from the web UI\n\n"+prompt)
			input, err := readMasked(os.Stdin, cmd.ErrOrStderr(), len(prompt))
			fmt.Fprintln(cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			key := strings.TrimSpace(input)
			if key == "" {
				return errors.New("no API key given")
			}

			path := credentialsPath()
			if err := saveCredential(path, tokenEnvVars[0], key); err != nil {
				return err
			}

			fmt.Fprintf(cmd.ErrOrStderr(), "Saved to %s\n", path)
			for _, name := range tokenEnvVars {
				if os.Getenv(name) != "" {
					fmt.Fprintf(cmd.ErrOrStderr(), "$%s is set too, and is used before the file: unset it to use this key.\n", name)
				}
			}
			return nil
		},
	}
}

// readMasked reads a line from the terminal, echoing a * for each character so a paste shows up.
// term.ReadPassword echoes nothing, which leaves people unsure whether their paste worked.
// The stars stop at the end of the line: \b can't move back up past a wrap, so they'd jump between lines.
func readMasked(in *os.File, out io.Writer, column int) (string, error) {
	maxStars := 40
	if width, _, err := term.GetSize(int(os.Stderr.Fd())); err == nil {
		maxStars = max(width-column-1, 0)
	}

	state, err := term.MakeRaw(int(in.Fd()))
	if err != nil {
		return "", err
	}
	defer term.Restore(int(in.Fd()), state)
	return readMaskedFrom(bufio.NewReader(in), out, maxStars)
}

func readMaskedFrom(in io.ByteReader, out io.Writer, maxStars int) (string, error) {
	var input []byte
	for {
		b, err := in.ReadByte()
		if err != nil {
			return "", err
		}
		switch {
		case b == '\r' || b == '\n':
			return string(input), nil
		case b == 0x03: // Ctrl-C: raw mode stops the terminal turning it into an interrupt
			return "", errors.New("interrupted")
		case b == 0x04 && len(input) == 0: // Ctrl-D
			return "", io.EOF
		case b == 0x7f || b == 0x08: // Backspace
			if len(input) > 0 {
				if len(input) <= maxStars {
					fmt.Fprint(out, "\b \b")
				}
				input = input[:len(input)-1]
			}
		case b == 0x15: // Ctrl-U
			fmt.Fprint(out, strings.Repeat("\b \b", min(len(input), maxStars)))
			input = input[:0]
		case b == 0x1b: // an escape sequence, such as an arrow key
			skipEscapeSequence(in)
		case b >= 0x20:
			input = append(input, b)
			if len(input) <= maxStars {
				fmt.Fprint(out, "*")
			}
		}
	}
}

// skipEscapeSequence consumes the rest of a CSI sequence (ESC [ params final).
func skipEscapeSequence(in io.ByteReader) {
	if b, err := in.ReadByte(); err != nil || b != '[' {
		return
	}
	for {
		b, err := in.ReadByte()
		if err != nil || (b >= 0x40 && b <= 0x7e) {
			return
		}
	}
}

// saveCredential sets name in the credentials file, keeping its other lines.
func saveCredential(path, name, value string) error {
	if path == "" {
		return errors.New("can't tell where the credentials file goes: set $" + credentialsFileEnv)
	}

	var lines []string
	if data, err := os.ReadFile(path); err == nil {
		scanner := bufio.NewScanner(strings.NewReader(string(data)))
		for scanner.Scan() {
			line := scanner.Text()
			assigned, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "export "), "=")
			if strings.TrimSpace(assigned) != name {
				lines = append(lines, line)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	lines = append(lines, name+"="+value)

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600) // WriteFile keeps an existing file's mode
}
