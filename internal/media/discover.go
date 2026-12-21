package media

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	// SortName is the default; it orders naturally by path, so frame2 precedes frame10.
	SortName SortMode = iota
	// SortMtime orders newest first.
	SortMtime
	// SortSize orders largest first.
	SortSize
	// SortNone keeps directory listing and argument order.
	SortNone
)

// ErrInvalidSort reports an unknown sort mode name.
var ErrInvalidSort = errors.New("invalid sort mode")

// SortMode selects the order of discovered images.
type SortMode int

// DiscoverOptions controls how [Discover] expands and orders its arguments.
//
//exhaustruct:optional
type DiscoverOptions struct {
	IncludeSiblings bool
	Recursive       bool
	Sort            SortMode
	Reverse         bool
}

// DirectoryEntry describes a subdirectory within a listed directory.
type DirectoryEntry struct {
	Name   string
	Path   string
	Hidden bool
}

// DirectoryListing holds the subdirectories and supported images of one
// directory. Parent is empty at the filesystem root.
type DirectoryListing struct {
	Dir     string
	Parent  string
	Subdirs []DirectoryEntry
	Images  []string
}

type fileStat struct {
	modTime time.Time
	size    int64
}

func ParseSortMode(s string) (SortMode, error) {
	switch strings.ToLower(s) {
	case "name":
		return SortName, nil
	case "mtime":
		return SortMtime, nil
	case "size":
		return SortSize, nil
	case "none":
		return SortNone, nil
	default:
		return SortName, fmt.Errorf("%w %q: want name, mtime, size, or none", ErrInvalidSort, s)
	}
}

// Discover resolves file and directory arguments into an ordered list of image
// paths and the starting index. A single file with IncludeSiblings expands to
// the images of its directory, starting at that file. Several arguments keep
// their order unless opts asks for another sort mode or for Reverse.
func Discover(ctx context.Context, paths []string, opts DiscoverOptions) ([]string, int, error) {
	switch len(paths) {
	case 0:
		return nil, 0, ErrNoImages
	case 1:
		return discoverSingle(ctx, paths[0], opts)
	}

	seen := make(map[string]struct{}, len(paths))
	result := make([]string, 0, len(paths))

	for _, raw := range paths {
		expanded, err := expandArgument(ctx, raw, opts)
		if err != nil {
			return nil, 0, err
		}

		for _, path := range expanded {
			if _, ok := seen[path]; !ok {
				seen[path] = struct{}{}
				result = append(result, path)
			}
		}
	}

	if len(result) == 0 {
		return nil, 0, ErrNoImages
	}

	if opts.ordersCombined() {
		if err := orderPaths(ctx, result, opts); err != nil {
			return nil, 0, err
		}
	}

	return result, 0, nil
}

// ResolvePath resolves raw to an absolute path that exists, reporting
// whether it names a directory.
func ResolvePath(raw string) (string, bool, error) {
	if raw == "" {
		return "", false, fmt.Errorf("stat %q: %w", raw, fs.ErrNotExist)
	}

	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", false, fmt.Errorf("resolve path %q: %w", raw, err)
	}

	info, err := os.Stat(abs)
	if err != nil {
		return "", false, fmt.Errorf("stat %q: %w", raw, err)
	}

	return abs, info.IsDir(), nil
}

// DiscoverSiblings lists the images in the directory of absPath, ordered by
// opts, and the index of absPath among them. When the directory cannot be
// listed or does not hold absPath, the list is absPath alone. Only a canceled
// ctx yields an error.
func DiscoverSiblings(
	ctx context.Context,
	absPath string,
	opts DiscoverOptions,
) ([]string, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, fmt.Errorf("discover siblings of %q: %w", absPath, err)
	}

	siblings, err := listImages(ctx, filepath.Dir(absPath), opts)
	if err == nil {
		err = orderPaths(ctx, siblings, opts)
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, 0, fmt.Errorf("discover siblings of %q: %w", absPath, ctxErr)
	}

	if err == nil {
		if idx := slices.Index(siblings, absPath); idx >= 0 {
			return siblings, idx, nil
		}
	}

	return []string{absPath}, 0, nil
}

