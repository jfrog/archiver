package archiver_test

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jfrog/archiver/v3"
)

// newLinksTestDirs creates a temp dir with a "dest" subdir and a file "outside.txt" next to it.
func newLinksTestDirs(t *testing.T) (tmp, destination, outsideFile string) {
	t.Helper()
	tmp = t.TempDir()
	destination = filepath.Join(tmp, "dest")
	if err := os.MkdirAll(destination, 0755); err != nil {
		t.Fatalf("creating destination dir: %v", err)
	}
	outsideFile = filepath.Join(tmp, "outside.txt")
	if err := os.WriteFile(outsideFile, []byte("outside"), 0644); err != nil {
		t.Fatalf("writing outside file: %v", err)
	}
	return
}

func requireSymlink(t *testing.T, linkPath, expectedTarget string) {
	t.Helper()
	target, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("reading symlink '%s': %v", linkPath, err)
	}
	// On Windows, os.Symlink stores the target with backslashes.
	expectedTarget = filepath.FromSlash(expectedTarget)
	if target != expectedTarget {
		t.Fatalf("expected symlink '%s' to point to '%s', got '%s'", linkPath, expectedTarget, target)
	}
}

func requireNotExist(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Lstat(p); !os.IsNotExist(err) {
		t.Fatalf("expected '%s' to not be created, got err=%v", p, err)
	}
}

func TestTar_Unarchive_AllowLinksOutsideDestination(t *testing.T) {
	tmp, destination, outsideFile := newLinksTestDirs(t)
	archivePath := filepath.Join(tmp, "links.tar")
	writeTarFile(t, archivePath, []tarEntry{
		{name: "abs_link", typeflag: tar.TypeSymlink, linkname: outsideFile},
		{name: "rel_link", typeflag: tar.TypeSymlink, linkname: "../outside.txt"},
		{name: "hard_link", typeflag: tar.TypeLink, linkname: "../outside.txt"},
	})

	tarArchiver := archiver.NewTar()
	tarArchiver.AllowLinksOutsideDestination = true
	if err := tarArchiver.Unarchive(archivePath, destination); err != nil {
		t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
	}

	requireSymlink(t, filepath.Join(destination, "abs_link"), outsideFile)
	requireSymlink(t, filepath.Join(destination, "rel_link"), "../outside.txt")
	assertSameFile(t, requireRegularFile(t, filepath.Join(destination, "hard_link")), requireRegularFile(t, outsideFile))
}

// The default must keep blocking links outside the destination.
func TestTar_Unarchive_LinksOutsideDestinationBlockedByDefault(t *testing.T) {
	tmp, destination, outsideFile := newLinksTestDirs(t)
	archivePath := filepath.Join(tmp, "links.tar")
	writeTarFile(t, archivePath, []tarEntry{
		{name: "abs_link", typeflag: tar.TypeSymlink, linkname: outsideFile},
		{name: "rel_link", typeflag: tar.TypeSymlink, linkname: "../outside.txt"},
		{name: "hard_link", typeflag: tar.TypeLink, linkname: "../outside.txt"},
	})

	if err := archiver.NewTar().Unarchive(archivePath, destination); err != nil {
		t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
	}

	for _, name := range []string{"abs_link", "rel_link", "hard_link"} {
		requireNotExist(t, filepath.Join(destination, name))
	}
}

// AllowLinksOutsideDestination relaxes only the link target check: entries whose own path escapes the destination
// are still rejected.
func TestTar_Unarchive_AllowLinksOutsideDestinationKeepsEntryPathCheck(t *testing.T) {
	tmp, destination, _ := newLinksTestDirs(t)
	archivePath := filepath.Join(tmp, "evil.tar")
	writeTarFile(t, archivePath, []tarEntry{
		{name: "../escaped.txt", typeflag: tar.TypeReg, body: []byte("evil")},
		{name: "../escaped_link", typeflag: tar.TypeSymlink, linkname: "anything"},
	})

	tarArchiver := archiver.NewTar()
	tarArchiver.AllowLinksOutsideDestination = true
	if err := tarArchiver.Unarchive(archivePath, destination); err != nil {
		t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
	}

	requireNotExist(t, filepath.Join(tmp, "escaped.txt"))
	requireNotExist(t, filepath.Join(tmp, "escaped_link"))
}

