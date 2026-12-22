// Package archiver facilitates convenient, cross-platform, high-level archival
// and compression operations for a variety of formats and compression algorithms.
//
// This package and its dependencies are written in pure Go (not cgo) and
// have no external dependencies, so they should run on all major platforms.
// (It also comes with a command for CLI use in the cmd/arc folder.)
//
// Each supported format or algorithm has a unique type definition that
// implements the interfaces corresponding to the tasks they perform. For
// example, the Tar type implements Reader, Writer, Archiver, Unarchiver,
// Walker, and several other interfaces.
//
// The most common functions are implemented at the package level for
// convenience: Archive, Unarchive, Walk, Extract, CompressFile, and
// DecompressFile. With these, the format type is chosen implicitly,
// and a sane default configuration is used.
//
// To customize a format's configuration, create an instance of its struct
// with its fields set to the desired values. You can also use and customize
// the handy Default* (replace the wildcard with the format's type name)
// for a quick, one-off instance of the format's type.
//
// To obtain a new instance of a format's struct with the default config, use
// the provided New*() functions. This is not required, however. An empty
// struct of any type, for example &Zip{} is perfectly valid, so you may
// create the structs manually, too. The examples on this page show how
// either may be done.
//
// See the examples in this package for an idea of how to wield this package
// for common tasks. Most of the examples which are specific to a certain
// format type, for example Zip, can be applied to other types that implement
// the same interfaces. For example, using Zip is very similar to using Tar
// or TarGz (etc), and using Gz is very similar to using Sz or Xz (etc).
//
// When creating archives or compressing files using a specific instance of
// the format's type, the name of the output file MUST match that of the
// format, to prevent confusion later on. If you absolutely need a different
// file extension, you may rename the file afterward.
//
// Values in this package are NOT safe for concurrent use. There is no
// performance benefit of reusing them, and since they may contain important
// state (especially while walking, reading, or writing), it is NOT
// recommended to reuse values from this package or change their configuration
// after they are in use.
package archiver

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// Archiver is a type that can create an archive file
// from a list of source file names.
type Archiver interface {
	ExtensionChecker

	// Archive adds all the files or folders in sources
	// to an archive to be created at destination. Files
	// are added to the root of the archive, and directories
	// are walked and recursively added, preserving folder
	// structure.
	Archive(sources []string, destination string) error
}

// ExtensionChecker validates file extensions
type ExtensionChecker interface {
	CheckExt(name string) error
}

// FilenameChecker validates filenames to prevent path traversal attacks
type FilenameChecker interface {
	CheckPath(to, filename string) error
}

// Unarchiver is a type that can extract archive files
// into a folder.
type Unarchiver interface {
	Unarchive(source, destination string) error
}

// Writer can write discrete byte streams of files to
// an output stream.
type Writer interface {
	Create(out io.Writer) error
	Write(f File) error
	Close() error
}

// Reader can read discrete byte streams of files from
// an input stream.
type Reader interface {
	Open(in io.Reader, size int64) error
	Read() (File, error)
	Close() error
}

// Extractor can extract a specific file from a source
// archive to a specific destination folder on disk.
type Extractor interface {
	Extract(source, target, destination string) error
}

// File provides methods for accessing information about
// or contents of a file within an archive.
type File struct {
	os.FileInfo

	// The original header info; depends on
	// type of archive -- could be nil, too.
	Header interface{}

	// Allow the file contents to be read (and closed)
	io.ReadCloser
}

// FileInfo is an os.FileInfo but optionally with
// a custom name, useful if dealing with files that
// are not actual files on disk, or which have a
// different name in an archive than on disk.
type FileInfo struct {
	os.FileInfo
	CustomName string
	// Stores path to the source.
	// Used when reading a symlink.
	SourcePath string
}

// Name returns fi.CustomName if not empty;
// otherwise it returns fi.FileInfo.Name().
func (fi FileInfo) Name() string {
	if fi.CustomName != "" {
		return fi.CustomName
	}
	return fi.FileInfo.Name()
}

// ReadFakeCloser is an io.Reader that has
// a no-op close method to satisfy the
// io.ReadCloser interface.
type ReadFakeCloser struct {
	io.Reader
}

// Close implements io.Closer.
func (rfc ReadFakeCloser) Close() error { return nil }

// Walker can walk an archive file and return information
// about each item in the archive.
type Walker interface {
	Walk(archive string, walkFn WalkFunc) error
}

