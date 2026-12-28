package routes

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// holdsOpen reports whether this process has path open.
func holdsOpen(t *testing.T, path string) bool {
	t.Helper()
	descriptors, err := filepath.Glob("/proc/self/fd/*")
	require.NoError(t, err)
	for _, descriptor := range descriptors {
		// A descriptor may close between the listing and this read.
		if target, err := os.Readlink(descriptor); err == nil && target == path {
			return true
		}
	}
	return false
}

// TestRegister_AccessLogWatcherStopsWithTheApplication covers #2138: once the application context ends and the
// background work has been waited for, the watcher no longer holds the access log open.
func TestRegister_AccessLogWatcherStopsWithTheApplication(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc/self/fd")
	}
	gin.SetMode(gin.TestMode)
	logPath := filepath.Join(t.TempDir(), "access.log")
	t.Setenv("CHARON_CADDY_ACCESS_LOG", logPath)

	ctx, cancel := context.WithCancel(context.Background())
	reg, err := Register(ctx, gin.New(), testutil.OpenMemoryDB(t), testConfig(t, config.Config{JWTSecret: "test-secret"}))
	if err != nil {
		cancel()
	}
	require.NoError(t, err)
	cancelAndWaitOnCleanup(t, cancel, reg)
	require.Eventually(t, func() bool { return holdsOpen(t, logPath) }, 10*time.Second, 10*time.Millisecond)

	cancel()
	waitCtx, stop := context.WithTimeout(context.Background(), backgroundWaitTimeout)
	defer stop()
	require.NoError(t, reg.WaitBackground(waitCtx))
	assert.False(t, holdsOpen(t, logPath), "the watcher still holds the access log after shutdown")
}