// The compressed tar formats embed *Tar, so they get the field too.
func TestTarGz_Unarchive_AllowLinksOutsideDestination(t *testing.T) {
	tmp, destination, outsideFile := newLinksTestDirs(t)
	tarPath := filepath.Join(tmp, "links.tar")
	writeTarFile(t, tarPath, []tarEntry{
		{name: "abs_link", typeflag: tar.TypeSymlink, linkname: outsideFile},
	})
	archivePath := tarPath + ".gz"
	gzipFile(t, tarPath, archivePath)

	tarGz := archiver.NewTarGz()
	tarGz.AllowLinksOutsideDestination = true
	if err := tarGz.Unarchive(archivePath, destination); err != nil {
		t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
	}

	requireSymlink(t, filepath.Join(destination, "abs_link"), outsideFile)
}

func TestZip_Unarchive_AllowLinksOutsideDestination(t *testing.T) {
	for _, allow := range []bool{false, true} {
		tmp, destination, outsideFile := newLinksTestDirs(t)
		archivePath := filepath.Join(tmp, "links.zip")
		writeZipWithSymlinks(t, archivePath, map[string]string{
			"abs_link": outsideFile,
			"rel_link": "../outside.txt",
		})

		zipArchiver := archiver.NewZip()
		zipArchiver.AllowLinksOutsideDestination = allow
		if err := zipArchiver.Unarchive(archivePath, destination); err != nil {
			t.Fatalf("allow=%v: unarchiving '%s' to '%s': %v", allow, archivePath, destination, err)
		}

		if allow {
			requireSymlink(t, filepath.Join(destination, "abs_link"), outsideFile)
			requireSymlink(t, filepath.Join(destination, "rel_link"), "../outside.txt")
		} else {
			requireNotExist(t, filepath.Join(destination, "abs_link"))
			requireNotExist(t, filepath.Join(destination, "rel_link"))
		}
	}
}

