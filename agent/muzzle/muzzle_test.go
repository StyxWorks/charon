package muzzle_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/agent/muzzle"
)

var errWriterClosed = errors.New("writer closed")

type closableWriter struct {
	mu         sync.Mutex
	buf        bytes.Buffer
	closed     bool
	firstWrite chan struct{}
	once       sync.Once
}

func newClosableWriter() *closableWriter {
	return &closableWriter{firstWrite: make(chan struct{})}
}

func (w *closableWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.firstWrite) })

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, errWriterClosed
	}
	return w.buf.Write(p)
}

func (w *closableWriter) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
}

func (w *closableWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func startUnixHTTPServer(t *testing.T, handler func(net.Conn)) (sockPath string, cleanup func()) {
	t.Helper()

	sockPath = filepath.Join(t.TempDir(), "docker.sock")
	ln, err := net.Listen("unix", sockPath)
	require.NoError(t, err)

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		handler(conn)
	}()

	cleanup = func() {
		_ = ln.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("unix server goroutine did not exit")
		}
	}

	return sockPath, cleanup
}

func TestFilter_Allow(t *testing.T) {
	f := muzzle.New(false)

	tests := []struct {
		method  string
		reqPath string
		allowed bool
	}{
		// --- Allowed: health check ---
		{"GET", "/_ping", true},
		{"GET", "/v1.44/_ping", true},
		{"HEAD", "/_ping", true},
		{"HEAD", "/v1.47/_ping", true},
		{"HEAD", "/containers/json", false},       // HEAD blocked for non-ping paths
		{"HEAD", "/v1.47/containers/json", false}, // HEAD blocked for non-ping paths

		// --- Allowed: GET on versioned paths ---
		{"GET", "/v1.47/containers/json", true},
		{"GET", "/v1.24/containers/json", true},
		{"GET", "/v1.47/containers/abc123/json", true},
		{"GET", "/v1.47/containers/abc123/logs", true},
		{"GET", "/v1.47/containers/abc123/stats", true},
		{"GET", "/v1.47/containers/abc123/top", true},
		{"GET", "/v1.47/info", true},
		{"GET", "/v1.47/images/json", true},
		{"GET", "/v1.47/version", true},
		{"GET", "/v1.47/events", true},
		{"GET", "/v1.47/volumes", true},
		{"GET", "/v1.47/volumes/myvolume", true},
		{"GET", "/v1.47/networks", true},
		{"GET", "/v1.47/networks/mynet", true},
		{"GET", "/v1.47/system/df", true},
		{"GET", "/v1.41/volumes/myvol", true},
		{"GET", "/v1.41/networks/mynet", true},

		// --- Allowed: GET on UNVERSIONED paths (RC8/RC9 fix) ---
		{"GET", "/containers/json", true},
		{"GET", "/containers/abc123/json", true},
		{"GET", "/containers/abc123/logs", true},
		{"GET", "/containers/abc123/stats", true},
		{"GET", "/containers/abc123/top", true},
		{"GET", "/info", true},
		{"GET", "/images/json", true},
		{"GET", "/version", true},
		{"GET", "/events", true},
		{"GET", "/volumes", true},
		{"GET", "/volumes/myvolume", true},
		{"GET", "/networks", true},
		{"GET", "/networks/mynet", true},
		{"GET", "/system/df", true},

		// --- Blocked: mutating methods (read-only session) ---
		{"POST", "/containers/create", false},
		{"DELETE", "/containers/abc123", false},
		{"PUT", "/containers/abc123/start", false},
		{"PATCH", "/v1.47/containers/abc123", false},
		{"POST", "/v1.41/containers/create", false},
		{"DELETE", "/v1.41/containers/abc", false},
		{"PUT", "/v1.41/networks/abc", false},
		{"PATCH", "/v1.41/containers/abc/update", false},

		// --- Blocked: paths not on allowlist ---
		{"GET", "/containers/abc123/start", false},
		{"GET", "/containers/abc123/stop", false},
		{"GET", "/exec/abc123/start", false},
		{"GET", "/build", false},
		{"GET", "/v1.47/exec/abc123", false},
		{"GET", "/v1.41/exec/abc/start", false},
		{"GET", "/v1.41/containers/prune", false},

		// --- Path traversal: path.Clean normalises before matching ---
		{"GET", "/v1.47/../containers/json", true},     // resolves to /containers/json — allowed
		{"GET", "/containers/../../etc/passwd", false}, // resolves to /etc/passwd — blocked
		{"GET", "/v1.44//containers/json", true},       // double slash after a legitimate version prefix

		// --- GH #1160 regression: normalizeDockerPath strips the version
		// prefix BEFORE path.Clean runs, so a version prefix only revealed by
		// resolving ".." segments must NOT be treated as a version prefix
		// (divergence row 1) — the un-normalized "/foo/../v1.44/..." is not
		// on the allowlist even after Clean resolves it to
		// "/v1.44/images/x/json", since versionPrefixRe already ran against
		// the raw, traversal-disguised path and found no match there.
		{"GET", "/foo/../v1.44/images/x/json", false},

		// --- GH #1160 regression: versionPrefixRe requires a numeric
		// major.minor segment (^/v\d+\.\d+); a "v"-prefixed segment that
		// isn't numeric must not be accepted as a version prefix (divergence
		// row 2, read path; row 2 HEAD variant) ---
		{"GET", "/vFOO/containers/json", false},
		{"HEAD", "/vBOGUS/_ping", false},

		// --- Allowed: single-segment image/distribution inspect (prefix/suffix match) ---
		{"GET", "/images/alpine/json", true},
		{"GET", "/v1.44/images/alpine/json", true},
		{"GET", "/distribution/alpine/json", true},
		{"GET", "/v1.44/distribution/alpine/json", true},

		// --- Blocked: non-"/json"-suffixed image/distribution endpoints stay
		// blocked; the prefix/suffix match is intentionally narrow.
		{"GET", "/images/create", false},
		{"GET", "/images/ghcr.io/org/repo/history", false},
		{"GET", "/images/ghcr.io/org/repo/get", false},
		{"GET", "/images/ghcr.io/org/repo/changes", false},
		{"GET", "/distribution/create", false},

		// --- Blocked: non-GET on image/distribution inspect paths, including
		// namespaced ones, confirms the unconditional GET-only check still
		// runs before the new prefix/suffix match.
		{"POST", "/images/ghcr.io/org/repo/json", false},
		{"POST", "/distribution/ghcr.io/org/repo/json", false},
		{"DELETE", "/v1.44/images/ghcr.io/org/repo/json", false},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.reqPath, func(t *testing.T) {
			got := f.Allow(tt.method, tt.reqPath)
			assert.Equal(t, tt.allowed, got)
		})
	}
}

