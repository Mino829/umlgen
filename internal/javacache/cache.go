package javacache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Mino829/umlgen/internal/java"
	"github.com/Mino829/umlgen/internal/model"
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
	return OpenFor(version, "java", java.SchemaVersion, java.ParseSource)
}

// OpenFor caches content-dependent syntax only, keyed by the umlgen version,
// the parser schema and the source bytes. parse must not depend on any other
// input: scan scope, output and display settings never affect an entry, so every
// command shares it. The caller must apply filesystem context after ParseFile or
// ParseSource returns, never inside parse.
func OpenFor(
	version, language, parserSchema string,
	parse func(string, []byte) (*model.SourceUnit, error),
) (*Cache, error) {
	root, err := RootDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, language)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create %s cache: %w", language, err)
	}
	markerPath := filepath.Join(root, markerFile)
	if err := os.WriteFile(markerPath, []byte(markerContent), 0o600); err != nil {
		return nil, fmt.Errorf("mark umlgen cache: %w", err)
	}
	if err := os.Chmod(markerPath, 0o600); err != nil {
		return nil, fmt.Errorf("secure umlgen cache marker: %w", err)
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
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, entrySuffix) && !strings.HasPrefix(name, entryPrefix) {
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

func RootDir() (string, error) {
	if configured := os.Getenv(cacheDirectoryEnv); configured != "" {
		return filepath.Abs(configured)
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("find user cache directory: %w", err)
	}
	return filepath.Join(base, "umlgen"), nil
}

func Clean() (string, error) {
	root, err := RootDir()
	if err != nil {
		return "", err
	}
	if root == "" || filepath.Clean(root) == string(filepath.Separator) {
		return "", errors.New("refusing to remove an unsafe cache path")
	}
	marker, err := os.ReadFile(filepath.Join(root, markerFile))
	if os.IsNotExist(err) {
		if _, statErr := os.Stat(root); os.IsNotExist(statErr) {
			return root, nil
		}
		return "", fmt.Errorf("refusing to remove unrecognized cache directory: %s", root)
	}
	if err != nil || string(marker) != markerContent {
		return "", fmt.Errorf("refusing to remove unrecognized cache directory: %s", root)
	}
	if err := os.RemoveAll(root); err != nil {
		return "", fmt.Errorf("remove cache %s: %w", root, err)
	}
	return root, nil
}

func (c *Cache) ParseFile(path string) (Result, error) {
	source, err := os.ReadFile(path)
	if err != nil {
		return Result{}, err
	}
	return c.ParseSource(path, source)
}

// ParseSource uses the caller's captured bytes for both parsing and caching.
func (c *Cache) ParseSource(path string, source []byte) (Result, error) {
	cachePath := filepath.Join(c.dir, c.key(source)+entrySuffix)
	cached, cacheErr := c.load(cachePath, path)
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

func (c *Cache) key(source []byte) string {
	hash := sha256.New()
	hash.Write(c.signature)
	hash.Write([]byte{0})
	hash.Write(source)
	return hex.EncodeToString(hash.Sum(nil))
}

func (c *Cache) load(path, sourcePath string) (*model.SourceUnit, error) {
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
	if cached.Language == "" || cached.ContentHash == "" {
		return nil, fmt.Errorf("discard invalid cache entry: missing source unit metadata")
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