func writeZipWithSymlinks(t *testing.T, dest string, links map[string]string) {
	t.Helper()
	f, err := os.Create(dest)
	if err != nil {
		t.Fatalf("creating zip file '%s': %v", dest, err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	defer zw.Close()
	for name, target := range links {
		header := &zip.FileHeader{Name: name, Method: zip.Store}
		header.SetMode(os.ModeSymlink | 0777)
		w, err := zw.CreateHeader(header)
		if err != nil {
			t.Fatalf("writing zip header for '%s': %v", name, err)
		}
		if _, err = w.Write([]byte(target)); err != nil {
			t.Fatalf("writing zip body for '%s': %v", name, err)
		}
	}
}

func gzipFile(t *testing.T, source, dest string) {
	t.Helper()
	in, err := os.Open(source)
	if err != nil {
		t.Fatalf("opening '%s': %v", source, err)
	}
	defer in.Close()
	out, err := os.Create(dest)
	if err != nil {
		t.Fatalf("creating '%s': %v", dest, err)
	}
	defer out.Close()
	gw := gzip.NewWriter(out)
	if _, err = io.Copy(gw, in); err != nil {
		t.Fatalf("compressing '%s': %v", source, err)
	}
	if err = gw.Close(); err != nil {
		t.Fatalf("closing gzip writer: %v", err)
	}
}

func requireFileContent(t *testing.T, p, expected string) {
	t.Helper()
	content, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("reading '%s': %v", p, err)
	}
	if string(content) != expected {
		t.Fatalf("expected '%s' to contain '%s', got '%s'", p, expected, content)
	}
}

// With AllowLinksOutsideDestination, a link may point outside the destination, but nothing may be written through it.
func TestTar_Unarchive_AllowLinksOutsideDestinationBlocksWritesThroughLinks(t *testing.T) {
	tmp, destination, outsideFile := newLinksTestDirs(t)
	outsideDir := filepath.Join(tmp, "outside_dir")
	if err := os.Mkdir(outsideDir, 0755); err != nil {
		t.Fatalf("creating outside dir: %v", err)
	}
	archivePath := filepath.Join(tmp, "write_through.tar")
	writeTarFile(t, archivePath, []tarEntry{
		{name: "dir_link", typeflag: tar.TypeSymlink, linkname: outsideDir},
		{name: "dir_link/.bashrc", typeflag: tar.TypeReg, body: []byte("evil")},
		{name: "dir_link/sub/", typeflag: tar.TypeDir},
		{name: "file_link", typeflag: tar.TypeSymlink, linkname: outsideFile},
		{name: "file_link", typeflag: tar.TypeReg, body: []byte("evil")},
		{name: "hard_link", typeflag: tar.TypeLink, linkname: "../outside.txt"},
		{name: "hard_link", typeflag: tar.TypeReg, body: []byte("evil")},
	})

	tarArchiver := archiver.NewTar()
	tarArchiver.AllowLinksOutsideDestination = true
	tarArchiver.OverwriteExisting = true
	if err := tarArchiver.Unarchive(archivePath, destination); err != nil {
		t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
	}

	requireSymlink(t, filepath.Join(destination, "dir_link"), outsideDir)
	requireNotExist(t, filepath.Join(outsideDir, ".bashrc"))
	requireNotExist(t, filepath.Join(outsideDir, "sub"))
	// A later entry with the same name replaces the link instead of writing through it.
	requireFileContent(t, outsideFile, "outside")
	requireFileContent(t, filepath.Join(destination, "file_link"), "evil")
	requireFileContent(t, filepath.Join(destination, "hard_link"), "evil")
}

// Links that point inside the destination look safe by name alone. 'a' -> '.' then 'a/x' -> '..' makes 'x'
// point at the destination's parent, so neither the link nor a write through it is allowed by default.
func TestTar_Unarchive_ChainedLinksBlockedByDefault(t *testing.T) {
	tmp, destination, _ := newLinksTestDirs(t)
	archivePath := filepath.Join(tmp, "chained.tar")
	writeTarFile(t, archivePath, []tarEntry{
		{name: "a", typeflag: tar.TypeSymlink, linkname: "."},
		{name: "a/x", typeflag: tar.TypeSymlink, linkname: ".."},
		{name: "a/x/evil.txt", typeflag: tar.TypeReg, body: []byte("evil")},
	})

	if err := archiver.NewTar().Unarchive(archivePath, destination); err != nil {
		t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
	}

	requireSymlink(t, filepath.Join(destination, "a"), ".")
	// The 'x' link is rejected, so 'a/x/evil.txt' is written to a real 'x' directory inside the destination.
	if fi, err := os.Lstat(filepath.Join(destination, "x")); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("expected 'x' to be a real directory, got err=%v", err)
	}
	requireFileContent(t, filepath.Join(destination, "x", "evil.txt"), "evil")
	requireNotExist(t, filepath.Join(tmp, "evil.txt"))
}

// Links inside the destination keep working, including writing through them.
func TestTar_Unarchive_WritesThroughLinksInsideDestination(t *testing.T) {
	tmp, destination, _ := newLinksTestDirs(t)
	archivePath := filepath.Join(tmp, "inside.tar")
	writeTarFile(t, archivePath, []tarEntry{
		{name: "real/keep.txt", typeflag: tar.TypeReg, body: []byte("keep")},
		{name: "link", typeflag: tar.TypeSymlink, linkname: "real"},
		{name: "link/file.txt", typeflag: tar.TypeReg, body: []byte("ok")},
	})

	if err := archiver.NewTar().Unarchive(archivePath, destination); err != nil {
		t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
	}

	requireFileContent(t, filepath.Join(destination, "real", "file.txt"), "ok")
}