// WalkFunc is called at each item visited by Walk.
// If an error is returned, the walk may continue
// if the Walker is configured to continue on error.
// The sole exception is the error value ErrStopWalk,
// which stops the walk without an actual error.
type WalkFunc func(f File) error

// ErrStopWalk signals Walk to break without error.
var ErrStopWalk = fmt.Errorf("walk stopped")

// ErrFormatNotRecognized is an error that will be
// returned if the file is not a valid archive format.
var ErrFormatNotRecognized = fmt.Errorf("format not recognized")

// Compressor compresses to out what it reads from in.
// It also ensures a compatible or matching file extension.
type Compressor interface {
	ExtensionChecker
	Compress(in io.Reader, out io.Writer) error
}

// Decompressor decompresses to out what it reads from in.
type Decompressor interface {
	Decompress(in io.Reader, out io.Writer) error
}

// Matcher is a type that can return whether the given
// file appears to match the implementation's format.
// Implementations should return the file's read position
// to where it was when the method was called.
type Matcher interface {
	Match(io.ReadSeeker) (bool, error)
}

// Archive creates an archive of the source files to a new file at destination.
// The archive format is chosen implicitly by file extension.
func Archive(sources []string, destination string) error {
	aIface, err := ByExtension(destination)
	if err != nil {
		return err
	}
	a, ok := aIface.(Archiver)
	if !ok {
		return fmt.Errorf("format specified by destination filename is not an archive format: %s (%T)", destination, aIface)
	}
	return a.Archive(sources, destination)
}

// Unarchive unarchives the given archive file into the destination folder.
// The archive format is selected implicitly.
func Unarchive(source, destination string) error {
	uaIface, err := ByExtension(source)
	if err != nil {
		return err
	}
	u, ok := uaIface.(Unarchiver)
	if !ok {
		return fmt.Errorf("format specified by source filename is not an archive format: %s (%T)", source, uaIface)
	}
	return u.Unarchive(source, destination)
}

// Walk calls walkFn for each file within the given archive file.
// The archive format is chosen implicitly.
func Walk(archive string, walkFn WalkFunc) error {
	wIface, err := ByExtension(archive)
	if err != nil {
		return err
	}
	w, ok := wIface.(Walker)
	if !ok {
		return fmt.Errorf("format specified by archive filename is not a walker format: %s (%T)", archive, wIface)
	}
	return w.Walk(archive, walkFn)
}

// Extract extracts a single file from the given source archive. If the target
// is a directory, the entire folder will be extracted into destination. The
// archive format is chosen implicitly.
func Extract(source, target, destination string) error {
	eIface, err := ByExtension(source)
	if err != nil {
		return err
	}
	e, ok := eIface.(Extractor)
	if !ok {
		return fmt.Errorf("format specified by source filename is not an extractor format: %s (%T)", source, eIface)
	}
	return e.Extract(source, target, destination)
}

// CompressFile is a convenience function to simply compress a file.
// The compression algorithm is selected implicitly based on the
// destination's extension.
func CompressFile(source, destination string) error {
	cIface, err := ByExtension(destination)
	if err != nil {
		return err
	}
	c, ok := cIface.(Compressor)
	if !ok {
		return fmt.Errorf("format specified by destination filename is not a recognized compression algorithm: %s", destination)
	}
	return FileCompressor{Compressor: c}.CompressFile(source, destination)
}

// DecompressFile is a convenience function to simply decompress a file.
// The decompression algorithm is selected implicitly based on the
// source's extension.
func DecompressFile(source, destination string) error {
	cIface, err := ByExtension(source)
	if err != nil {
		return err
	}
	c, ok := cIface.(Decompressor)
	if !ok {
		return fmt.Errorf("format specified by source filename is not a recognized compression algorithm: %s", source)
	}
	return FileCompressor{Decompressor: c}.DecompressFile(source, destination)
}

func fileExists(name string) bool {
	_, err := os.Stat(name)
	return !os.IsNotExist(err)
}

// entryExists is like fileExists, but doesn't follow a link at name: a dangling
// link is an existing entry too.
func entryExists(name string) bool {
	_, err := os.Lstat(name)
	return !os.IsNotExist(err)
}

func mkdir(dirPath string, dirMode os.FileMode) error {
	err := os.MkdirAll(dirPath, dirMode)
	if err != nil {
		return fmt.Errorf("%s: making directory: %v", dirPath, err)
	}
	return nil
}

