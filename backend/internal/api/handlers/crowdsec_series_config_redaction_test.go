package handlers

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/styxworks/charon/backend/internal/crowdsec"
)

// The engine config (config.yaml and config.yaml.local) holds the database credentials of an external database,
// the registration token and URL passwords. The export blanks them; an import on the same host puts them back
// from the config it replaces, and on another host reports the file.

func crowdsecConfigFixture(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "crowdsec", "testdata", "config", name)) //nolint:gosec // G304: fixed testdata directory
	require.NoError(t, err)
	return string(raw)
}

func exportTreeWith(t *testing.T, dir string, files map[string]string) (*gin.Engine, *httptest.ResponseRecorder) {
	t.Helper()
	seedRealLayout(t, dir)
	writeTree(t, dir, files)
	_, r := newImportRouter(t, dir)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/crowdsec/export", http.NoBody))
	return r, w
}

func parsedMap(t *testing.T, text string) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(text), &m), text)
	return m
}

func omittedHeader(t *testing.T, w *httptest.ResponseRecorder) []string {
	t.Helper()
	raw := w.Header().Get("X-Charon-Omitted-Files")
	if raw == "" {
		return nil
	}
	var names []string
	require.NoError(t, json.Unmarshal([]byte(raw), &names))
	return names
}

func entriesOf(t *testing.T, archive []byte) map[string]string {
	t.Helper()
	gr, err := gzip.NewReader(bytes.NewReader(archive))
	require.NoError(t, err)
	tr := tar.NewReader(gr)
	out := map[string]string{}
	for {
		hdr, nextErr := tr.Next()
		if errors.Is(nextErr, io.EOF) {
			return out
		}
		require.NoError(t, nextErr)
		body, readErr := io.ReadAll(tr)
		require.NoError(t, readErr)
		out[filepath.ToSlash(hdr.Name)] = string(body)
	}
}

func hasName(names []string, base string) bool {
	for _, n := range names {
		if n == base || strings.HasSuffix(n, "/"+base) {
			return true
		}
	}
	return false
}

// configBodiesOf reads the regular config.yaml* files under dir, keyed by their slash path relative to dir.
// It runs before an import so a failure can show what the import had to restore from.
func configBodiesOf(dir string) map[string]string {
	out := map[string]string{}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || !d.Type().IsRegular() || !strings.HasPrefix(d.Name(), "config.yaml") {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		raw, err := os.ReadFile(p) //nolint:gosec // G304: test temp dir
		if err != nil {
			out[filepath.ToSlash(rel)] = fmt.Sprintf("<unreadable: %v>", err)
			return nil
		}
		out[filepath.ToSlash(rel)] = string(raw)
		return nil
	})
	return out
}

// placeholderFields lists the dotted key paths whose scalar value is the redaction placeholder, so a
// failure shows exactly which fields are still blanked after the merge.
func placeholderFields(text string) []string {
	var doc any
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return []string{fmt.Sprintf("<unparsable: %v>", err)}
	}
	var out []string
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch node := v.(type) {
		case map[string]any:
			for k, child := range node {
				walk(path+"."+k, child)
			}
		case map[any]any:
			for k, child := range node {
				walk(fmt.Sprintf("%s.%v", path, k), child)
			}
		case []any:
			for i, child := range node {
				walk(fmt.Sprintf("%s[%d]", path, i), child)
			}
		case string:
			if node == crowdsec.RedactedPlaceholder {
				out = append(out, path)
			}
		}
	}
	walk("", doc)
	sort.Strings(out)
	return out
}

func describeConfigText(text string) string {
	return fmt.Sprintf("bytes=%d fake_secret_mentions=%d placeholder_fields=%v",
		len(text), strings.Count(text, "FAKE-"), placeholderFields(text))
}

