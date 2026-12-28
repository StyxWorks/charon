package services

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingPeerObserver struct{ seen []PeerObservation }

func (r *recordingPeerObserver) Observe(p PeerObservation) { r.seen = append(r.seen, p) }

func peerLogLine(headers string) string {
	return fmt.Sprintf(`{"level":"info","ts":1766743200.5,"logger":"http.log.access","request":{"remote_ip":"172.18.0.5",`+
		`"client_ip":"198.51.100.7","method":"GET","host":"app.example.com","uri":"/","headers":%s},"status":200}`, headers)
}

func TestLogWatcherPeerObserver_SeesEveryParsedLine(t *testing.T) {
	watcher := NewLogWatcher(t.TempDir() + "/access.log")
	t.Cleanup(watcher.Stop)
	ch := watcher.Subscribe()
	observer := &recordingPeerObserver{}
	watcher.RegisterPeerObserver(observer)

	cases := []struct {
		headers   string
		forwarded bool
	}{
		{`{"X-Forwarded-For":["198.51.100.7"]}`, true},
		{`{"X-Forwarded-For":["", "198.51.100.7"]}`, true},
		{`{"X-Forwarded-For":["", "  "]}`, false},
		{`{"X-Forwarded-For":[]}`, false},
		{`{"X-Real-Ip":["198.51.100.7"]}`, false},
		{`null`, false},
	}
	for _, tc := range cases {
		watcher.handleLine(peerLogLine(tc.headers))
	}
	watcher.handleLine("")
	watcher.handleLine("not json")

	require.Len(t, observer.seen, len(cases))
	for i, tc := range cases {
		assert.Equal(t, "172.18.0.5", observer.seen[i].RemoteIP)
		assert.Equal(t, tc.forwarded, observer.seen[i].Forwarded, tc.headers)
		assert.True(t, time.Unix(1766743200, 500_000_000).Equal(observer.seen[i].Time))
	}
	assert.Len(t, ch, len(cases), "every entry still reaches subscribers")
}

func TestLogWatcherPeerObserver_IsOptional(t *testing.T) {
	watcher := NewLogWatcher(t.TempDir() + "/access.log")
	t.Cleanup(watcher.Stop)
	ch := watcher.Subscribe()
	line := peerLogLine(`{"X-Forwarded-For":["198.51.100.7"]}`)

	watcher.handleLine(line)

	require.Len(t, ch, 1)
	assert.Equal(t, *watcher.ParseLogEntry(line), <-ch)
}

// Every management user can read the entry stream, so it must not tell who forwards what.
func TestLogWatcherPeerObserver_EntryJSONIsUnchanged(t *testing.T) {
	watcher := NewLogWatcher(t.TempDir() + "/access.log")
	raw, err := json.Marshal(watcher.ParseLogEntry(peerLogLine(`{"X-Forwarded-For":["198.51.100.7"]}`)))
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(raw, &fields))
	assert.Equal(t, []string{
		"blocked", "client_ip", "duration", "host", "level", "logger", "method", "remote_ip",
		"size", "source", "status", "timestamp", "uri", "user_agent",
	}, slices.Sorted(maps.Keys(fields)))
}