// Restore the original directories mode after the Unarchive operation.
// os.Chmod follows links, so a directory that a later entry replaced with a
// link, or that is now reached through a link leaving root, is skipped.
func restoreDirMode(root string, dirModeKeeper map[string]os.FileMode) error {
	for dirname, mode := range dirModeKeeper {
		fi, err := os.Lstat(dirname)
		if err != nil || !fi.IsDir() {
			continue
		}
		if checkNoLinkInPathEscapes(root, dirname) != nil {
			continue
		}
		if err := os.Chmod(dirname, mode); err != nil {
			return err
		}
	}
	return nil
}

func addDirAndModeToKeeper(dirModeKeeper map[string]os.FileMode, destination string, f File) {
	// A symlink header may also have the directory bit set. It is not a directory.
	if f.IsDir() && f.Mode()&os.ModeSymlink == 0 {
		// Keep the Octal representation
		dirModeKeeper[destination] = f.Mode().Perm()
	}
}

func writeNewFile(fpath string, in io.Reader, fm os.FileMode) error {
	err := os.MkdirAll(filepath.Dir(fpath), 0755)
	if err != nil {
		return fmt.Errorf("%s: making directory for file: %v", fpath, err)
	}

	// Replace an existing symlink or hard link instead of writing through it,
	// which could change a file outside of the extraction destination.
	if fi, err := os.Lstat(fpath); err == nil && !fi.IsDir() {
		if err = os.Remove(fpath); err != nil {
			return fmt.Errorf("%s: failed to unlink: %v", fpath, err)
		}
	}

	out, err := os.Create(fpath)
	if err != nil {
		return fmt.Errorf("%s: creating new file: %v", fpath, err)
	}
	defer out.Close()

	err = out.Chmod(fm)
	if err != nil && runtime.GOOS != "windows" {
		return fmt.Errorf("%s: changing file mode: %v", fpath, err)
	}

	_, err = io.Copy(out, in)
	if err != nil {
		return fmt.Errorf("%s: writing file: %v", fpath, err)
	}
	return nil
}

// checkLinkTarget ensures that resolvedTarget, the path a link at fpath would
// point to once resolved, does not escape root. This prevents malicious
// archives from using symlink/hardlink entries to point outside of the
// extraction destination (e.g. onto arbitrary files on the host).
func checkLinkTarget(root, resolvedTarget, name string) error {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("%s: getting absolute path of root: %v", root, err)
	}
	targetAbs, err := filepath.Abs(resolvedTarget)
	if err != nil {
		return fmt.Errorf("%s: getting absolute path of link target: %v", resolvedTarget, err)
	}
	if within(rootAbs, targetAbs) {
		return nil
	}
	// The target may be built from a real (symlink-free) path while root is not, e.g. /tmp on macOS.
	if rootReal, err := filepath.EvalSymlinks(rootAbs); err == nil && within(rootReal, targetAbs) {
		return nil
	}
	return &IllegalPathError{AbsolutePath: targetAbs, Filename: name}
}

// checkNoLinkInPathEscapes ensures that p, a path under root, does not leave
// root through a link that already exists in the destination: each existing
// component of p under root must resolve, following symlinks, to a path inside
// root. Without this, an archive could create 'link' pointing outside root and
// then write 'link/file' through it, since the entry name alone looks fine.
// It is checked even when AllowLinksOutsideDestination is set: links may point
// outside, but nothing is written through them.
func checkNoLinkInPathEscapes(root, p string) error {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("%s: getting absolute path of root: %v", root, err)
	}
	pAbs, err := filepath.Abs(p)
	if err != nil {
		return fmt.Errorf("%s: getting absolute path: %v", p, err)
	}
	if !within(rootAbs, pAbs) {
		return &IllegalPathError{AbsolutePath: pAbs, Filename: p}
	}
	rel, err := filepath.Rel(rootAbs, pAbs)
	if err != nil || rel == "." {
		return nil
	}
	// The root itself may be a symlink (e.g. /tmp on macOS), so compare real paths.
	rootReal, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		rootReal = rootAbs
	}
	current := rootAbs
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		fi, err := os.Lstat(current)
		if os.IsNotExist(err) {
			// The rest of the path does not exist yet and will be created as real directories.
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: checking path: %v", current, err)
		}
		if !isSymlink(fi) {
			continue
		}
		realPath, err := filepath.EvalSymlinks(current)
		if err != nil || !within(rootReal, realPath) {
			return &IllegalPathError{AbsolutePath: realPath, Filename: p, Err: err}
		}
	}
	return nil
}

