package archiver

import (
	"path/filepath"
	"runtime"
	"testing"
)

// A rooted link target with no volume, such as '/outside' from a Unix-made archive, is resolved from the root of
// the link's volume, as the OS does. On Windows filepath.IsAbs is false for it.
func TestResolveLinkTargetRootedPath(t *testing.T) {
	linkDir, err := filepath.Abs(t.TempDir())
	if err != nil {
		t.Fatalf("getting absolute path: %v", err)
	}
	resolved, err := resolveLinkTarget(linkDir, "/outside-of-destination")
	if err != nil {
		t.Fatalf("resolving link target: %v", err)
	}
	expected := filepath.Join(volumeRoot(linkDir), "outside-of-destination")
	if resolved != expected {
		t.Fatalf("expected '%s', got '%s'", expected, resolved)
	}
}

func TestIsRooted(t *testing.T) {
	testCases := []struct {
		path     string
		expected bool
	}{
		{path: "/tmp/x", expected: true},
		{path: "tmp/x", expected: false},
		{path: "../x", expected: false},
		{path: "", expected: false},
	}
	if runtime.GOOS == "windows" {
		testCases = append(testCases,
			struct {
				path     string
				expected bool
			}{path: `\tmp\x`, expected: true},
			struct {
				path     string
				expected bool
			}{path: `C:\tmp\x`, expected: true},
		)
	}
	for _, testCase := range testCases {
		if actual := isRooted(testCase.path); actual != testCase.expected {
			t.Errorf("isRooted(%q): expected %v, got %v", testCase.path, testCase.expected, actual)
		}
	}
}