// ListDirectory lists the direct subdirectories of dir in natural name order
// and its supported images ordered by opts. It never recurses, so
// opts.Recursive is ignored. Symlinks are classified by their targets, and
// broken ones are skipped.
func ListDirectory(
	ctx context.Context,
	dir string,
	opts DiscoverOptions,
) (DirectoryListing, error) {
	if err := ctx.Err(); err != nil {
		return DirectoryListing{}, fmt.Errorf("list directory %q: %w", dir, err)
	}

	abs, err := filepath.Abs(dir)
	if err != nil {
		return DirectoryListing{}, fmt.Errorf("list directory %q: %w", dir, err)
	}

	abs = filepath.Clean(abs)

	subdirs, imgs, err := readDirectory(abs)
	if err != nil {
		return DirectoryListing{}, fmt.Errorf("list directory %q: %w", dir, err)
	}

	if err := ctx.Err(); err != nil {
		return DirectoryListing{}, fmt.Errorf("list directory %q: %w", dir, err)
	}

	slices.SortFunc(
		subdirs,
		func(a, b DirectoryEntry) int { return NaturalCompare(a.Name, b.Name) },
	)

	if err := orderPaths(ctx, imgs, opts); err != nil {
		return DirectoryListing{}, fmt.Errorf("list directory %q: %w", dir, err)
	}

	parent := filepath.Dir(abs)
	if parent == abs {
		parent = ""
	}

	return DirectoryListing{Dir: abs, Parent: parent, Subdirs: subdirs, Images: imgs}, nil
}

// NaturalCompare compares strings treating embedded unsigned integers
// numerically (case-insensitive for letters, tie-breaking by raw string).
func NaturalCompare(a string, b string) int {
	ai, bi := 0, 0
	al, bl := len(a), len(b)

	for ai < al && bi < bl {
		ac, bc := a[ai], b[bi]

		if isDigit(ac) && isDigit(bc) {
			var order int

			ai, bi, order = compareDigitRuns(a, b, ai, bi)

			if order != 0 {
				return order
			}

			continue
		}

		if order := compareFoldedASCII(ac, bc); order != 0 {
			return order
		}

		ai++
		bi++
	}

	if ai < al {
		return 1
	}

	if bi < bl {
		return -1
	}

	return strings.Compare(a, b)
}

func (o DiscoverOptions) ordersCombined() bool {
	return o.Reverse || o.Sort != SortName
}

// compareDigitRuns compares the unsigned integer runs starting at ai and bi and
// reports the offsets just past each run.
func compareDigitRuns(a string, b string, ai int, bi int) (int, int, int) {
	aEnd, bEnd := endOfDigits(a, ai), endOfDigits(b, bi)

	return aEnd, bEnd, compareNumericRun(a[ai:aEnd], b[bi:bEnd])
}

func endOfDigits(s string, i int) int {
	for i < len(s) && isDigit(s[i]) {
		i++
	}

	return i
}

// compareFoldedASCII orders two bytes case-insensitively for letters.
func compareFoldedASCII(ac byte, bc byte) int {
	la, lb := toLowerASCII(ac), toLowerASCII(bc)

	switch {
	case la < lb:
		return -1
	case la > lb:
		return 1
	default:
		return 0
	}
}

func discoverSingle(ctx context.Context, raw string, opts DiscoverOptions) ([]string, int, error) {
	abs, isDir, err := ResolvePath(raw)
	if err != nil {
		return nil, 0, err
	}

	if !isDir {
		if !opts.IncludeSiblings {
			return []string{abs}, 0, nil
		}

		return DiscoverSiblings(ctx, abs, opts)
	}

	imgs, err := listImages(ctx, abs, opts)
	if err != nil {
		return nil, 0, err
	}

	if len(imgs) == 0 {
		return nil, 0, fmt.Errorf("%w in %s", ErrNoImages, raw)
	}

	if err := orderPaths(ctx, imgs, opts); err != nil {
		return nil, 0, err
	}

	return imgs, 0, nil
}

func expandArgument(ctx context.Context, raw string, opts DiscoverOptions) ([]string, error) {
	abs, isDir, err := ResolvePath(raw)
	if err != nil {
		return nil, err
	}

	if !isDir {
		return []string{abs}, nil
	}

	imgs, err := listImages(ctx, abs, opts)
	if err != nil {
		return nil, err
	}

	if !opts.ordersCombined() {
		if err := orderPaths(ctx, imgs, opts); err != nil {
			return nil, err
		}
	}

	return imgs, nil
}