// writeNewSymbolicLink creates a symlink at fpath pointing to target. root is
// the extraction destination that fpath resides in; if target (resolved
// relative to fpath's directory, per symlink semantics) would resolve outside
// of root, an *IllegalPathError is returned and no symlink is created, unless
// allowOutsideRoot is true.
func writeNewSymbolicLink(fpath string, target string, root string, allowOutsideRoot bool) error {
	if !allowOutsideRoot {
		if err := checkSymlinkTarget(fpath, target, root); err != nil {
			return err
		}
	}

	err := os.MkdirAll(filepath.Dir(fpath), 0755)
	if err != nil {
		return fmt.Errorf("%s: making directory for file: %v", fpath, err)
	}

	_, err = os.Lstat(fpath)
	if err == nil {
		err = os.Remove(fpath)
		if err != nil {
			return fmt.Errorf("%s: failed to unlink: %+v", fpath, err)
		}
	}

	err = os.Symlink(target, fpath)
	if err != nil {
		return fmt.Errorf("%s: making symbolic link for: %v", fpath, err)
	}
	return nil
}

// checkSymlinkTarget ensures that a symlink at fpath pointing to target
// resolves inside root. The target is resolved the way the OS will follow it,
// through the links that already exist: for example with 'a' -> '.', 'a/x' ->
// '..' points at root's parent, and with 'x' -> '.', 'e' -> 'x/..' too,
// although both look like root by name.
func checkSymlinkTarget(fpath, target, root string) error {
	resolvedTarget, err := resolveLinkTarget(filepath.Dir(fpath), target)
	if errors.Is(err, errTooManyLinks) || errors.Is(err, errParentOfMissingPath) {
		// The archive's links make the target unsafe to resolve: skip the entry.
		return &IllegalPathError{AbsolutePath: target, Filename: fpath, Err: err}
	}
	if err != nil {
		return fmt.Errorf("%s: resolving link target %s: %w", fpath, target, err)
	}
	return checkLinkTarget(root, resolvedTarget, target)
}

// recheckLinks checks again, once all the entries were extracted, the links
// that the archive created and that are still symlinks. A link target is
// checked when the link is created, but a later entry can replace a directory
// or a link on its way (with OverwriteExisting, 'd/', 'e' -> 'd/..', then
// 'd' -> '.'), and the link then points outside root. Such links are removed.
// Nothing was written through them: each write checks the links on its path.
func recheckLinks(root string, links []string) error {
	for _, link := range links {
		fi, err := os.Lstat(link)
		if err != nil || !isSymlink(fi) {
			continue
		}
		target, err := os.Readlink(link)
		if err != nil {
			return fmt.Errorf("%s: reading link: %v", link, err)
		}
		if err := checkSymlinkTarget(link, target, root); err != nil {
			log.Printf("[ERROR] Removing a link that a later entry made point outside the destination: %v", err)
			if err := os.Remove(link); err != nil {
				return fmt.Errorf("%s: failed to unlink: %v", link, err)
			}
		}
	}
	return nil
}

// maxLinksToFollow limits the links followed when resolving a link target, as the OS does (ELOOP): a link
// loop in the archive would otherwise never end. 40 is a safe upper bound, not the exact limit of every OS:
// Linux (MAXSYMLINKS) uses 40, macOS uses 32.
const maxLinksToFollow = 40

var (
	errTooManyLinks        = errors.New("too many links")
	errParentOfMissingPath = errors.New("'..' after a path that doesn't exist yet")
)

// resolveLinkTarget returns the path that a symlink in linkDir pointing to
// target leads to, following the links that already exist on the way, as the
// OS does. The directories of linkDir that don't exist yet are created as real
// directories with the link. In target, '..' after a path that doesn't exist
// yet is rejected: a later entry could create that path as a link, and change
// where '..' leads.
func resolveLinkTarget(linkDir, target string) (string, error) {
	linkDirAbs, err := filepath.Abs(linkDir)
	if err != nil {
		return "", err
	}
	resolvedDir, err := followLinks(volumeRoot(linkDirAbs), splitPath(linkDirAbs), false)
	if err != nil {
		return "", err
	}
	if isRooted(target) {
		return followLinks(rootOf(target, linkDirAbs), splitPath(target), true)
	}
	return followLinks(resolvedDir, splitPath(target), true)
}

