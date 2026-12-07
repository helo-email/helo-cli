package commands

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/helo-email/helo-sdk-go/v2"
)

// A template draft is a folder holding a copy of a template's content, which a
// person or a coding agent edits, previews and then pushes back to Helo. It's
// kept in the current folder, where an agent working there may edit it, at
// .helo/templates/<template-id>/:
//
//	subject.txt  body.mjml (or body.html)  text.txt  test-data.json  README.md
//	.version             the version of the template it's based on
//	.preview/index.html  the preview page (templates_local_preview.html)
//	.preview/render.js   the latest render
//
// .preview/ is rewritten by every preview, so it can be deleted at any time.
// The page runs from disk. It can load scripts from its own folder but not
// read files, so each preview writes the render into render.js as a
// heloPreview({ subject, html, text }) call, which the open page picks up
// within a second.

const (
	localDir        = ".helo"
	templatesDir    = "templates"
	versionFile     = ".version"
	previewDir      = ".preview"
	previewPageFile = ".preview/index.html"
	renderFile      = ".preview/render.js"
	subjectFile     = "subject.txt"
	textFile        = "text.txt"
	testDataFile    = "test-data.json"
	draftReadmeFile = "README.md"
)

const (
	mjmlBodyFile = "body.mjml"
	htmlBodyFile = "body.html"
)

// Adds pull, preview and push to the generated templates command.
func init() {
	extensions = append(extensions, func(root *cobra.Command) {
		for _, cmd := range root.Commands() {
			if cmd.Name() == "templates" {
				cmd.AddCommand(newTemplatesPullCmd(), newTemplatesPreviewCmd(), newTemplatesPushCmd())
			}
		}
	})
}

func newTemplatesPullCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "pull <template-id>",
		Short: "Copy a template into a local draft to edit",
		Long: "Copies a template's subject, body and plain text into .helo/templates/<template-id>/ in the current folder, " +
			"with test data for its variables and the preview page. Edit the files (yourself or with a coding agent), see them " +
			"with `helo templates preview`, and save them with `helo templates push`.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := draftPath(args[0])
			if err != nil {
				return err
			}
			if _, err := os.Stat(dir); err == nil {
				return usageErrorf("there's already a draft of %s in %s: delete that folder to start again", args[0], dir)
			}

			client, err := newClient()
			if err != nil {
				return err
			}
			template, err := client.Templates.Retrieve(cmd.Context(), args[0])
			if err != nil {
				return err
			}

			bodyFile, body := htmlBodyFile, template.Html
			if template.Mjml != "" {
				bodyFile, body = mjmlBodyFile, template.Mjml
			}

			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			// Keeps drafts out of the git repository of whatever project they're pulled into.
			if err := os.WriteFile(filepath.Join(localDir, ".gitignore"), []byte("*\n"), 0o644); err != nil {
				return err
			}
			files := map[string]string{
				subjectFile:     template.Subject + "\n",
				bodyFile:        body,
				testDataFile:    testData(template.Subject, body, template.Text),
				draftReadmeFile: draftReadme(template.Name, template.ID, bodyFile),
			}
			if template.Text != "" {
				files[textFile] = template.Text
			}
			for name, content := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
					return err
				}
			}
			if err := writeVersion(dir, template.Version); err != nil {
				return err
			}
			if err := writePreviewPage(dir); err != nil {
				return err
			}

			fmt.Fprintf(cmd.ErrOrStderr(), "Pulled %q into %s/\nRun this to open the preview:\n\n  helo templates preview %s\n\n", template.Name, dir, template.ID)
			return nil
		},
	}
}

