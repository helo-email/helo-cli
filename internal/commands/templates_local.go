package commands

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/helo-email/helo-sdk-go/v2"
)

// A template draft is a folder holding a copy of a template's content, which a
// person or a coding agent edits, previews and then pushes back to Helo. It's
// kept in the current folder, where an agent working there may edit it, at
// helo-templates/<template-id>/:
//
//	subject.txt  body.mjml (or body.html)  text.txt  test-data.json  README.md
//	.version             the version of the template it's based on
//	.name                the template's name, for the preview page's title
//	.preview/index.html  the preview page (templates_local_preview.html)
//	.preview/render.js   the latest render
//
// .preview/ is rewritten by every preview, so it can be deleted at any time.
// The page runs from disk. It can load scripts from its own folder but not
// read files, so each preview writes the render into render.js as a
// heloPreview({ subject, html, text }) call, which the open page picks up
// within a second.

const (
	localDir        = "helo-templates"
	versionFile     = ".version"
	nameFile        = ".name"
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
		Long: "Copies a template's subject, body and plain text into helo-templates/<template-id>/ in the current folder, " +
			"replacing any earlier draft of it there, " +
			"with test data for its variables and the preview page. Edit the files (yourself or with a coding agent), see them " +
			"with `helo templates preview`, and save them with `helo templates push`.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := draftPath(args[0])
			if err != nil {
				return err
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

			replaced := false
			if _, err := os.Stat(dir); err == nil {
				replaced = true
				if err := os.RemoveAll(dir); err != nil {
					return err
				}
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
				nameFile:        template.Name + "\n",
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

			if replaced {
				fmt.Fprintf(cmd.ErrOrStderr(), "Replaced the earlier draft in %s/ with a fresh copy.\n", dir)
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
			if !open {
				fmt.Fprintf(cmd.ErrOrStderr(), "Updated the preview. An open preview refreshes itself; if it was closed, run this with --open or open:\n\n  %s\n", absolutePath(page))
				return nil
			}
			if err := openInBrowser(page); err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "Couldn't open a browser (%v). To see the preview, open this file in one:\n\n  %s\n", err, absolutePath(page))
				return nil
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Opened the preview in a browser. It refreshes itself each time you run this:\n\n  %s\n", absolutePath(page))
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
						"Pull it again (which replaces %s) and redo the changes there: %w", dir, err)
				}
				return err
			}

			if err := writeVersion(dir, template.Version); err != nil {
				return err
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Saved to Helo: %s/templates/%s\n", webURL(), url.PathEscape(args[0]))
			return nil
		},
	}
}

// webURL is where Helo's web app is, which the API's address doesn't say.
func webURL() string {
	if override := strings.TrimRight(setting("HELO_WEB_URL"), "/"); override != "" {
		return override
	}
	return "https://app.helohq.com"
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
	return filepath.Join(localDir, templateID), nil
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
	page := previewPage
	if name, err := os.ReadFile(filepath.Join(dir, nameFile)); err == nil {
		title := "<title>" + html.EscapeString(strings.TrimSpace(string(name))) + " – Helo template preview</title>"
		page = bytes.Replace(page, []byte("<title>Helo template preview</title>"), []byte(title), 1)
	}
	return os.WriteFile(filepath.Join(dir, previewPageFile), page, 0o644)
}

// openInBrowser is a variable so tests can open nothing.
var openInBrowser = func(path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	var opener *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		opener = exec.Command("open", absolute)
	case "windows":
		opener = exec.Command("rundll32", "url.dll,FileProtocolHandler", absolute)
	default:
		opener = exec.Command("xdg-open", absolute)
	}
	if err := opener.Start(); err != nil {
		return err
	}

	// Openers hand the page over and exit, and fail when a sandbox (like a coding agent's) stops them reaching the
	// browser. Some xdg-open fallbacks stay running with the browser, so one still running is taken as opened.
	exited := make(chan error, 1)
	go func() { exited <- opener.Wait() }()
	select {
	case err := <-exited:
		return err
	case <-time.After(3 * time.Second):
		return nil
	}
}

var (
	liquidTag     = regexp.MustCompile(`(?s){{-?(.*?)-?}}|{%-?(.*?)-?%}`)
	liquidString  = regexp.MustCompile(`"[^"]*"|'[^']*'`)
	liquidPath    = regexp.MustCompile(`[A-Za-z_][\w-]*(?:\.[A-Za-z_][\w-]*|\[\d+\])*`)
	liquidFor     = regexp.MustCompile(`^for\s+([A-Za-z_][\w-]*)\s+in\s+(\S+)`)
	liquidAssign  = regexp.MustCompile(`^(?:assign|capture)\s+([A-Za-z_][\w-]*)`)
	liquidFilter  = regexp.MustCompile(`^\s*[\w-]+:?`)
	liquidKeyword = map[string]bool{"and": true, "or": true, "contains": true, "true": true, "false": true, "nil": true, "null": true, "empty": true, "blank": true, "forloop": true}
)

