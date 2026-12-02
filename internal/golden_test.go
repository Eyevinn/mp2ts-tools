package internal

import (
	"flag"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var update = flag.Bool("update", false, "update the golden files of this test")

func getExpectedOutput(t *testing.T, file string) string {
	t.Helper()
	expected, err := os.ReadFile(file)
	require.NoError(t, err)
	return strings.ReplaceAll(string(expected), "\r\n", "\n")
}

// compareUpdateGolden compares actual with the golden file, or with update
// writes it as the golden file.
func compareUpdateGolden(t *testing.T, actual string, goldenFile string, update bool) {
	t.Helper()
	if update {
		require.NoError(t, os.WriteFile(goldenFile, []byte(actual), 0644))
		return
	}
	require.Equal(t, getExpectedOutput(t, goldenFile), actual, "should produce expected output")
}

// TestMain is to set flags for tests. In particular, the update flag to update golden files.
func TestMain(m *testing.M) {
	flag.Parse()
	os.Exit(m.Run())
}