func newTemplatesPreviewCmd() *cobra.Command {
	var open bool

	cmd := &cobra.Command{
		Use:   "preview <template-id>",
		Short: "Preview a template's local draft",
		Long:  "Renders the draft's files with its test data, without saving anything, and shows the result in the preview page. The page opens the first time and updates itself after that, so run this after every change.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := readDraft(args[0])
			if err != nil {
				return err
			}
			params, err := renderParams(dir)
			if err != nil {
				return err
			}

			// Written each time, so a newer helo's page replaces an older one's
			page := filepath.Join(dir, previewPageFile)
			if err := writePreviewPage(dir); err != nil {
				return err
			}
			if _, err := os.Stat(filepath.Join(dir, renderFile)); err != nil && !cmd.Flags().Changed("open") {
				open = true
			}

			client, err := newClient()
			if err != nil {
				return err
			}
			// A failed render leaves the last good one on the page; the error is reported here, to whoever ran this.
			rendered, err := client.Templates.RenderDraft(cmd.Context(), params)
			if err != nil {
				return err
			}
			if err := writePreviewData(dir, rendered); err != nil {
				return err
			}
			if open {
				if err := openInBrowser(page); err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "Open %s in a browser to see the preview.\n", page)
				}
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Updated the preview.\n")
			return nil
		},
	}

	cmd.Flags().BoolVar(&open, "open", false, "Open the preview page (by default, only the first time)")
	return cmd
}

func newTemplatesPushCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "push <template-id>",
		Short: "Save a template's local draft to Helo",
		Long:  "Saves the draft's subject, body and plain text to its template in Helo. It's refused if the template has been changed in Helo since the draft was pulled (or last pushed), rather than overwriting that change.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, version, err := readDraft(args[0])
			if err != nil {
				return err
			}
			draft, err := renderParams(dir)
			if err != nil {
				return err
			}

			params := &helo.UpdateTemplateRequest{Subject: draft.Subject, Html: draft.Html, Mjml: draft.Mjml, Text: draft.Text, Version: version}
			if draft.Text == "" {
				params.NullFields = append(params.NullFields, "text")
			}

			client, err := newClient()
			if err != nil {
				return err
			}
			template, err := client.Templates.Update(cmd.Context(), args[0], params)
			if err != nil {
				var apiErr *helo.APIError
				if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict {
					return fmt.Errorf("the template has been changed in Helo since this draft was pulled, so it wasn't saved. "+
						"Delete %s, pull it again and redo the changes there: %w", dir, err)
				}
				return err
			}

			if err := writeVersion(dir, template.Version); err != nil {
				return err
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Saved to Helo.\n")
			return nil
		},
	}
}