// followLinks walks parts from start, following the links that exist. The
// path is not cleaned first: 'link/..' is the parent of the link's target, not
// start. When strict is true, '..' after a part that doesn't exist is an error.
func followLinks(start string, parts []string, strict bool) (string, error) {
	current := start
	missing := false
	followed := 0
	for len(parts) > 0 {
		part := parts[0]
		parts = parts[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			if missing && strict {
				return "", errParentOfMissingPath
			}
			current = filepath.Dir(current)
			continue
		}
		next := filepath.Join(current, part)
		if missing {
			current = next
			continue
		}
		fi, err := os.Lstat(next)
		if os.IsNotExist(err) {
			missing = true
			current = next
			continue
		}
		if err != nil {
			return "", err
		}
		if !isSymlink(fi) {
			current = next
			continue
		}
		if followed++; followed > maxLinksToFollow {
			return "", fmt.Errorf("%s: %w", next, errTooManyLinks)
		}
		dest, err := os.Readlink(next)
		if err != nil {
			return "", err
		}
		if isRooted(dest) {
			current = rootOf(dest, current)
		}
		// A relative link target is resolved from the link's directory, current.
		parts = append(splitPath(dest), parts...)
	}
	return current, nil
}

func volumeRoot(p string) string {
	return filepath.VolumeName(p) + string(filepath.Separator)
}

// isRooted reports whether p starts at the root of a volume. On Windows this
// includes a path with no drive, such as '/tmp/x' from a Unix-made archive:
// filepath.IsAbs is false for it, but the OS resolves it from the root of the
// current volume, not from the link's directory.
func isRooted(p string) bool {
	return filepath.IsAbs(p) || (p != "" && os.IsPathSeparator(p[0]))
}

// rootOf returns the root that the rooted path p starts from. When p has no
// volume, it is the root of base's volume.
func rootOf(p, base string) string {
	if filepath.VolumeName(p) != "" {
		return volumeRoot(p)
	}
	return volumeRoot(base)
}

func splitPath(p string) []string {
	p = filepath.ToSlash(p[len(filepath.VolumeName(p)):])
	return strings.Split(p, "/")
}

// writeNewHardLink creates a hardlink at fpath pointing to target. root is
// the extraction destination that fpath resides in; if target would resolve
// outside of root, an *IllegalPathError is returned and no hardlink is
// created, unless allowOutsideRoot is true.
func writeNewHardLink(fpath string, target string, root string, allowOutsideRoot bool) error {
	if !allowOutsideRoot {
		if err := checkLinkTarget(root, target, target); err != nil {
			return err
		}
		// os.Link follows symlinks in the target path, so the real target must be inside root too.
		if err := checkNoLinkInPathEscapes(root, target); err != nil {
			return err
		}
		// On Linux, os.Link doesn't follow a symlink in the last part of target: the
		// new entry is a copy of that symlink, resolved from fpath's directory. It is
		// checked as a new symlink at fpath, on every OS, so the result doesn't depend
		// on the OS.
		if fi, err := os.Lstat(target); err == nil && isSymlink(fi) {
			linkTarget, err := os.Readlink(target)
			if err != nil {
				return fmt.Errorf("%s: reading link: %v", target, err)
			}
			if err := checkSymlinkTarget(fpath, linkTarget, root); err != nil {
				return err
			}
		}
	}

	err := os.MkdirAll(filepath.Dir(fpath), 0755)
	if err != nil {
		return fmt.Errorf("%s: making directory for file: %v", fpath, err)
	}

	_, err = os.Lstat(fpath)
	if err == nil {
		err = os.Remove(fpath)
		if err != nil {
			return fmt.Errorf("%s: failed to unlink: %+v", fpath, err)
		}
	}

	err = os.Link(target, fpath)
	if err != nil {
		return fmt.Errorf("%s: making hard link for: %v", fpath, err)
	}
	return nil
}

func isSymlink(fi os.FileInfo) bool {
	return fi.Mode()&os.ModeSymlink != 0
}