func describeConfigBodies(bodies map[string]string) string {
	keys := make([]string, 0, len(bodies))
	for k := range bodies {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "  %s: %s\n", k, describeConfigText(bodies[k]))
	}
	if b.Len() == 0 {
		b.WriteString("  <none>\n")
	}
	return b.String()
}

// describeTree lists every entry under dir with its kind, and the placeholder state of config.yaml* files.
func describeTree(dir string) string {
	var b strings.Builder
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		rel, _ := filepath.Rel(dir, p)
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		switch {
		case walkErr != nil:
			fmt.Fprintf(&b, "  %s: walk error: %v\n", rel, walkErr)
		case d.Type()&fs.ModeSymlink != 0:
			target, _ := os.Readlink(p)
			fmt.Fprintf(&b, "  %s -> %s (symlink)\n", rel, target)
		case d.IsDir():
			fmt.Fprintf(&b, "  %s/ (dir)\n", rel)
		case strings.HasPrefix(d.Name(), "config.yaml"):
			raw, _ := os.ReadFile(p) //nolint:gosec // G304: test temp dir
			fmt.Fprintf(&b, "  %s: %s\n", rel, describeConfigText(string(raw)))
		default:
			fmt.Fprintf(&b, "  %s (file)\n", rel)
		}
		return nil
	})
	return b.String()
}

// importFailureReport is built only when the same-host import subtest has failed. It shows the config state
// before the import, the data dir after it, every snapshot the import took, what ScanPlaceholders reports, and
// the raw import response.
func importFailureReport(dir string, before map[string]string, response string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "same-host import diagnostics (data dir %s)\n", dir)
	b.WriteString("config files before import:\n")
	b.WriteString(describeConfigBodies(before))
	b.WriteString("data dir after import:\n")
	b.WriteString(describeTree(dir))
	if entries, err := os.ReadDir(filepath.Dir(dir)); err != nil {
		fmt.Fprintf(&b, "read parent dir: %v\n", err)
	} else {
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), filepath.Base(dir)+".backup.") {
				continue
			}
			snap := filepath.Join(filepath.Dir(dir), e.Name())
			fmt.Fprintf(&b, "snapshot %s:\n", snap)
			b.WriteString(describeTree(snap))
		}
	}
	names, err := crowdsec.ScanPlaceholders(dir)
	fmt.Fprintf(&b, "ScanPlaceholders after import: %v (err=%v)\n", names, err)
	fmt.Fprintf(&b, "import response: %s\n", response)
	return b.String()
}

func TestExportConfigRouteBlanksDatabaseCredentials(t *testing.T) {
	t.Parallel()
	for _, fixture := range []string{"mysql.yaml", "postgres.yaml"} {
		t.Run(fixture, func(t *testing.T) {
			t.Parallel()
			original := crowdsecConfigFixture(t, fixture)
			_, w := exportTreeWith(t, t.TempDir(), map[string]string{"config/config.yaml": original})
			require.Equal(t, http.StatusOK, w.Code)

			entries := entriesOf(t, w.Body.Bytes())

			for name, body := range entries {
				assert.NotContains(t, body, "FAKE-", name)
			}
			cfg := parsedMap(t, entries["config/config.yaml"])
			db := cfg["db_config"].(map[string]any)
			assert.Equal(t, crowdsec.RedactedPlaceholder, db["user"])
			assert.Equal(t, crowdsec.RedactedPlaceholder, db["password"])
			assert.Equal(t, "192.0.2.50", db["host"])
		})
	}
}

func TestExportConfigRouteKeepsAConfigWithoutSecretsAsWritten(t *testing.T) {
	t.Parallel()
	original := crowdsecConfigFixture(t, "dist.yaml")
	_, w := exportTreeWith(t, t.TempDir(), map[string]string{"config/config.yaml": original})
	require.Equal(t, http.StatusOK, w.Code)

	assert.Equal(t, original, entriesOf(t, w.Body.Bytes())["config/config.yaml"])
	assert.Empty(t, omittedHeader(t, w))
}

