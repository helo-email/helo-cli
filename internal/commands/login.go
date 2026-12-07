package commands

import (
	"bufio"
	"errors"
	"fmt"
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
				return errors.New("helo login asks for an API key, so it has to run in a terminal someone types into. If you're a coding agent, ask the person you're working with to run `helo login` in their own terminal")
			}

			fmt.Fprint(cmd.ErrOrStderr(), "Use an existing API key or create a new one from the web UI\n\nAPI key: ")
			input, err := term.ReadPassword(int(os.Stdin.Fd()))
			fmt.Fprintln(cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			key := strings.TrimSpace(string(input))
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