// within returns true if sub is within or equal to parent.
func within(parent, sub string) bool {
	rel, err := filepath.Rel(parent, sub)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// multipleTopLevels returns true if the paths do not
// share a common top-level folder.
func multipleTopLevels(paths []string) bool {
	if len(paths) < 2 {
		return false
	}
	var lastTop string
	for _, p := range paths {
		p = strings.TrimPrefix(strings.Replace(p, `\`, "/", -1), "/")
		for {
			next := path.Dir(p)
			if next == "." {
				break
			}
			p = next
		}
		if lastTop == "" {
			lastTop = p
		}
		if p != lastTop {
			return true
		}
	}
	return false
}

// folderNameFromFileName returns a name for a folder
// that is suitable based on the filename, which will
// be stripped of its extensions.
func folderNameFromFileName(filename string) string {
	base := filepath.Base(filename)
	firstDot := strings.Index(base, ".")
	if firstDot > -1 {
		return base[:firstDot]
	}
	return base
}

// makeNameInArchive returns the filename for the file given by fpath to be used within
// the archive. sourceInfo is the FileInfo obtained by calling os.Stat on source, and baseDir
// is an optional base directory that becomes the root of the archive. fpath should be the
// unaltered file path of the file given to a filepath.WalkFunc.
func makeNameInArchive(sourceInfo os.FileInfo, source, baseDir, fpath string) (string, error) {
	name := filepath.Base(fpath) // start with the file or dir name
	if sourceInfo.IsDir() {
		// preserve internal directory structure; that's the path components
		// between the source directory's leaf and this file's leaf
		dir, err := filepath.Rel(filepath.Dir(source), filepath.Dir(fpath))
		if err != nil {
			return "", err
		}
		// prepend the internal directory structure to the leaf name,
		// and convert path separators to forward slashes as per spec
		name = path.Join(filepath.ToSlash(dir), name)
	}
	return path.Join(baseDir, name), nil // prepend the base directory
}

// NameInArchive returns a name for the file at fpath suitable for
// the inside of an archive. The source and its associated sourceInfo
// is the path where walking a directory started, and if no directory
// was walked, source may == fpath. The returned name is essentially
// the components of the path between source and fpath, preserving
// the internal directory structure.
func NameInArchive(sourceInfo os.FileInfo, source, fpath string) (string, error) {
	return makeNameInArchive(sourceInfo, source, "", fpath)
}

// ByExtension returns an archiver and unarchiver, or compressor
// and decompressor, based on the extension of the filename.
func ByExtension(filename string) (interface{}, error) {
	var ec interface{}
	for _, c := range extCheckers {
		if err := c.CheckExt(filename); err == nil {
			ec = c
			break
		}
	}
	switch ec.(type) {
	case *Rar:
		return NewRar(), nil
	case *Tar:
		return NewTar(), nil
	case *TarBrotli:
		return NewTarBrotli(), nil
	case *TarBz2:
		return NewTarBz2(), nil
	case *TarGz:
		return NewTarGz(), nil
	case *TarLz4:
		return NewTarLz4(), nil
	case *TarSz:
		return NewTarSz(), nil
	case *TarXz:
		return NewTarXz(), nil
	case *TarZstd:
		return NewTarZstd(), nil
	case *Zip:
		return NewZip(), nil
	case *Gz:
		return NewGz(), nil
	case *Bz2:
		return NewBz2(), nil
	case *Lz4:
		return NewLz4(), nil
	case *Snappy:
		return NewSnappy(), nil
	case *Xz:
		return NewXz(), nil
	case *Zstd:
		return NewZstd(), nil
	}
	return nil, fmt.Errorf("format unrecognized by filename: %s", filename)
}

// ByHeader returns the unarchiver value that matches the input's
// file header. It does not affect the current read position.
// If the file's header is not a recognized archive format, then
// ErrFormatNotRecognized will be returned.
func ByHeader(input io.ReadSeeker) (Unarchiver, error) {
	var matcher Matcher
	for _, m := range matchers {
		ok, err := m.Match(input)
		if err != nil {
			return nil, fmt.Errorf("matching on format %s: %v", m, err)
		}
		if ok {
			matcher = m
			break
		}
	}
	switch matcher.(type) {
	case *Zip:
		return NewZip(), nil
	case *Tar:
		return NewTar(), nil
	case *Rar:
		return NewRar(), nil
	}
	return nil, ErrFormatNotRecognized
}

// extCheckers is a list of the format implementations
// that can check extensions. Only to be used for
// checking extensions - not any archival operations.
var extCheckers = []ExtensionChecker{
	&TarBrotli{},
	&TarBz2{},
	&TarGz{},
	&TarLz4{},
	&TarSz{},
	&TarXz{},
	&TarZstd{},
	&Rar{},
	&Tar{},
	&Zip{},
	&Brotli{},
	&Gz{},
	&Bz2{},
	&Lz4{},
	&Snappy{},
	&Xz{},
	&Zstd{},
}

var matchers = []Matcher{
	&Rar{},
	&Tar{},
	&Zip{},
}