func listImages(ctx context.Context, dir string, opts DiscoverOptions) ([]string, error) {
	if opts.Recursive {
		return walkImages(ctx, dir)
	}

	f, err := os.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("open directory %q: %w", dir, err)
	}
	defer func() { _ = f.Close() }()

	// Unlike os.ReadDir, this keeps the directory order that SortNone promises.
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, fmt.Errorf("read directory %q: %w", dir, err)
	}

	imgs := make([]string, 0, len(entries))
	for _, entry := range entries {
		fullPath := filepath.Join(dir, entry.Name())
		if isDiscoverableImage(fullPath, entry) {
			imgs = append(imgs, fullPath)
		}
	}

	return imgs, nil
}

func readDirectory(dir string) ([]DirectoryEntry, []string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("open: %w", err)
	}
	defer func() { _ = f.Close() }()

	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, nil, fmt.Errorf("read: %w", err)
	}

	var (
		subdirs []DirectoryEntry
		imgs    []string
	)

	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(dir, name)

		isDir, isFile := entryKind(entry, path)

		switch {
		case isDir:
			subdirs = append(subdirs, DirectoryEntry{
				Name:   name,
				Path:   path,
				Hidden: strings.HasPrefix(name, "."),
			})
		case isFile && IsSupportedExtension(name):
			imgs = append(imgs, path)
		}
	}

	return subdirs, imgs, nil
}

func entryKind(entry fs.DirEntry, path string) (bool, bool) {
	if entry.Type()&fs.ModeSymlink == 0 {
		return entry.IsDir(), entry.Type().IsRegular()
	}

	info, err := os.Stat(path)
	if err != nil {
		return false, false
	}

	return info.IsDir(), info.Mode().IsRegular()
}

func walkImages(ctx context.Context, dir string) ([]string, error) {
	// WalkDir does not follow a symlink root unless it ends in a separator.
	root := strings.TrimSuffix(dir, string(filepath.Separator)) + string(filepath.Separator)

	var imgs []string

	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil && path == root:
			return err
		case err != nil:
			return fs.SkipDir
		case entry.IsDir() && path != root && strings.HasPrefix(entry.Name(), "."):
			return fs.SkipDir
		case isDiscoverableImage(path, entry):
			imgs = append(imgs, path)
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk directory %q: %w", dir, err)
	}

	return imgs, nil
}

func isDiscoverableImage(path string, entry fs.DirEntry) bool {
	if entry.IsDir() || !IsSupportedExtension(entry.Name()) {
		return false
	}

	if entry.Type().IsRegular() {
		return true
	}

	if entry.Type()&fs.ModeSymlink == 0 && entry.Type()&fs.ModeIrregular == 0 {
		return false
	}

	info, err := os.Stat(path)

	return err == nil && info.Mode().IsRegular()
}

func orderPaths(ctx context.Context, paths []string, opts DiscoverOptions) error {
	var err error

	switch opts.Sort {
	case SortName:
		slices.SortFunc(paths, NaturalCompare)
	case SortMtime:
		err = sortByInfo(
			ctx,
			paths,
			func(a, b fileStat) int { return b.modTime.Compare(a.modTime) },
		)
	case SortSize:
		err = sortByInfo(ctx, paths, func(a, b fileStat) int { return cmp.Compare(b.size, a.size) })
	case SortNone:
	}

	if err != nil {
		return err
	}

	if opts.Reverse {
		slices.Reverse(paths)
	}

	return nil
}

func sortByInfo(ctx context.Context, paths []string, compare func(a, b fileStat) int) error {
	stats := make(map[string]fileStat, len(paths))

	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("sort images: %w", err)
		}

		// Files that vanished or dangle keep a zero stat and sort last.
		if info, err := os.Stat(path); err == nil {
			stats[path] = fileStat{modTime: info.ModTime(), size: info.Size()}
		}
	}

	slices.SortFunc(paths, func(a, b string) int {
		return cmp.Or(compare(stats[a], stats[b]), NaturalCompare(a, b))
	})

	return nil
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func toLowerASCII(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}

	return b
}

func compareNumericRun(a string, b string) int {
	ta := strings.TrimLeft(a, "0")
	tb := strings.TrimLeft(b, "0")

	if len(ta) != len(tb) {
		if len(ta) < len(tb) {
			return -1
		}

		return 1
	}

	if order := strings.Compare(ta, tb); order != 0 {
		return order
	}

	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}

		return 1
	}

	return 0
}