// TestFilter_Allow_NamespacedImagePaths proves the fix for the same
// namespaced-image-reference bug already found and fixed once in
// backend/internal/orthrus/muzzle.go (commits 98a68b67 and b71cbd62):
// /images/{name}/json and /distribution/{name}/json must match resource
// identifiers containing multiple "/"-separated segments (the overwhelming
// majority of real-world image references), not just single-segment names
// like "nginx". Uses prefix/suffix matching instead of path.Match, whose
// "*" does not cross "/".
func TestFilter_Allow_NamespacedImagePaths(t *testing.T) {
	f := muzzle.New(false)

	refs := []string{
		"ghcr.io/org/repo",
		"lscr.io/linuxserver/prowlarr",
		"someuser/reponame",
		"registry.example.com/team/project/image",
	}

	for _, prefix := range []string{"/images/", "/distribution/"} {
		for _, ref := range refs {
			p := prefix + ref + "/json"
			t.Run(p, func(t *testing.T) {
				assert.True(t, f.Allow("GET", p))
			})

			vp := "/v1.44" + prefix + ref + "/json"
			t.Run(vp, func(t *testing.T) {
				assert.True(t, f.Allow("GET", vp))
			})
		}
	}
}

// TestFilter_Allow_NamespacedImagePaths_NonGETBlocked confirms the
// unconditional GET-only enforcement in Allow (which runs before any path
// match) still rejects writes against namespaced image/distribution paths
// for a read-only session, now that they pass the allowlist's path check.
func TestFilter_Allow_NamespacedImagePaths_NonGETBlocked(t *testing.T) {
	f := muzzle.New(false)

	paths := []string{
		"/images/ghcr.io/org/repo/json",
		"/v1.44/images/ghcr.io/org/repo/json",
		"/distribution/ghcr.io/org/repo/json",
		"/v1.44/distribution/ghcr.io/org/repo/json",
	}

	for _, p := range paths {
		for _, method := range []string{"POST", "PUT", "DELETE", "PATCH"} {
			t.Run(method+" "+p, func(t *testing.T) {
				assert.False(t, f.Allow(method, p))
			})
		}
	}
}

