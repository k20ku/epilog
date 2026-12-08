package membership

import (
	"io"
	"os"

	"github.com/hashicorp/logutils"
)

// LogFilter drops serf/memberlist log lines below WARN.
// With -v it lets everything through, for debugging.
func LogFilter() io.Writer {
	min := logutils.LogLevel("WARN")
	// Set SERF_TEST_LOG=1 to let everything through, for debugging.
	if os.Getenv("SERF_TEST_LOG") != "" {
		min = "DEBUG"
	}
	return &logutils.LevelFilter{
		Levels:   []logutils.LogLevel{"DEBUG", "INFO", "WARN", "ERR"},
		MinLevel: min,
		Writer:   os.Stderr,
	}
}