func TestZip_Unarchive_AllowLinksOutsideDestinationBlocksWritesThroughLinks(t *testing.T) {
	tmp, destination, _ := newLinksTestDirs(t)
	outsideDir := filepath.Join(tmp, "outside_dir")
	if err := os.Mkdir(outsideDir, 0755); err != nil {
		t.Fatalf("creating outside dir: %v", err)
	}
	archivePath := filepath.Join(tmp, "write_through.zip")
	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("creating zip file: %v", err)
	}
	zw := zip.NewWriter(f)
	linkHeader := &zip.FileHeader{Name: "dir_link", Method: zip.Store}
	linkHeader.SetMode(os.ModeSymlink | 0777)
	w, err := zw.CreateHeader(linkHeader)
	if err == nil {
		_, err = w.Write([]byte(outsideDir))
	}
	if err == nil {
		w, err = zw.Create("dir_link/.bashrc")
	}
	if err == nil {
		_, err = w.Write([]byte("evil"))
	}
	if err == nil {
		_, err = zw.Create("dir_link/sub/")
	}
	if err != nil {
		t.Fatalf("writing zip: %v", err)
	}
	if err = zw.Close(); err != nil {
		t.Fatalf("closing zip writer: %v", err)
	}
	if err = f.Close(); err != nil {
		t.Fatalf("closing zip file: %v", err)
	}

	zipArchiver := archiver.NewZip()
	zipArchiver.AllowLinksOutsideDestination = true
	if err = zipArchiver.Unarchive(archivePath, destination); err != nil {
		t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
	}

	requireSymlink(t, filepath.Join(destination, "dir_link"), outsideDir)
	requireNotExist(t, filepath.Join(outsideDir, ".bashrc"))
	requireNotExist(t, filepath.Join(outsideDir, "sub"))
}

func skipOnWindows(t *testing.T, reason string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Skipping on Windows: " + reason)
	}
}

func requirePerm(t *testing.T, p string, expected os.FileMode) {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatalf("stat '%s': %v", p, err)
	}
	if fi.Mode().Perm() != expected {
		t.Fatalf("expected '%s' to have mode %o, got %o", p, expected, fi.Mode().Perm())
	}
}

func requireNotSymlink(t *testing.T, p string) {
	t.Helper()
	if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		target, _ := os.Readlink(p)
		t.Fatalf("expected '%s' not to be a symlink, it points to '%s'", p, target)
	}
}

// A directory entry whose path is later replaced by a link must not get its mode restored through that link.
func TestTar_Unarchive_AllowLinksOutsideDestinationNoChmodThroughLinks(t *testing.T) {
	skipOnWindows(t, "directory modes are not Unix permissions")
	tmp, destination, _ := newLinksTestDirs(t)
	outsideDir := filepath.Join(tmp, "outside_dir")
	if err := os.Mkdir(outsideDir, 0755); err != nil {
		t.Fatalf("creating outside dir: %v", err)
	}
	archivePath := filepath.Join(tmp, "chmod.tar")
	writeTarFile(t, archivePath, []tarEntry{
		{name: "d/", typeflag: tar.TypeDir, mode: 0700},
		{name: "d", typeflag: tar.TypeSymlink, linkname: outsideDir},
		// A symlink whose mode has the directory bit set.
		{name: "s", typeflag: tar.TypeSymlink, linkname: outsideDir, mode: 040700},
	})

	tarArchiver := archiver.NewTar()
	tarArchiver.AllowLinksOutsideDestination = true
	tarArchiver.OverwriteExisting = true
	if err := tarArchiver.Unarchive(archivePath, destination); err != nil {
		t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
	}

	requireSymlink(t, filepath.Join(destination, "d"), outsideDir)
	requireSymlink(t, filepath.Join(destination, "s"), outsideDir)
	requirePerm(t, outsideDir, 0755)
}

// Chained links whose target only leaves the destination once the earlier links are followed are blocked by default.
func TestTar_Unarchive_ChainedLinkTargetsBlockedByDefault(t *testing.T) {
	testCases := []struct {
		name    string
		entries []tarEntry
		link    string
	}{
		{
			// 'a/newdir' doesn't exist yet: it is created in the real directory of 'a', the destination itself.
			name: "link under a new directory in a linked directory",
			entries: []tarEntry{
				{name: "a", typeflag: tar.TypeSymlink, linkname: "."},
				{name: "a/newdir/x", typeflag: tar.TypeSymlink, linkname: "../.."},
			},
			link: "newdir/x",
		},
		{
			// 'x/..' looks like the destination, but 'x' is the destination, so 'x/..' is its parent.
			name: "parent of a linked directory in the target",
			entries: []tarEntry{
				{name: "x", typeflag: tar.TypeSymlink, linkname: "."},
				{name: "e", typeflag: tar.TypeSymlink, linkname: "x/.."},
			},
			link: "e",
		},
		{
			// 'y' doesn't exist when 'e' is created, so 'y/..' can't be checked: a later entry could make 'y' a link.
			name: "parent of a missing directory in the target",
			entries: []tarEntry{
				{name: "e", typeflag: tar.TypeSymlink, linkname: "y/.."},
				{name: "y", typeflag: tar.TypeSymlink, linkname: "."},
			},
			link: "e",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			tmp, destination, _ := newLinksTestDirs(t)
			archivePath := filepath.Join(tmp, "chained.tar")
			writeTarFile(t, archivePath, testCase.entries)

			if err := archiver.NewTar().Unarchive(archivePath, destination); err != nil {
				t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
			}
			requireNotExist(t, filepath.Join(destination, testCase.link))
		})
	}
}