func TestFilter_ServeProxy_Blocked_POST(t *testing.T) {
	f := muzzle.New(false)

	reqStr := "POST /v1.41/containers/create HTTP/1.1\r\nHost: localhost\r\nContent-Length: 0\r\n\r\n"
	var buf bytes.Buffer

	err := f.ServeProxy("/tmp/nonexistent.sock", strings.NewReader(reqStr), &buf)
	require.Error(t, err)
	assert.Contains(t, buf.String(), "403")
}

func TestFilter_ServeProxy_Blocked_DELETE(t *testing.T) {
	f := muzzle.New(false)

	reqStr := "DELETE /v1.41/containers/abc HTTP/1.1\r\nHost: localhost\r\n\r\n"
	var buf bytes.Buffer

	err := f.ServeProxy("/tmp/nonexistent.sock", strings.NewReader(reqStr), &buf)
	require.Error(t, err)
	assert.Contains(t, buf.String(), "403")
}

func TestFilter_ServeProxy_Blocked_PUT(t *testing.T) {
	f := muzzle.New(false)

	reqStr := "PUT /v1.41/networks/abc HTTP/1.1\r\nHost: localhost\r\nContent-Length: 0\r\n\r\n"
	var buf bytes.Buffer

	err := f.ServeProxy("/tmp/nonexistent.sock", strings.NewReader(reqStr), &buf)
	require.Error(t, err)
	assert.Contains(t, buf.String(), "403")
}

func TestFilter_ServeProxy_Blocked_UnversionedPost(t *testing.T) {
	f := muzzle.New(false)

	reqStr := "POST /containers/create HTTP/1.1\r\nHost: localhost\r\nContent-Length: 0\r\n\r\n"
	var buf bytes.Buffer

	err := f.ServeProxy("/tmp/nonexistent.sock", strings.NewReader(reqStr), &buf)
	require.Error(t, err)
	assert.Contains(t, buf.String(), "403")
}

func TestServeProxy_ConnectionCloseSetOnRequest(t *testing.T) {
	f := muzzle.New(false)

	reqSeen := make(chan *http.Request, 1)
	serverErr := make(chan error, 1)

	sockPath, cleanup := startUnixHTTPServer(t, func(conn net.Conn) {
		defer func() { _ = conn.Close() }()

		req, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil {
			serverErr <- err
			return
		}
		reqSeen <- req

		_, err = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 5\r\nConnection: close\r\n\r\nhello")
		if err != nil {
			serverErr <- err
		}
	})
	defer cleanup()

	var out bytes.Buffer
	req := "GET /containers/json HTTP/1.1\r\nHost: localhost\r\n\r\n"
	err := f.ServeProxy(sockPath, strings.NewReader(req), &out)
	require.NoError(t, err)

	seen := <-reqSeen
	select {
	case err := <-serverErr:
		require.NoError(t, err)
	default:
	}
	assert.True(t, seen.Close)
	assert.Equal(t, "close", strings.ToLower(seen.Header.Get("Connection")))
	assert.Contains(t, out.String(), "200 OK")
	assert.Contains(t, out.String(), "hello")
}

func TestServeProxy_CompletesAfterDockerResponse(t *testing.T) {
	f := muzzle.New(false)
	serverErr := make(chan error, 1)
	body := `{"status":"ok"}`

	sockPath, cleanup := startUnixHTTPServer(t, func(conn net.Conn) {
		defer func() { _ = conn.Close() }()

		_, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil {
			serverErr <- err
			return
		}

		_, err = fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
		if err != nil {
			serverErr <- err
		}
	})
	defer cleanup()

	var out bytes.Buffer
	req := "GET /containers/json HTTP/1.1\r\nHost: localhost\r\n\r\n"

	done := make(chan error, 1)
	go func() {
		done <- f.ServeProxy(sockPath, strings.NewReader(req), &out)
	}()

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("ServeProxy did not return after complete response")
	}

	assert.Contains(t, out.String(), body)
	select {
	case err := <-serverErr:
		require.NoError(t, err)
	default:
	}
}

