package membership_test

import (
	"fmt"
	"log/slog"
	"os"
	"testing"
)

// TestMain runs once per package, before any test starts, so the global
// log level is set without racing with parallel tests.
func TestMain(m *testing.M) {
	slog.SetLogLoggerLevel(slog.LevelDebug)
	fmt.Fprintln(os.Stderr, "Set SERF_TEST_LOG=1 to let everything through, for debugging.")
	os.Exit(m.Run())
}