func TestExportConfigRouteRefusesAConfigItCouldNotRedact(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"anchors_alias.yaml":       crowdsecConfigFixture(t, "anchors_alias.yaml"),
		"anchors_alias_value.yaml": crowdsecConfigFixture(t, "anchors_alias_value.yaml"),
		"unparsable":               "api: [unclosed\ndb_config:\n  password: FAKE-broken-0001\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, w := exportTreeWith(t, t.TempDir(), map[string]string{"config/config.yaml": content})

			require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
			var body map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, "export_config_unsafe", body["error_code"])
			assert.NotEmpty(t, body["error"])
			assert.NotContains(t, w.Body.String(), "FAKE-")
			assert.Empty(t, omittedHeader(t, w))
		})
	}
}

// On the same host the import puts the blanked values back from the config it replaces.
func TestImportConfigRestoresBlankedConfigValuesOnTheSameHost(t *testing.T) {
	t.Parallel()
	cases := map[string]map[string]string{
		"database credentials": {"config/config.yaml": crowdsecConfigFixture(t, "mysql.yaml")},
		"registration token":   {"config/config.yaml": crowdsecConfigFixture(t, "auto_registration_token.yaml")},
		"url password":         {"config/config.yaml": crowdsecConfigFixture(t, "url_userinfo.yaml")},
		"local override": {
			"config/config.yaml":       crowdsecConfigFixture(t, "dist.yaml"),
			"config/config.yaml.local": "db_config:\n  type: mysql\n  user: fakeuser\n  password: FAKE-local-0014\n",
		},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			r, w := exportTreeWith(t, dir, files)
			require.Equal(t, http.StatusOK, w.Code)

			before := configBodiesOf(dir)
			imp := httptest.NewRecorder()
			r.ServeHTTP(imp, importBytesRequest(t, w.Body.Bytes()))
			t.Cleanup(func() {
				if t.Failed() {
					t.Log(importFailureReport(dir, before, imp.Body.String()))
				}
			})

			require.Equal(t, http.StatusOK, imp.Code, imp.Body.String())
			for rel, original := range files {
				assert.Equal(t, parsedMap(t, original), parsedMap(t, readTreeFile(t, filepath.Join(dir, filepath.FromSlash(rel)))), rel)
			}
			names, _ := needsValuesOf(t, imp)
			assert.False(t, hasName(names, "config.yaml") || hasName(names, "config.yaml.local"), "nothing is left to supply: %v", names)
		})
	}
}

// On another host there is nothing to restore from: the placeholders stay and the files are reported.
func TestImportConfigReportsBlankedConfigValuesOnAnotherHost(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		"config": {map[string]string{"config/config.yaml": crowdsecConfigFixture(t, "mysql.yaml")}, "config.yaml"},
		"local override": {map[string]string{
			"config/config.yaml":       crowdsecConfigFixture(t, "dist.yaml"),
			"config/config.yaml.local": "db_config:\n  type: mysql\n  user: fakeuser\n  password: FAKE-local-0014\n",
		}, "config.yaml.local"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, exported := exportTreeWith(t, t.TempDir(), tc.files)
			require.Equal(t, http.StatusOK, exported.Code)
			target := t.TempDir()
			seedRealLayout(t, target)
			_, targetRouter := newImportRouter(t, target)

			imp := httptest.NewRecorder()
			targetRouter.ServeHTTP(imp, importBytesRequest(t, exported.Body.Bytes()))

			require.Equal(t, http.StatusOK, imp.Code, imp.Body.String())
			names, present := needsValuesOf(t, imp)
			require.True(t, present)
			assert.True(t, hasName(names, tc.want), "%q is not reported: %v", tc.want, names)
			got := readTreeFile(t, filepath.Join(target, filepath.FromSlash("config/"+tc.want)))
			assert.Contains(t, got, crowdsec.RedactedPlaceholder)
			assert.NotContains(t, got, "FAKE-")
		})
	}
}
