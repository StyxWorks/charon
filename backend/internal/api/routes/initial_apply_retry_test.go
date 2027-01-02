package routes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/caddy"
	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
)

// scriptedBootstrapper answers each apply with the next result; the last one repeats. afterApply runs after each apply.
type scriptedBootstrapper struct {
	results    []error
	pingErr    error
	applyCalls int
	afterApply func(c *scriptedBootstrapper)
}

func (c *scriptedBootstrapper) Ping(context.Context) error { return c.pingErr }

func (c *scriptedBootstrapper) ApplyConfig(context.Context) error {
	result := c.results[min(c.applyCalls, len(c.results)-1)]
	c.applyCalls++
	if c.afterApply != nil {
		c.afterApply(c)
	}
	return result
}

// unreadableApply is the error of an apply that could not read the database.
func unreadableApply() error {
	return fmt.Errorf("%w: read security settings: disk I/O error", caddy.ErrDatabaseUnreadable)
}

// captureBootLogs collects the log output of the test.
func captureBootLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	logger.Init(false, &out)
	t.Cleanup(func() { logger.Init(false, io.Discard) })
	return &out
}

// TestApplyInitialCaddyConfig_RetriesUnreadableDatabase: a brief read failure at start is tried again, so the current
// settings are applied without anybody changing something.
func TestApplyInitialCaddyConfig_RetriesUnreadableDatabase(t *testing.T) {
	logs := captureBootLogs(t)
	c := &scriptedBootstrapper{results: []error{unreadableApply(), unreadableApply(), unreadableApply(), nil}}
	rec := &doneRecorder{}
	applyInitialCaddyConfig(context.Background(), c, time.Minute, time.Millisecond, rec.onDone)

	assert.Equal(t, 4, c.applyCalls)
	assert.Equal(t, []bool{true}, rec.calls(), "onDone(true) exactly once, after the real apply")
	assert.Equal(t, 1, strings.Count(logs.String(), "disk I/O error"), "only the first failure is logged")
	assert.Contains(t, logs.String(), "Successfully applied initial Caddy config")
}

// TestApplyInitialCaddyConfig_StopsAfterFiveUnreadableAttempts: a lasting read failure is given up, and the log names
// the first and the last failure only.
func TestApplyInitialCaddyConfig_StopsAfterFiveUnreadableAttempts(t *testing.T) {
	logs := captureBootLogs(t)
	c := &scriptedBootstrapper{results: []error{unreadableApply()}}
	rec := &doneRecorder{}
	applyInitialCaddyConfig(context.Background(), c, time.Minute, time.Millisecond, rec.onDone)

	assert.Equal(t, 5, c.applyCalls)
	assert.Equal(t, []bool{false}, rec.calls(), "onDone(false) exactly once")
	assert.Equal(t, 2, strings.Count(logs.String(), "disk I/O error"))
	assert.Contains(t, logs.String(), "Failed to apply initial Caddy config")
}

// TestApplyInitialCaddyConfig_RefusedConfigIsNotRetried: a configuration that Caddy refuses ends the start-up apply,
// also when an earlier attempt could not read the database.
func TestApplyInitialCaddyConfig_RefusedConfigIsNotRetried(t *testing.T) {
	c := &scriptedBootstrapper{results: []error{unreadableApply(), errors.New("refused by the proxy"), nil}}
	rec := &doneRecorder{}
	applyInitialCaddyConfig(context.Background(), c, time.Minute, time.Millisecond, rec.onDone)

	assert.Equal(t, 2, c.applyCalls)
	assert.Equal(t, []bool{false}, rec.calls())
}

// TestApplyInitialCaddyConfig_DeadlineEndsRetries: the retries share the deadline of the wait for Caddy. The log then
// names the failed apply, not a proxy that never answered.
func TestApplyInitialCaddyConfig_DeadlineEndsRetries(t *testing.T) {
	logs := captureBootLogs(t)
	c := &scriptedBootstrapper{
		results:    []error{unreadableApply()},
		afterApply: func(c *scriptedBootstrapper) { c.pingErr = errors.New("down") },
	}
	rec := &doneRecorder{}
	applyInitialCaddyConfig(context.Background(), c, 50*time.Millisecond, time.Millisecond, rec.onDone)

	assert.Equal(t, 1, c.applyCalls)
	assert.Equal(t, []bool{false}, rec.calls())
	assert.Contains(t, logs.String(), "Failed to apply initial Caddy config")
	assert.NotContains(t, logs.String(), "Timeout waiting for Caddy")
}

// TestApplyInitialCaddyConfig_CancelEndsRetries: a shutdown ends the retries.
func TestApplyInitialCaddyConfig_CancelEndsRetries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &scriptedBootstrapper{
		results:    []error{unreadableApply()},
		afterApply: func(*scriptedBootstrapper) { cancel() },
	}
	rec := &doneRecorder{}
	applyInitialCaddyConfig(ctx, c, time.Minute, time.Millisecond, rec.onDone)

	assert.Equal(t, 1, c.applyCalls)
	assert.Equal(t, []bool{false}, rec.calls())
}

// readyCaddyClient answers pings and accepts every configuration.
type readyCaddyClient struct{ loads int }

func (c *readyCaddyClient) Load(context.Context, *caddy.Config) error { c.loads++; return nil }
func (c *readyCaddyClient) Ping(context.Context) error                { return nil }

// TestApplyInitialCaddyConfig_RealManagerRecovers: with the real manager, a settings read that fails twice at start
// ends in an apply of the current settings.
func TestApplyInitialCaddyConfig_RealManagerRecovers(t *testing.T) {
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, MigrateSchema(db))
	failures := 0
	gormfault.Inject(t, db, gormfault.Query, "settings", func(tx *gorm.DB) bool {
		if failures == 2 || !gormfault.VarIs(models.CerberusFeatureSettingKey)(tx) {
			return false
		}
		failures++
		return true
	})
	client := &readyCaddyClient{}
	manager := caddy.NewManager(client, db, t.TempDir(), "", false, config.SecurityConfig{})
	rec := &doneRecorder{}

	applyInitialCaddyConfig(context.Background(), manager, time.Minute, time.Millisecond, rec.onDone)

	assert.Equal(t, 2, failures)
	assert.Equal(t, 1, client.loads)
	assert.Equal(t, []bool{true}, rec.calls())
}