// testData gives every variable the template's Liquid uses a placeholder, nested the way the template reaches it:
// {{ order.total }} makes {"order": {"total": "[Total]"}}, and {% for item in order.items %} makes order.items a
// list of two items holding the fields used on item.
func testData(sources ...string) string {
	root := &testValue{}
	assigned := map[string]bool{}
	for _, source := range sources {
		var loops []map[string]*testValue
		for _, tag := range liquidTag.FindAllStringSubmatch(source, -1) {
			output, statement := tag[1], strings.TrimSpace(tag[2])
			switch {
			case tag[0][1] == '{':
				root.addPaths(liquidOutputPaths(output), loops, assigned)
			case liquidFor.MatchString(statement):
				match := liquidFor.FindStringSubmatch(statement)
				if liquidPath.FindString(match[2]) != match[2] {
					continue // a range, like (1..3)
				}
				collection := root.resolve(match[2], loops, assigned)
				if collection == nil {
					continue
				}
				item := collection.item()
				item.name = match[1]
				loops = append(loops, map[string]*testValue{match[1]: item})
			case strings.HasPrefix(statement, "endfor"):
				if len(loops) > 0 {
					loops = loops[:len(loops)-1]
				}
			case liquidAssign.MatchString(statement):
				assigned[liquidAssign.FindStringSubmatch(statement)[1]] = true
				if _, expression, ok := strings.Cut(statement, "="); ok {
					root.addPaths(liquidOutputPaths(expression), loops, assigned)
				}
			default:
				name, condition, _ := strings.Cut(statement, " ")
				if name == "if" || name == "elsif" || name == "unless" || name == "case" || name == "when" {
					root.addPaths(liquidPaths(condition), loops, assigned)
				}
			}
		}
	}
	if root.fields == nil {
		return "{}\n"
	}
	data, _ := json.MarshalIndent(root.data("", ""), "", "  ")
	return string(data) + "\n"
}

// liquidOutputPaths finds the variables in an output's value and in its filters' arguments, but not the filters' names.
func liquidOutputPaths(output string) []string {
	parts := strings.Split(liquidString.ReplaceAllString(output, " "), "|")
	paths := liquidPaths(parts[0])
	for _, filter := range parts[1:] {
		paths = append(paths, liquidPaths(liquidFilter.ReplaceAllString(filter, ""))...)
	}
	return paths
}

// liquidPaths finds variable paths like order.items[0].name, leaving out keywords and either side of a colon, as in
// Helo's own {{{ helo:unsubscribe }}}.
func liquidPaths(expression string) []string {
	expression = liquidString.ReplaceAllString(expression, " ")
	var paths []string
	for _, at := range liquidPath.FindAllStringIndex(expression, -1) {
		path := expression[at[0]:at[1]]
		if liquidKeyword[path] || (at[1] < len(expression) && expression[at[1]] == ':') || (at[0] > 0 && expression[at[0]-1] == ':') {
			continue
		}
		paths = append(paths, path)
	}
	return paths
}

// testValue is one value in the test data: an object of fields, a list of items alike, or else a placeholder.
type testValue struct {
	name   string
	fields map[string]*testValue
	list   *testValue
}

func (v *testValue) field(name string) *testValue {
	if v.fields == nil {
		v.fields, v.list = map[string]*testValue{}, nil
	}
	if v.fields[name] == nil {
		v.fields[name] = &testValue{name: name}
	}
	return v.fields[name]
}

func (v *testValue) item() *testValue {
	if v.list == nil && v.fields == nil {
		v.list = &testValue{name: v.name}
	}
	if v.list == nil {
		return &testValue{} // already an object, so this use as a list is left out
	}
	return v.list
}

func (v *testValue) addPaths(paths []string, loops []map[string]*testValue, assigned map[string]bool) {
	for _, path := range paths {
		v.resolve(path, loops, assigned)
	}
}

// resolve finds or adds the value a path reaches, starting from a loop's item when the path starts with its variable.
// Steps that aren't fields or items (the size in items.size) end it there.
func (v *testValue) resolve(path string, loops []map[string]*testValue, assigned map[string]bool) *testValue {
	steps := strings.FieldsFunc(strings.ReplaceAll(path, "[", ".["), func(r rune) bool { return r == '.' })
	if len(steps) == 0 || assigned[steps[0]] || liquidKeyword[steps[0]] {
		return nil
	}
	var current *testValue
	for i := len(loops) - 1; i >= 0 && current == nil; i-- {
		current = loops[i][steps[0]]
	}
	if current == nil {
		current = v.field(steps[0])
	}
	for _, step := range steps[1:] {
		switch {
		case strings.HasPrefix(step, "[") || step == "first" || step == "last":
			current = current.item()
		case step == "size":
			return current
		default:
			current = current.field(step)
		}
	}
	return current
}

// data turns the value into JSON-ready data. The two items of a list are numbered, so they can be told apart.
func (v *testValue) data(name, number string) any {
	switch {
	case v.fields != nil:
		object := map[string]any{}
		for field, value := range v.fields {
			object[field] = value.data(field, number)
		}
		return object
	case v.list != nil:
		return []any{v.list.data(name, "1"), v.list.data(name, "2")}
	case number != "":
		return strings.TrimSuffix(placeholder(v.name), "]") + " " + number + "]"
	default:
		return placeholder(v.name)
	}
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

After every change, run this from the folder that holds helo-templates/:

    helo templates preview %[2]s

It renders the draft and shows it in the preview page, which opens the first time and updates itself after that.

When the draft is ready, and only if you've been asked to save it, run:

    helo templates push %[2]s

It prints the template's link in Helo: pass that on, as Helo is where it's tested and sent from.

If it says the template has changed in Helo since this draft, don't retry: say so, so the changes can be redone on a fresh pull.
`, name, templateID, subjectFile, bodyFile, strings.ToUpper(strings.TrimPrefix(filepath.Ext(bodyFile), ".")), textFile, testDataFile)
}

func absolutePath(path string) string {
	if absolute, err := filepath.Abs(path); err == nil {
		return absolute
	}
	return path
}