// A directory entry extracted before a chained link replaces it must not get its mode restored through that link.
func TestTar_Unarchive_NoChmodThroughChainedLinks(t *testing.T) {
	skipOnWindows(t, "directory modes are not Unix permissions")
	tmp, destination, _ := newLinksTestDirs(t)
	if err := os.Chmod(tmp, 0755); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	archivePath := filepath.Join(tmp, "chained_chmod.tar")
	// 'e' is a directory first, then a link that resolves to the destination's parent through 'x'.
	writeTarFile(t, archivePath, []tarEntry{
		{name: "e/", typeflag: tar.TypeDir, mode: 0700},
		{name: "x", typeflag: tar.TypeSymlink, linkname: "."},
		{name: "e", typeflag: tar.TypeSymlink, linkname: "x/.."},
	})

	tarArchiver := archiver.NewTar()
	tarArchiver.OverwriteExisting = true
	if err := tarArchiver.Unarchive(archivePath, destination); err != nil {
		t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
	}

	requireNotSymlink(t, filepath.Join(destination, "e"))
	requirePerm(t, tmp, 0755)
}

// Relative links in new directories, and links through existing links that stay inside, keep working by default.
func TestTar_Unarchive_RelativeLinksInsideDestination(t *testing.T) {
	tmp, destination, _ := newLinksTestDirs(t)
	archivePath := filepath.Join(tmp, "relative.tar")
	writeTarFile(t, archivePath, []tarEntry{
		{name: "a/b/up", typeflag: tar.TypeSymlink, linkname: "../../top.txt"},
		{name: "top.txt", typeflag: tar.TypeReg, body: []byte("top")},
		{name: "real/", typeflag: tar.TypeDir, mode: 0755},
		{name: "link", typeflag: tar.TypeSymlink, linkname: "real"},
		{name: "via", typeflag: tar.TypeSymlink, linkname: "link/../top.txt"},
	})

	if err := archiver.NewTar().Unarchive(archivePath, destination); err != nil {
		t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
	}

	requireSymlink(t, filepath.Join(destination, "a", "b", "up"), "../../top.txt")
	requireFileContent(t, filepath.Join(destination, "a", "b", "up"), "top")
	requireSymlink(t, filepath.Join(destination, "via"), "link/../top.txt")
	requireFileContent(t, filepath.Join(destination, "via"), "top")
}

// A link whose target goes through a link loop is not created, and the extraction doesn't hang.
func TestTar_Unarchive_LinkThroughLoopBlockedByDefault(t *testing.T) {
	tmp, destination, _ := newLinksTestDirs(t)
	archivePath := filepath.Join(tmp, "loop.tar")
	writeTarFile(t, archivePath, []tarEntry{
		{name: "a", typeflag: tar.TypeSymlink, linkname: "b"},
		{name: "b", typeflag: tar.TypeSymlink, linkname: "a"},
		{name: "c", typeflag: tar.TypeSymlink, linkname: "a/x"},
	})

	if err := archiver.NewTar().Unarchive(archivePath, destination); err != nil {
		t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
	}
	requireNotExist(t, filepath.Join(destination, "c"))
}

