package javacache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Mino829/umlgen/internal/java"
	"github.com/Mino829/umlgen/internal/language/langspec"
	"github.com/Mino829/umlgen/internal/model"
	"github.com/Mino829/umlgen/internal/scanner"
)

const (
	cacheDirectoryEnv = "UMLGEN_CACHE_DIR"
	markerFile        = ".umlgen-cache"
	markerContent     = "umlgen cache\n"
	pruneStampFile    = ".last-prune"
	entryPrefix       = ".entry-"
	entrySuffix       = ".json"

	// Entries record their last use in the file modification time. A hit
	// refreshes it at most once per useRefreshInterval, and entries unused for
	// entryMaxAge are removed by a scan that runs at most once per pruneInterval.
	entryMaxAge        = 30 * 24 * time.Hour
	useRefreshInterval = 24 * time.Hour
	pruneInterval      = 24 * time.Hour
)

// now is replaced by tests to age entries without waiting.
var now = time.Now

type Cache struct {
	dir       string
	signature []byte
	parse     func(string, []byte) (*model.SourceUnit, error)
}

type Result struct {
	Unit       *model.SourceUnit
	Hit        bool
	CacheError error
}

func Open(version string) (*Cache, error) {
	return OpenFor(version, langspec.Java.Name, java.SchemaVersion, java.ParseSource)
}

// OpenFor caches content-dependent syntax only, keyed by the umlgen version,
// the parser schema, the file extension (which selects a grammar variant such
// as TSX) and the source bytes. parse must not depend on any other input: scan scope, output and display settings never affect an entry, so every
// command shares it. The caller must apply filesystem context after ParseFile or
// ParseSource returns, never inside parse.
func OpenFor(
	version, language, parserSchema string,
	parse func(string, []byte) (*model.SourceUnit, error),
) (*Cache, error) {
	// Registered language names are the only directories OpenFor creates under
	// the root, so Clean never looks into other directories of a shared
	// UMLGEN_CACHE_DIR.
	if spec := langspec.ByName(language); spec == nil || spec.Members != nil {
		return nil, fmt.Errorf("unsupported cache language %q", language)
	}
	root, err := RootDir()
	if err != nil {
		return nil, err
	}
	_, rootErr := os.Stat(root)
	dir := filepath.Join(root, language)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create %s cache: %w", language, err)
	}
	// The marker lets Clean remove a root that umlgen created. A directory that
	// already existed, such as a shared UMLGEN_CACHE_DIR, is never marked.
	if errors.Is(rootErr, fs.ErrNotExist) {
		if err := os.WriteFile(filepath.Join(root, markerFile), []byte(markerContent), 0o600); err != nil {
			return nil, fmt.Errorf("mark umlgen cache: %w", err)
		}
	}
	pruneStale(dir, now())
	return &Cache{dir: dir, signature: []byte(parserSchema + "\x00" + version), parse: parse}, nil
}

// pruneStale removes entries and abandoned temporary files that have not been
// used for entryMaxAge. A stamp file limits the directory scan to once per
// pruneInterval across processes. Pruning is best-effort: an entry that cannot
// be removed stays valid and is retried on a later scan.
func pruneStale(dir string, current time.Time) {
	stamp := filepath.Join(dir, pruneStampFile)
	if info, err := os.Stat(stamp); err == nil {
		if age := current.Sub(info.ModTime()); age >= 0 && age < pruneInterval {
			return
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := current.Add(-entryMaxAge)
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !isEntry(name) {
			continue
		}
		if info, err := entry.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
	if err := os.WriteFile(stamp, nil, 0o600); err == nil {
		_ = os.Chtimes(stamp, current, current)
	}
}

// isEntry reports whether name is a cache entry or a temporary file of one, the
// only files besides the prune stamp that umlgen creates in a language directory.
func isEntry(name string) bool {
	if strings.HasPrefix(name, entryPrefix) {
		return true
	}
	key, ok := strings.CutSuffix(name, entrySuffix)
	if !ok || len(key) != hex.EncodedLen(sha256.Size) {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil
}

// RootDir returns UMLGEN_CACHE_DIR, which must be absolute, or umlgen in the
// user cache directory. A relative path would resolve against the working
// directory, which may be an untrusted checkout that supplies its own entries.
func RootDir() (string, error) {
	if configured := os.Getenv(cacheDirectoryEnv); configured != "" {
		if !filepath.IsAbs(configured) {
			return "", fmt.Errorf("%s must be an absolute path: %s", cacheDirectoryEnv, configured)
		}
		return filepath.Clean(configured), nil
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("find user cache directory: %w", err)
	}
	return filepath.Join(base, "umlgen"), nil
}

// Clean removes only the files umlgen created under RootDir, because the root
// may be a shared directory chosen with UMLGEN_CACHE_DIR. Directories are
// removed once empty: a language directory that held cache files or belongs to
// a root umlgen created, and that root itself. A root without any umlgen files
// is refused.
func Clean() (string, error) {
	root, err := RootDir()
	if err != nil {
		return "", err
	}
	if root == "" || filepath.Clean(root) == string(filepath.Separator) {
		return "", errors.New("refusing to clean an unsafe cache path")
	}
	if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
		return root, nil
	}
	markerPath := filepath.Join(root, markerFile)
	marker, err := os.ReadFile(markerPath)
	owned := err == nil && string(marker) == markerContent
	found := false
	for _, spec := range langspec.All() {
		cleaned, err := cleanLanguage(filepath.Join(root, spec.Name), owned)
		if err != nil {
			return "", fmt.Errorf("clean cache %s: %w", root, err)
		}
		found = found || cleaned
	}
	if !owned {
		if !found {
			return "", fmt.Errorf("refusing to clean unrecognized cache directory: %s", root)
		}
		return root, nil
	}
	if err := os.Remove(markerPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("clean cache %s: %w", root, err)
	}
	if err := removeEmptyDir(root); err != nil {
		return "", fmt.Errorf("clean cache %s: %w", root, err)
	}
	return root, nil
}

// cleanLanguage removes the entries, temporary files and prune stamp in dir. It
// then removes dir if nothing else is left and it held any of them or belongs to
// a root umlgen created. It reports whether any were found.
func cleanLanguage(dir string, owned bool) (bool, error) {
	if info, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) || err == nil && !info.IsDir() {
		return false, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	found := false
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || name != pruneStampFile && !isEntry(name) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return found, err
		}
		found = true
	}
	if !found && !owned {
		return false, nil
	}
	return found, removeEmptyDir(dir)
}

