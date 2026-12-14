package commands

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const testTemplateID = "tmpl_1"

var testDraftDir = filepath.Join("helo-templates", testTemplateID)

// fakeAPI serves one template at version 7 and records the bodies it's sent.
type fakeAPI struct {
	renders, updates []map[string]any
	conflict         bool // whether an update is refused, as if the template had changed
}

func (api *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if data, _ := io.ReadAll(r.Body); len(data) > 0 {
		_ = json.Unmarshal(data, &body)
	}
	problem := func(status int, code string) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "code": code, "detail": "Nope."})
	}

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/templates/"+testTemplateID:
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": testTemplateID, "name": "Welcome", "version": 7,
			"subject": "Hi {{ first_name }}", "html": "<p>Welcome to {{ company }}</p>", "text": "Welcome",
		})
	case r.Method == http.MethodPost && r.URL.Path == "/templates/render":
		api.renders = append(api.renders, body)
		if strings.Contains(body["html"].(string), "{% if %}") {
			problem(http.StatusUnprocessableEntity, "validation_failed")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"subject": "Hi Ada", "html": "<p>Welcome to Acme</p>", "text": "Welcome"})
	case r.Method == http.MethodPatch && r.URL.Path == "/templates/"+testTemplateID:
		api.updates = append(api.updates, body)
		if api.conflict {
			problem(http.StatusConflict, "version_conflict")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": testTemplateID, "name": "Welcome", "version": 8})
	default:
		problem(http.StatusNotFound, "not_found")
	}
}

// setUp serves the fake API, runs the test in an empty folder, and records
// the pages it would have opened instead of opening them.
func setUp(t *testing.T) (*fakeAPI, *[]string) {
	t.Helper()
	api := &fakeAPI{}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	t.Setenv("HELO_BASE_URL", server.URL)
	t.Setenv("HELO_API_KEY", "key")
	t.Setenv("HELO_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "none"))

	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(dir) })

	var opened []string
	open := openInBrowser
	openInBrowser = func(path string) error {
		opened = append(opened, path)
		return nil
	}
	t.Cleanup(func() { openInBrowser = open })

	return api, &opened
}

func run(t *testing.T, cmd *cobra.Command, args ...string) error {
	t.Helper()
	cmd.SetArgs(args)
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	return cmd.Execute()
}

func mustRun(t *testing.T, cmd *cobra.Command, args ...string) {
	t.Helper()
	if err := run(t, cmd, args...); err != nil {
		t.Fatalf("%s %v: %v", cmd.Name(), args, err)
	}
}

func readDraftFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(testDraftDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeDraftFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(testDraftDir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertContains(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Errorf("expected %q to contain %q", got, want)
	}
}

func TestPullWritesADraft(t *testing.T) {
	setUp(t)
	mustRun(t, newTemplatesPullCmd(), testTemplateID)

	for name, want := range map[string]string{
		subjectFile:  "Hi {{ first_name }}\n",
		htmlBodyFile: "<p>Welcome to {{ company }}</p>",
		textFile:     "Welcome",
		versionFile:  "7\n",
		nameFile:     "Welcome\n",
	} {
		if got := readDraftFile(t, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	var testData map[string]string
	if err := json.Unmarshal([]byte(readDraftFile(t, testDataFile)), &testData); err != nil {
		t.Fatal(err)
	}
	if testData["first_name"] != "[First name]" || testData["company"] != "[Company]" || len(testData) != 2 {
		t.Errorf("test data = %v, want a placeholder for each variable", testData)
	}

	readme := readDraftFile(t, draftReadmeFile)
	assertContains(t, readme, "body.html: the body (HTML)")
	assertContains(t, readme, "helo templates push "+testTemplateID)

	if gitignore, _ := os.ReadFile(filepath.Join(localDir, ".gitignore")); string(gitignore) != "*\n" {
		t.Errorf("helo-templates/.gitignore = %q, want it to ignore everything", gitignore)
	}
}

func TestPlaceholders(t *testing.T) {
	for variable, want := range map[string]string{
		"first_name":    "[First name]",
		"orderDate":     "[Order date]",
		"company":       "[Company]",
		"support-email": "[Support email]",
	} {
		if got := placeholder(variable); got != want {
			t.Errorf("placeholder(%q) = %q, want %q", variable, got, want)
		}
	}
}

func TestPullReplacesADraft(t *testing.T) {
	setUp(t)
	mustRun(t, newTemplatesPullCmd(), testTemplateID)
	original := readDraftFile(t, htmlBodyFile)
	writeDraftFile(t, htmlBodyFile, "<p>Edited</p>")
	writeDraftFile(t, renderFile, "heloPreview({})")

	mustRun(t, newTemplatesPullCmd(), testTemplateID)
	if got := readDraftFile(t, htmlBodyFile); got != original {
		t.Errorf("body = %q, want the template's own %q", got, original)
	}
	if _, err := os.Stat(filepath.Join(testDraftDir, renderFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the old render is still there, so the next preview wouldn't open the page")
	}
}

func TestPreviewAndPushNeedADraft(t *testing.T) {
	setUp(t)
	for _, cmd := range []*cobra.Command{newTemplatesPreviewCmd(), newTemplatesPushCmd()} {
		err := run(t, cmd, testTemplateID)
		if err == nil {
			t.Fatalf("expected %s to need a draft", cmd.Name())
		}
		assertContains(t, err.Error(), "helo templates pull "+testTemplateID)
	}
}

// The page beside render.js shows whatever heloPreview(...) it's given: that call is the contract between them.
func TestPreviewWritesTheRenderForThePage(t *testing.T) {
	api, opened := setUp(t)
	mustRun(t, newTemplatesPullCmd(), testTemplateID)
	writeDraftFile(t, testDataFile, `{"first_name": "Ada", "company": "Acme"}`)
	mustRun(t, newTemplatesPreviewCmd(), testTemplateID)

	sent := api.renders[0]
	if sent["subject"] != "Hi {{ first_name }}" || sent["html"] != "<p>Welcome to {{ company }}</p>" || sent["text"] != "Welcome" {
		t.Errorf("rendered %v, want the draft's files", sent)
	}
	if data, _ := sent["data"].(map[string]any); data["first_name"] != "Ada" {
		t.Errorf("rendered with data %v, want the test data", sent["data"])
	}

	script := readDraftFile(t, renderFile)
	if !strings.HasPrefix(script, "heloPreview(") || !strings.HasSuffix(script, ")\n") {
		t.Fatalf("render.js = %q, want a heloPreview(...) call", script)
	}
	var rendered map[string]string
	if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(script, "heloPreview("), ")\n")), &rendered); err != nil {
		t.Fatal(err)
	}
	if rendered["subject"] != "Hi Ada" || rendered["html"] != "<p>Welcome to Acme</p>" || rendered["text"] != "Welcome" {
		t.Errorf("render.js holds %v", rendered)
	}

	if page := readDraftFile(t, previewPageFile); !strings.Contains(page, "render.js?") {
		t.Error("the preview page doesn't load render.js")
	}
	if len(*opened) != 1 || !strings.HasSuffix((*opened)[0], previewPageFile) {
		t.Errorf("opened %v, want the preview page once", *opened)
	}
}

func TestPreviewOpensThePageOnlyTheFirstTime(t *testing.T) {
	_, opened := setUp(t)
	mustRun(t, newTemplatesPullCmd(), testTemplateID)
	mustRun(t, newTemplatesPreviewCmd(), testTemplateID)
	mustRun(t, newTemplatesPreviewCmd(), testTemplateID)
	if len(*opened) != 1 {
		t.Errorf("opened the page %d times, want once", len(*opened))
	}

	mustRun(t, newTemplatesPreviewCmd(), testTemplateID, "--open")
	if len(*opened) != 2 {
		t.Error("--open didn't open the page")
	}
}

func TestPreviewSaysWhetherItOpenedThePage(t *testing.T) {
	setUp(t)
	mustRun(t, newTemplatesPullCmd(), testTemplateID)

	preview := func() string {
		var output strings.Builder
		cmd := newTemplatesPreviewCmd()
		cmd.SetArgs([]string{testTemplateID})
		cmd.SetOut(io.Discard)
		cmd.SetErr(&output)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		return output.String()
	}
	assertContains(t, preview(), "Opened the preview in a browser")
	again := preview()
	assertContains(t, again, "refreshes itself")
	if strings.Contains(again, "Opened the preview") {
		t.Errorf("the second preview says it opened the page: %q", again)
	}
}

func TestPreviewPageIsTitledWithTheTemplateName(t *testing.T) {
	setUp(t)
	mustRun(t, newTemplatesPullCmd(), testTemplateID)
	writeDraftFile(t, nameFile, "Tom & Jerry's <news>\n")

	mustRun(t, newTemplatesPreviewCmd(), testTemplateID)
	assertContains(t, readDraftFile(t, previewPageFile), "<title>Tom &amp; Jerry&#39;s &lt;news&gt; – Helo template preview</title>")
}

func TestPreviewPageSaysHowToSave(t *testing.T) {
	setUp(t)
	mustRun(t, newTemplatesPullCmd(), testTemplateID)

	mustRun(t, newTemplatesPreviewCmd(), testTemplateID)
	assertContains(t, readDraftFile(t, previewPageFile), "Save to Helo with <code>helo templates push</code>")
}

func TestPreviewCanBeToldNotToOpenThePage(t *testing.T) {
	_, opened := setUp(t)
	mustRun(t, newTemplatesPullCmd(), testTemplateID)
	mustRun(t, newTemplatesPreviewCmd(), testTemplateID, "--open=false")
	if len(*opened) != 0 {
		t.Errorf("opened %v despite --open=false", *opened)
	}
}

func TestPreviewGivesThePathWhenTheBrowserCantBeOpened(t *testing.T) {
	setUp(t)
	mustRun(t, newTemplatesPullCmd(), testTemplateID)
	openInBrowser = func(path string) error { return errors.New("exit status 1") }

	var output strings.Builder
	cmd := newTemplatesPreviewCmd()
	cmd.SetArgs([]string{testTemplateID, "--open"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(&output)
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	page, err := filepath.Abs(filepath.Join(testDraftDir, previewPageFile))
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, output.String(), "Couldn't open a browser (exit status 1)")
	assertContains(t, output.String(), "\n  "+page+"\n")
}

// The page keeps showing the last render that worked; the error goes to whoever ran preview.
func TestAFailedPreviewKeepsTheLastRender(t *testing.T) {
	setUp(t)
	mustRun(t, newTemplatesPullCmd(), testTemplateID)
	mustRun(t, newTemplatesPreviewCmd(), testTemplateID)
	before := readDraftFile(t, renderFile)

	writeDraftFile(t, htmlBodyFile, "<p>{% if %}</p>")
	if err := run(t, newTemplatesPreviewCmd(), testTemplateID); err == nil {
		t.Fatal("expected the failed render to be reported")
	}
	if after := readDraftFile(t, renderFile); after != before {
		t.Errorf("render.js changed to %q", after)
	}
}

func TestPushSavesFromThePulledVersion(t *testing.T) {
	api, _ := setUp(t)
	mustRun(t, newTemplatesPullCmd(), testTemplateID)
	writeDraftFile(t, htmlBodyFile, "<p>Edited</p>")
	mustRun(t, newTemplatesPushCmd(), testTemplateID)

	sent := api.updates[0]
	if sent["version"] != float64(7) || sent["html"] != "<p>Edited</p>" || sent["subject"] != "Hi {{ first_name }}" {
		t.Errorf("pushed %v, want the draft from version 7", sent)
	}
	if got := readDraftFile(t, versionFile); got != "8\n" {
		t.Errorf(".version = %q, want the saved version, 8", got)
	}
}

func TestPushLinksToTheTemplateInHelo(t *testing.T) {
	push := func() string {
		var output strings.Builder
		cmd := newTemplatesPushCmd()
		cmd.SetArgs([]string{testTemplateID})
		cmd.SetOut(io.Discard)
		cmd.SetErr(&output)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		return output.String()
	}
	setUp(t)
	mustRun(t, newTemplatesPullCmd(), testTemplateID)

	assertContains(t, push(), "Saved to Helo: https://app.helohq.com/templates/"+testTemplateID)

	t.Setenv("HELO_WEB_URL", "http://localhost:3001/")
	assertContains(t, push(), "Saved to Helo: http://localhost:3001/templates/"+testTemplateID)
}

func TestPushWithoutPlainTextClearsIt(t *testing.T) {
	api, _ := setUp(t)
	mustRun(t, newTemplatesPullCmd(), testTemplateID)
	if err := os.Remove(filepath.Join(testDraftDir, textFile)); err != nil {
		t.Fatal(err)
	}
	mustRun(t, newTemplatesPushCmd(), testTemplateID)

	if text, sent := api.updates[0]["text"]; !sent || text != nil {
		t.Errorf("pushed text %v, want null", text)
	}
}

func TestPushIsRefusedWhenTheTemplateChangedInHelo(t *testing.T) {
	api, _ := setUp(t)
	mustRun(t, newTemplatesPullCmd(), testTemplateID)
	api.conflict = true

	err := run(t, newTemplatesPushCmd(), testTemplateID)
	if err == nil {
		t.Fatal("expected the push to be refused")
	}
	assertContains(t, err.Error(), "changed in Helo since this draft was pulled")
	if got := readDraftFile(t, versionFile); got != "7\n" {
		t.Errorf(".version = %q, want it left at 7", got)
	}
}

func TestTestDataFollowsHowTheTemplateUsesItsVariables(t *testing.T) {
	for name, test := range map[string]struct {
		sources []string
		want    string
	}{
		"top-level variables": {
			[]string{"Hi {{ first_name }}"},
			`{"first_name": "[First name]"}`,
		},
		"dotted variables, filter arguments and conditions": {
			[]string{"{{ user.name | default: fallback }}", "{% if vip %}{{ user.plan }}{% endif %}"},
			`{"fallback": "[Fallback]", "user": {"name": "[Name]", "plan": "[Plan]"}, "vip": "[Vip]"}`,
		},
		"a loop's collection, with the fields used on its items": {
			[]string{"{% for item in order.items %}{{ item.title }}{% endfor %}"},
			`{"order": {"items": [{"title": "[Title 1]"}, {"title": "[Title 2]"}]}}`,
		},
		"a loop over plain values": {
			[]string{"{% for tag in tags %}{{ tag }}{% endfor %}"},
			`{"tags": ["[Tag 1]", "[Tag 2]"]}`,
		},
		"a collection reached by position": {
			[]string{"{{ items.first.title }} {{ items[1].price }} {{ items.size }}"},
			`{"items": [{"price": "[Price 1]", "title": "[Title 1]"}, {"price": "[Price 2]", "title": "[Title 2]"}]}`,
		},
		"loops inside loops": {
			[]string{"{% for order in orders %}{% for line in order.lines %}{{ line.sku }}{% endfor %}{% endfor %}"},
			`{"orders": [{"lines": [{"sku": "[Sku 1]"}, {"sku": "[Sku 2]"}]}, {"lines": [{"sku": "[Sku 1]"}, {"sku": "[Sku 2]"}]}]}`,
		},
		"what the template defines itself, and Helo's own placeholders": {
			[]string{`{% assign total = items | size %}{{ total }}{% for item in items %}{{ forloop.index }}{% endfor %}<a href="{{{ helo:unsubscribe }}}">x</a>`},
			`{"items": ["[Item 1]", "[Item 2]"]}`,
		},
		"no variables": {
			[]string{"Hello", ""},
			`{}`,
		},
	} {
		var got, want any
		if err := json.Unmarshal([]byte(testData(test.sources...)), &got); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := json.Unmarshal([]byte(test.want), &want); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if gotJSON, wantJSON := mustJSON(t, got), mustJSON(t, want); gotJSON != wantJSON {
			t.Errorf("%s:\n got %s\nwant %s", name, gotJSON, wantJSON)
		}
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