// A link whose target goes through a chain of links is created up to 40 links, the Linux limit.
func TestTar_Unarchive_LinkChainLimit(t *testing.T) {
	testCases := []struct {
		chain   int
		created bool
	}{
		{chain: 40, created: true},
		{chain: 41, created: false},
	}
	for _, testCase := range testCases {
		t.Run(fmt.Sprintf("%d links", testCase.chain), func(t *testing.T) {
			tmp, destination, _ := newLinksTestDirs(t)
			archivePath := filepath.Join(tmp, "chain.tar")
			// l1 -> d, l2 -> l1, ..., lN -> l(N-1), and c -> lN/f follows N links.
			entries := []tarEntry{
				{name: "d", typeflag: tar.TypeDir, mode: 0755},
				{name: "d/f", typeflag: tar.TypeReg, body: []byte("f")},
				{name: "l1", typeflag: tar.TypeSymlink, linkname: "d"},
			}
			for i := 2; i <= testCase.chain; i++ {
				entries = append(entries, tarEntry{name: fmt.Sprintf("l%d", i), typeflag: tar.TypeSymlink, linkname: fmt.Sprintf("l%d", i-1)})
			}
			entries = append(entries, tarEntry{name: "c", typeflag: tar.TypeSymlink, linkname: fmt.Sprintf("l%d/f", testCase.chain)})
			writeTarFile(t, archivePath, entries)

			if err := archiver.NewTar().Unarchive(archivePath, destination); err != nil {
				t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
			}
			if testCase.created {
				// Only the link is checked: macOS follows at most 32 links when opening it.
				requireSymlink(t, filepath.Join(destination, "c"), fmt.Sprintf("l%d/f", testCase.chain))
			} else {
				requireNotExist(t, filepath.Join(destination, "c"))
			}
		})
	}
}

// By default, '..' in a link target after a path that doesn't exist yet is rejected, since a later entry could
// create that path as a link and change where '..' leads. The same target is accepted once the path exists.
// The entry is skipped and the extraction goes on.
func TestTar_Unarchive_ParentOfMissingPathInLinkTarget(t *testing.T) {
	testCases := []struct {
		name    string
		entries []tarEntry
		created bool
	}{
		{
			name: "missing path",
			entries: []tarEntry{
				{name: "top.txt", typeflag: tar.TypeReg, body: []byte("top")},
				{name: "l", typeflag: tar.TypeSymlink, linkname: "x/../top.txt"},
				{name: "after.txt", typeflag: tar.TypeReg, body: []byte("after")},
			},
		},
		{
			name: "existing path",
			entries: []tarEntry{
				{name: "top.txt", typeflag: tar.TypeReg, body: []byte("top")},
				{name: "x", typeflag: tar.TypeDir, mode: 0755},
				{name: "l", typeflag: tar.TypeSymlink, linkname: "x/../top.txt"},
				{name: "after.txt", typeflag: tar.TypeReg, body: []byte("after")},
			},
			created: true,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			tmp, destination, _ := newLinksTestDirs(t)
			archivePath := filepath.Join(tmp, "parent.tar")
			writeTarFile(t, archivePath, testCase.entries)

			if err := archiver.NewTar().Unarchive(archivePath, destination); err != nil {
				t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
			}
			if testCase.created {
				requireSymlink(t, filepath.Join(destination, "l"), "x/../top.txt")
				requireFileContent(t, filepath.Join(destination, "l"), "top")
			} else {
				requireNotExist(t, filepath.Join(destination, "l"))
			}
			requireFileContent(t, filepath.Join(destination, "after.txt"), "after")
		})
	}
}

// A link target is checked when the link is created, but a later entry can replace a directory or a link on its
// way. The links that end up pointing outside the destination are removed at the end of the extraction.
func TestTar_Unarchive_LinkRepointedByLaterEntryRemoved(t *testing.T) {
	testCases := []struct {
		name    string
		entries []tarEntry
	}{
		{
			name: "directory replaced by a link",
			entries: []tarEntry{
				{name: "d", typeflag: tar.TypeDir, mode: 0755},
				{name: "e", typeflag: tar.TypeSymlink, linkname: "d/.."},
				{name: "d", typeflag: tar.TypeSymlink, linkname: "."},
			},
		},
		{
			name: "link replaced by another link",
			entries: []tarEntry{
				{name: "sub", typeflag: tar.TypeDir, mode: 0755},
				{name: "d", typeflag: tar.TypeSymlink, linkname: "sub"},
				{name: "e", typeflag: tar.TypeSymlink, linkname: "d/.."},
				{name: "d", typeflag: tar.TypeSymlink, linkname: "."},
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			tmp, destination, _ := newLinksTestDirs(t)
			archivePath := filepath.Join(tmp, "repoint.tar")
			entries := append(testCase.entries, tarEntry{name: "kept", typeflag: tar.TypeSymlink, linkname: "d"})
			writeTarFile(t, archivePath, entries)

			tarArchiver := archiver.NewTar()
			tarArchiver.OverwriteExisting = true
			if err := tarArchiver.Unarchive(archivePath, destination); err != nil {
				t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
			}
			requireSymlink(t, filepath.Join(destination, "d"), ".")
			requireNotExist(t, filepath.Join(destination, "e"))
			// A link that still resolves inside the destination is kept.
			requireSymlink(t, filepath.Join(destination, "kept"), "d")
		})
	}
}