// removeEmptyDir removes dir only if it has no entries left.
func removeEmptyDir(dir string) error {
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	_, err = file.Readdirnames(1)
	file.Close()
	if !errors.Is(err, io.EOF) {
		return err
	}
	return os.Remove(dir)
}

func (c *Cache) ParseFile(path string) (Result, error) {
	source, err := scanner.ReadSource(path)
	if err != nil {
		return Result{}, err
	}
	return c.ParseSource(path, source)
}

// ParseSource uses the caller's captured bytes for both parsing and caching.
func (c *Cache) ParseSource(path string, source []byte) (Result, error) {
	cachePath := filepath.Join(c.dir, c.key(path, source)+entrySuffix)
	sum := sha256.Sum256(source)
	cached, cacheErr := c.load(cachePath, path, hex.EncodeToString(sum[:]))
	if cacheErr == nil && cached != nil {
		return Result{Unit: cached, Hit: true}, nil
	}

	unit, parseErr := c.parse(path, source)
	if parseErr != nil {
		return Result{Unit: unit}, parseErr
	}
	storeErr := c.store(cachePath, unit)
	return Result{
		Unit:       unit,
		CacheError: errors.Join(cacheErr, storeErr),
	}, nil
}

func (c *Cache) key(path string, source []byte) string {
	hash := sha256.New()
	hash.Write(c.signature)
	hash.Write([]byte{0})
	hash.Write([]byte(strings.ToLower(filepath.Ext(path))))
	hash.Write([]byte{0})
	hash.Write(source)
	return hex.EncodeToString(hash.Sum(nil))
}

func (c *Cache) load(path, sourcePath, contentHash string) (*model.SourceUnit, error) {
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read cache entry: %w", err)
	}
	info, statErr := file.Stat()
	data, err := io.ReadAll(file)
	file.Close()
	if err != nil {
		return nil, fmt.Errorf("read cache entry: %w", err)
	}
	var cached model.SourceUnit
	if err := json.Unmarshal(data, &cached); err != nil {
		return nil, fmt.Errorf("discard invalid cache entry: %w", err)
	}
	// An entry is only ever the parse of these exact source bytes.
	if cached.Language == "" || cached.ContentHash != contentHash {
		return nil, fmt.Errorf("discard invalid cache entry: source unit metadata does not match the source")
	}
	cached.RebindPath(sourcePath)
	// Record the use so pruning keeps entries that are still being hit.
	if current := now(); statErr == nil && current.Sub(info.ModTime()) >= useRefreshInterval {
		_ = os.Chtimes(path, current, current)
	}
	return &cached, nil
}

func (c *Cache) store(path string, unit *model.SourceUnit) error {
	// Paths and package context are transient. Imports are stored once per file,
	// including files without types; load restores every declaration's scope.
	payload, err := json.Marshal(unit)
	if err != nil {
		return fmt.Errorf("encode cache entry: %w", err)
	}
	temp, err := os.CreateTemp(c.dir, entryPrefix)
	if err != nil {
		return fmt.Errorf("create cache entry: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return fmt.Errorf("secure cache entry: %w", err)
	}
	if _, err := temp.Write(payload); err != nil {
		temp.Close()
		return fmt.Errorf("write cache entry: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("write cache entry: %w", err)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("replace cache entry: %w", err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("publish cache entry: %w", err)
	}
	return nil
}