func TestServeProxy_StreamingResponseTerminatesOnWriterClose(t *testing.T) {
	f := muzzle.New(false)

	serverWriteErr := make(chan error, 1)
	serverErr := make(chan error, 1)

	sockPath, cleanup := startUnixHTTPServer(t, func(conn net.Conn) {
		defer func() { _ = conn.Close() }()

		_, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil {
			serverErr <- err
			return
		}

		_, err = io.WriteString(conn, "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n")
		if err != nil {
			serverErr <- err
			return
		}

		for {
			if _, writeErr := io.WriteString(conn, "6\r\nhello!\r\n"); writeErr != nil {
				serverWriteErr <- writeErr
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	defer cleanup()

	w := newClosableWriter()
	req := "GET /events HTTP/1.1\r\nHost: localhost\r\n\r\n"

	done := make(chan error, 1)
	go func() {
		done <- f.ServeProxy(sockPath, strings.NewReader(req), w)
	}()

	select {
	case <-w.firstWrite:
	case <-time.After(2 * time.Second):
		t.Fatal("stream did not start")
	}

	w.Close()

	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("ServeProxy did not return after writer close")
	}

	select {
	case err := <-serverWriteErr:
		require.Error(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("mock docker stream did not observe closed connection")
	}

	select {
	case err := <-serverErr:
		require.NoError(t, err)
	default:
	}
}

// TestFilter_ServeProxy_DockerWriteError_ReturnsError targets muzzle.go's
// req.Write(conn) failure branch: ServeProxy dials the Docker socket
// successfully, but writing the forwarded request fails.
//
// The failure is forced deterministically by declaring a Content-Length
// longer than the body actually sent. http.ReadRequest accepts the header
// as-is, and copying the truncated body during req.Write then fails with
// io.ErrUnexpectedEOF. The listener is kept open (never closed mid-dial) so
// the dial always succeeds and the error surfaces on the write, not earlier.
func TestFilter_ServeProxy_DockerWriteError_ReturnsError(t *testing.T) {
	f := muzzle.New(false)

	sockPath := filepath.Join(t.TempDir(), "docker.sock")
	ln, err := net.Listen("unix", sockPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	// Content-Length says 10 bytes but only 3 follow.
	reqStr := "GET /containers/json HTTP/1.1\r\nHost: localhost\r\nContent-Length: 10\r\n\r\nabc"

	var buf bytes.Buffer
	serveErr := f.ServeProxy(sockPath, strings.NewReader(reqStr), &buf)

	require.Error(t, serveErr)
	assert.Contains(t, serveErr.Error(), "forward request to docker")
}

// --- Write-mode tests ---
//
// Write mode is a deliberate full-access operator trust decision (see
// Filter's doc comment in muzzle.go): once a connection has write_enabled,
// every request is permitted unconditionally, regardless of endpoint or
// body content. These tests prove that blanket behavior directly, mirroring
// backend/internal/orthrus/muzzle_test.go's copies in intent (though this
// package's Allow(method, path) is called directly rather than through the
// httptest-based ServeHTTP the backend uses, since Filter has no
// http.Handler interface of its own).

func TestFilter_Allow_WriteEndpoints_BlockedWhenWriteDisabled(t *testing.T) {
	f := muzzle.New(false)

	cases := []struct {
		method string
		path   string
	}{
		{"POST", "/containers/create"},
		{"POST", "/images/create"},
		{"POST", "/containers/abc123/start"},
		{"POST", "/containers/abc123/stop"},
		{"POST", "/containers/abc123/restart"},
		{"POST", "/containers/abc123/rename"},
		{"DELETE", "/containers/abc123"},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			assert.False(t, f.Allow(tc.method, tc.path))
		})
	}
}

// TestFilter_Allow_WriteEnabled_AnyEndpointAllowed mirrors
// backend/internal/orthrus/muzzle_test.go's
// TestMuzzle_WriteEnabled_AnyEndpointAllowed: every one of these paths — the
// six operations write mode originally shipped with, PLUS endpoints that
// were explicitly excluded forever under the old fixed-endpoint-allowlist
// design (exec, build, prune, auth, commit, image delete,
// network/volume create/delete) — now succeeds for a write-enabled session.
func TestFilter_Allow_WriteEnabled_AnyEndpointAllowed(t *testing.T) {
	f := muzzle.New(true)

	cases := []struct {
		method string
		path   string
	}{
		{"POST", "/containers/create"},
		{"POST", "/images/create"},
		{"POST", "/containers/abc123/start"},
		{"POST", "/containers/abc123/stop"},
		{"POST", "/containers/abc123/restart"},
		{"POST", "/containers/abc123/rename"},
		{"DELETE", "/containers/abc123"},
		{"POST", "/v1.44/containers/abc123/start"},
		{"DELETE", "/v1.44/containers/abc123"},
		{"POST", "/containers/abc123/exec"},
		{"POST", "/exec/xyz/start"},
		{"DELETE", "/images/nginx"},
		{"POST", "/build"},
		{"POST", "/system/prune"},
		{"POST", "/auth"},
		{"POST", "/commit"},
		{"POST", "/networks/create"},
		{"DELETE", "/networks/mynet"},
		{"POST", "/volumes/create"},
		{"DELETE", "/volumes/myvol"},
		// Even a fake/non-numeric version prefix no longer matters for
		// write-enabled sessions — there is no path-pattern matching left
		// in the write path for such a prefix to evade or be caught by.
		{"POST", "/vFOO/containers/abc/start"},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			assert.True(t, f.Allow(tc.method, tc.path))
		})
	}
}

// TestFilter_Allow_ContainerRename_QueryParamNameAllowed proves the
// Dockhand image-update rename step end-to-end on the agent side: Docker's
// rename endpoint takes the new container name via a "?name=" query
// parameter, not a request body. Allow receives req.URL.Path (query string
// already split off by the caller, mirroring ServeProxy's real usage), so
// the query string itself is irrelevant to the match — passing it here just
// documents that a realistic rename call site (path plus query) is what
// write mode unblocks.
func TestFilter_Allow_ContainerRename_QueryParamNameAllowed(t *testing.T) {
	f := muzzle.New(true)

	containerID := "3f4d9e2a1b6c8f0d7e5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c4d3e"
	assert.True(t, f.Allow("POST", "/containers/"+containerID+"/rename"))
	assert.True(t, f.Allow("POST", "/v1.44/containers/"+containerID+"/rename"))
}

// --- Shared anti-drift corpus ---
//
// Loads the exact same testdata/muzzle_corpus.json file that
// backend/internal/orthrus/muzzle_test.go's TestMuzzle_SharedCorpus loads,
// via a relative path across the module boundary — agent/ is a separate Go
// module but plain file I/O in a test isn't constrained by Go import
// resolution, so a single JSON fixture can be the source of truth for both
// independently-maintained allowlist implementations. Now that write mode
// grants full access unconditionally, the corpus's remaining value is
// proving the read-only path-matching logic (still complex/divergence-prone)
// and the write-mode/read-mode boundary agree between both implementations.

type muzzleCorpusCase struct {
	Description       string          `json:"description"`
	Method            string          `json:"method"`
	Path              string          `json:"path"`
	Body              json.RawMessage `json:"body,omitempty"`
	AgentWriteEnabled bool            `json:"agent_write_enabled"`
	WantAllowed       bool            `json:"want_allowed"`
}

func loadMuzzleCorpus(t *testing.T) []muzzleCorpusCase {
	t.Helper()
	data, err := os.ReadFile("../../backend/internal/orthrus/testdata/muzzle_corpus.json")
	require.NoError(t, err)
	var cases []muzzleCorpusCase
	require.NoError(t, json.Unmarshal(data, &cases))
	require.NotEmpty(t, cases)
	return cases
}

func TestFilter_SharedCorpus(t *testing.T) {
	cases := loadMuzzleCorpus(t)
	for _, tc := range cases {
		t.Run(tc.Description, func(t *testing.T) {
			f := muzzle.New(tc.AgentWriteEnabled)

			// The corpus's Path field may include a query string (e.g.
			// "/images/create?fromImage=nginx&tag=latest"), which Allow
			// expects to have already been split off by the caller (mirrors
			// how ServeProxy passes req.URL.Path, not req.URL.RequestURI()).
			p := tc.Path
			if idx := strings.IndexByte(p, '?'); idx >= 0 {
				p = p[:idx]
			}

			got := f.Allow(tc.Method, p)
			assert.Equal(t, tc.WantAllowed, got)
		})
	}
}