// The links are re-checked even when extraction stops early on an error: 'e' -> 'd/..' must not stay once 'd' -> '.'
// replaced the directory.
func TestTar_Unarchive_LinkRepointedByLaterEntryRemovedOnError(t *testing.T) {
	tmp, destination, _ := newLinksTestDirs(t)
	archivePath := filepath.Join(tmp, "repoint-error.tar")
	writeTarFile(t, archivePath, []tarEntry{
		{name: "d", typeflag: tar.TypeDir, mode: 0755},
		{name: "e", typeflag: tar.TypeSymlink, linkname: "d/.."},
		{name: "d", typeflag: tar.TypeSymlink, linkname: "."},
		{name: "bad", typeflag: 'Z'},
	})

	tarArchiver := archiver.NewTar()
	tarArchiver.OverwriteExisting = true
	err := tarArchiver.Unarchive(archivePath, destination)
	if err == nil || !strings.Contains(err.Error(), "unknown type flag") {
		t.Fatalf("expected an 'unknown type flag' error, got: %v", err)
	}
	requireSymlink(t, filepath.Join(destination, "d"), ".")
	requireNotExist(t, filepath.Join(destination, "e"))
}

func TestZip_Unarchive_LinkRepointedByLaterEntryRemovedOnError(t *testing.T) {
	tmp, destination, _ := newLinksTestDirs(t)
	archivePath := filepath.Join(tmp, "repoint-error.zip")
	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("creating zip file '%s': %v", archivePath, err)
	}
	zw := zip.NewWriter(f)
	addEntry := func(header *zip.FileHeader, body string) {
		// CreateRaw doesn't compress, so an entry can have a compression method that the reader doesn't support.
		header.CompressedSize64 = uint64(len(body))
		header.UncompressedSize64 = uint64(len(body))
		w, err := zw.CreateRaw(header)
		if err != nil {
			t.Fatalf("writing zip header for '%s': %v", header.Name, err)
		}
		if _, err = w.Write([]byte(body)); err != nil {
			t.Fatalf("writing zip body for '%s': %v", header.Name, err)
		}
	}
	dirHeader := &zip.FileHeader{Name: "d/", Method: zip.Store}
	dirHeader.SetMode(os.ModeDir | 0755)
	addEntry(dirHeader, "")
	for _, link := range []struct{ name, target string }{{"e", "d/.."}, {"d", "."}} {
		header := &zip.FileHeader{Name: link.name, Method: zip.Store}
		header.SetMode(os.ModeSymlink | 0777)
		addEntry(header, link.target)
	}
	// An unknown compression method fails the extraction.
	addEntry(&zip.FileHeader{Name: "bad", Method: 99}, "x")
	if err = zw.Close(); err != nil {
		t.Fatalf("closing zip writer: %v", err)
	}
	if err = f.Close(); err != nil {
		t.Fatalf("closing zip file: %v", err)
	}

	zipArchiver := archiver.NewZip()
	zipArchiver.OverwriteExisting = true
	if err = zipArchiver.Unarchive(archivePath, destination); err == nil {
		t.Fatal("expected an error for the entry with an unknown compression method")
	}
	requireSymlink(t, filepath.Join(destination, "d"), ".")
	requireNotExist(t, filepath.Join(destination, "e"))
}