// renderParams reads the draft's files as a render request; push sends the same fields.
func renderParams(dir string) (*helo.RenderDraftRequest, error) {
	subject, err := os.ReadFile(filepath.Join(dir, subjectFile))
	if err != nil {
		return nil, err
	}
	text, err := os.ReadFile(filepath.Join(dir, textFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	params := &helo.RenderDraftRequest{Subject: strings.TrimSpace(string(subject)), Text: string(text)}
	if body, err := os.ReadFile(filepath.Join(dir, mjmlBodyFile)); err == nil {
		params.Mjml = string(body)
	} else if body, err := os.ReadFile(filepath.Join(dir, htmlBodyFile)); err == nil {
		params.Html = string(body)
	} else {
		return nil, fmt.Errorf("%s has no %s or %s", dir, mjmlBodyFile, htmlBodyFile)
	}

	if data, err := os.ReadFile(filepath.Join(dir, testDataFile)); err == nil {
		if err := decodeJSON(testDataFile, data, &params.Data); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return params, nil
}

// draftPath is where the current folder keeps a draft of the template.
func draftPath(templateID string) (string, error) {
	if templateID == "" || templateID == "." || templateID == ".." || strings.ContainsAny(templateID, `/\`) {
		return "", usageErrorf("%q isn't a template id", templateID)
	}
	return filepath.Join(localDir, templatesDir, templateID), nil
}

// readDraft finds the template's draft, and the version of the template it's based on.
func readDraft(templateID string) (string, int64, error) {
	dir, err := draftPath(templateID)
	if err != nil {
		return "", 0, err
	}
	data, err := os.ReadFile(filepath.Join(dir, versionFile))
	if errors.Is(err, os.ErrNotExist) {
		if _, dirErr := os.Stat(dir); dirErr == nil {
			return "", 0, usageErrorf("%s isn't a draft this helo can use (an older version may have made it): delete that folder and pull again", dir)
		}
		return "", 0, usageErrorf("there's no draft of %s in this folder: start one with `helo templates pull %s`", templateID, templateID)
	}
	if err != nil {
		return "", 0, err
	}
	version, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	return dir, version, err
}

func writeVersion(dir string, version int64) error {
	return os.WriteFile(filepath.Join(dir, versionFile), []byte(strconv.FormatInt(version, 10)+"\n"), 0o644)
}

func writePreviewData(dir string, rendered *helo.RenderTemplateResponse) error {
	data, err := json.Marshal(rendered)
	if err != nil {
		return err
	}
	script := "heloPreview(" + string(data) + ")\n"
	return os.WriteFile(filepath.Join(dir, renderFile), []byte(script), 0o644)
}

//go:embed templates_local_preview.html
var previewPage []byte

func writePreviewPage(dir string) error {
	if err := os.MkdirAll(filepath.Join(dir, previewDir), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, previewPageFile), previewPage, 0o644)
}

// openInBrowser is a variable so tests can open nothing.
var openInBrowser = func(path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", absolute).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", absolute).Start()
	default:
		return exec.Command("xdg-open", absolute).Start()
	}
}

var liquidVariable = regexp.MustCompile(`{{-?\s*([A-Za-z_][A-Za-z0-9_]*)`)

// testData gives each top-level Liquid variable its own name as a value, so
// the preview shows where each one goes until it's given realistic values.
func testData(sources ...string) string {
	values := map[string]string{}
	for _, source := range sources {
		for _, match := range liquidVariable.FindAllStringSubmatch(source, -1) {
			values[match[1]] = placeholder(match[1])
		}
	}
	data, _ := json.MarshalIndent(values, "", "  ")
	return string(data) + "\n"
}

// placeholder turns a variable's name into the text that stands in for it, first_name into "[First name]".
func placeholder(variable string) string {
	var words strings.Builder
	for i, r := range variable {
		switch {
		case r == '_' || r == '-':
			words.WriteRune(' ')
		case i > 0 && unicode.IsUpper(r):
			words.WriteRune(' ')
			words.WriteRune(unicode.ToLower(r))
		default:
			words.WriteRune(r)
		}
	}
	text := []rune(strings.TrimSpace(words.String()))
	text[0] = unicode.ToUpper(text[0])
	return "[" + string(text) + "]"
}

// draftReadme tells whoever opens the folder, person or agent, how to work in it.
func draftReadme(name, templateID, bodyFile string) string {
	return fmt.Sprintf(`# Draft of the Helo template "%[1]s"

These files are a copy of the template %[2]s. Changes here aren't saved to Helo until you push them.

- %[3]s: the subject
- %[4]s: the body (%[5]s), with Liquid variables like {{ first_name }}
- %[6]s: the plain-text version. Keep it in step with any wording you change.
- %[7]s: test values for the variables, used only by the preview

Keep %[7]s in step with the variables: when you add one, add a test value for it. Every value is a
placeholder in brackets, like "[First name]", "[Order number]" or "[Price]", so it reads as one in
the preview. A list gets two items, so the preview shows how it repeats.

The hidden files are the helo CLI's: leave them alone.

After every change, run this from the folder that holds .helo/:

    helo templates preview %[2]s

It renders the draft and shows it in the preview page, which opens the first time and updates itself after that.

When the draft is ready, and only if you've been asked to save it, run:

    helo templates push %[2]s

If it says the template has changed in Helo since this draft, don't retry: say so, so the changes can be redone on a fresh pull.
`, name, templateID, subjectFile, bodyFile, strings.ToUpper(strings.TrimPrefix(filepath.Ext(bodyFile), ".")), textFile, testDataFile)
}