// The entry name is checked again after StripComponents: 'a/../x.txt' is inside the destination, but '../x.txt'
// isn't once 'a/' is stripped.
func TestTar_Unarchive_StripComponentsKeepsEntryPathCheck(t *testing.T) {
	tmp, destination, _ := newLinksTestDirs(t)
	archivePath := filepath.Join(tmp, "strip.tar")
	writeTarFile(t, archivePath, []tarEntry{
		{name: "a/../x.txt", typeflag: tar.TypeReg, body: []byte("evil")},
		{name: "a/ok.txt", typeflag: tar.TypeReg, body: []byte("ok")},
	})

	tarArchiver := archiver.NewTar()
	tarArchiver.StripComponents = 1
	if err := tarArchiver.Unarchive(archivePath, destination); err != nil {
		t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
	}
	requireNotExist(t, filepath.Join(tmp, "x.txt"))
	requireFileContent(t, filepath.Join(destination, "ok.txt"), "ok")
}

func TestZip_Unarchive_StripComponentsKeepsEntryPathCheck(t *testing.T) {
	tmp, destination, _ := newLinksTestDirs(t)
	archivePath := filepath.Join(tmp, "strip.zip")
	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("creating zip file '%s': %v", archivePath, err)
	}
	zw := zip.NewWriter(f)
	for name, body := range map[string]string{"a/../x.txt": "evil", "a/ok.txt": "ok"} {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatalf("writing zip header for '%s': %v", name, err)
		}
		if _, err = w.Write([]byte(body)); err != nil {
			t.Fatalf("writing zip body for '%s': %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("closing zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("closing zip file: %v", err)
	}

	zipArchiver := archiver.NewZip()
	zipArchiver.StripComponents = 1
	if err := zipArchiver.Unarchive(archivePath, destination); err != nil {
		t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
	}
	requireNotExist(t, filepath.Join(tmp, "x.txt"))
	requireFileContent(t, filepath.Join(destination, "ok.txt"), "ok")
}

// On Linux, a hard link to a symlink is a copy of that symlink, resolved from the hard link's directory. It is
// checked as a symlink at the hard link's path, on every OS.
func TestTar_Unarchive_HardLinkToSymlink(t *testing.T) {
	testCases := []struct {
		name    string
		entries []tarEntry
		created bool
	}{
		{
			name: "copy points outside",
			entries: []tarEntry{
				{name: "f", typeflag: tar.TypeReg, body: []byte("f")},
				{name: "d", typeflag: tar.TypeDir, mode: 0755},
				{name: "d/s", typeflag: tar.TypeSymlink, linkname: "../f"},
				{name: "h", typeflag: tar.TypeLink, linkname: "d/s"},
			},
		},
		{
			name: "copy points inside",
			entries: []tarEntry{
				{name: "f", typeflag: tar.TypeReg, body: []byte("f")},
				{name: "s", typeflag: tar.TypeSymlink, linkname: "f"},
				{name: "h", typeflag: tar.TypeLink, linkname: "s"},
			},
			created: true,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			tmp, destination, _ := newLinksTestDirs(t)
			archivePath := filepath.Join(tmp, "hardlink.tar")
			writeTarFile(t, archivePath, testCase.entries)

			if err := archiver.NewTar().Unarchive(archivePath, destination); err != nil {
				t.Fatalf("unarchiving '%s' to '%s': %v", archivePath, destination, err)
			}
			if testCase.created {
				requireFileContent(t, filepath.Join(destination, "h"), "f")
			} else {
				requireNotExist(t, filepath.Join(destination, "h"))
			}
		})
	}
}

// With OverwriteExisting false, an existing dangling symlink is an existing entry: it isn't replaced, and nothing
// is written at its target.
func TestTar_Unarchive_DanglingSymlinkNotOverwritten(t *testing.T) {
	tmp, destination, _ := newLinksTestDirs(t)
	archivePath := filepath.Join(tmp, "dangling.tar")
	writeTarFile(t, archivePath, []tarEntry{
		{name: "l", typeflag: tar.TypeSymlink, linkname: "missing"},
		{name: "l", typeflag: tar.TypeReg, body: []byte("evil")},
	})

	err := archiver.NewTar().Unarchive(archivePath, destination)
	if err == nil || !strings.Contains(err.Error(), "file already exists") {
		t.Fatalf("expected a 'file already exists' error, got: %v", err)
	}
	requireSymlink(t, filepath.Join(destination, "l"), "missing")
	requireNotExist(t, filepath.Join(destination, "missing"))
}
