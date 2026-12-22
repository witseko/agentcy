package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"golang.org/x/sync/singleflight"

	"github.com/witseko/agentcy/internal/paths"
)

// workspaceKeyPattern matches a workspace key: the SHA-256 hex digest that
// paths.WorkspaceKey returns.
var workspaceKeyPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Registry opens the stores of one data directory and keeps each open for reuse, like
// the lru_cache on Python's database(). Create one per process with NewRegistry and
// close it with Close at shutdown. It is safe for concurrent use.
type Registry struct {
	dataDir string
	mutex   sync.Mutex
	byPath  map[string]*Store
	// deleted holds the paths of deleted stores that must not be created again by a
	// request with an old credential. mutex guards it.
	deleted map[string]bool
	flight  singleflight.Group
	// openGate is held for reading while a database file opens and for writing while
	// Delete removes one, so no open sees a half removed store.
	openGate sync.RWMutex
}

// NewRegistry returns an empty registry for dataDir, the directory that paths.DataDir
// returns.
func NewRegistry(dataDir string) *Registry {
	return &Registry{dataDir: dataDir, byPath: map[string]*Store{}, deleted: map[string]bool{}}
}

// DataDir returns the data directory of the registry.
func (registry *Registry) DataDir() string {
	return registry.dataDir
}

// workspaceSpec is the schema of a workspace store.
var workspaceSpec = schemaSpec{
	version:     SchemaVersion,
	ddl:         workspaceSchema,
	unsupported: ErrUnsupportedVersion,
	upgrade:     upgradeWorkspace,
	oldest:      storesSchemaVersion,
}

// ledgerSpec is the schema of the token ledger.
var ledgerSpec = schemaSpec{
	version:     LedgerSchemaVersion,
	ddl:         ledgerSchema,
	unsupported: ErrUnsupportedLedgerVersion,
	upgrade:     upgradeLedger,
	oldest:      firstLedgerSchemaVersion,
}

// Open returns the store of a workspace key. The first call opens the file
// <dataDir>/stores/<key>.sqlite3, creating the private stores directory and the file at
// SchemaVersion when they are missing and migrating the file when it is at version 19
// through 25; later calls return the same *Store. A store at any other version is refused with
// ErrUnsupportedVersion, and a deleted store with ErrStoreDeleted until AllowCreate.
func (registry *Registry) Open(ctx context.Context, key string) (*Store, error) {
	if !workspaceKeyPattern.MatchString(key) {
		return nil, ErrInvalidWorkspaceKey
	}
	path := registry.storePath(key)
	if _, found := registry.cached(path); !found {
		if err := paths.PrivateDirectory(registry.storesDir()); err != nil {
			return nil, err
		}
	}
	return registry.cachedOpenSpec(ctx, path, workspaceSpec)
}

// storesDir returns the directory that holds the workspace stores.
func (registry *Registry) storesDir() string {
	return filepath.Join(registry.dataDir, StoresDirectory)
}

// storePath returns the file of the store of a valid workspace key.
func (registry *Registry) storePath(key string) string {
	return filepath.Join(registry.storesDir(), key+storeSuffix)
}

// OpenLedger returns the user-level token ledger, creating it at LedgerSchemaVersion
// when it is missing. Later calls return the same *Store.
func (registry *Registry) OpenLedger(ctx context.Context) (*Store, error) {
	path := filepath.Join(registry.dataDir, LedgerFilename)
	return registry.cachedOpenSpec(ctx, path, ledgerSpec)
}

// cached returns the open store of path, if any.
func (registry *Registry) cached(path string) (*Store, bool) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	store, found := registry.byPath[path]
	return store, found
}

// cachedOpenSpec returns the cached store of path or opens it. Concurrent first opens
// for the same path share one open via singleflight without holding the registry lock
// across disk I/O or SQLite busy retries. A failed open is not cached.
func (registry *Registry) cachedOpenSpec(ctx context.Context, path string, spec schemaSpec) (*Store, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if store, found := registry.cached(path); found {
		return store, nil
	}
	value, err, _ := registry.flight.Do(path, func() (any, error) {
		registry.openGate.RLock()
		defer registry.openGate.RUnlock()
		if store, found := registry.cached(path); found {
			return store, nil
		}
		if registry.isDeleted(path) {
			return nil, ErrStoreDeleted
		}
		opened, err := openDatabase(ctx, path, spec)
		if err != nil {
			return nil, err
		}
		registry.mutex.Lock()
		defer registry.mutex.Unlock()
		if existing, found := registry.byPath[path]; found {
			_ = opened.close()
			return existing, nil
		}
		registry.byPath[path] = opened
		return opened, nil
	})
	if err != nil {
		return nil, err
	}
	return value.(*Store), nil
}

// isDeleted reports whether Delete removed the store of path.
func (registry *Registry) isDeleted(path string) bool {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	return registry.deleted[path]
}

// AllowCreate lets Open create the store of a deleted workspace again. A request that
// starts a new conversation calls it first.
func (registry *Registry) AllowCreate(key string) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	delete(registry.deleted, registry.storePath(key))
}

// Delete permanently removes the store of a workspace key. check reads the store first
// and stops the deletion with an error. No write commits between check and the removal.
// Later calls on the open store, and Open until AllowCreate, fail with ErrStoreDeleted.
func (registry *Registry) Delete(ctx context.Context, key string, check func(*sql.Tx) error) error {
	if !registry.Exists(key) {
		return ErrStoreNotFound
	}
	store, err := registry.Open(ctx, key)
	if err != nil {
		return err
	}
	store.writeMutex.Lock()
	defer store.writeMutex.Unlock()
	if store.deleted.Load() {
		return ErrStoreDeleted
	}
	if err := runTransaction(ctx, store.read, check, false); err != nil {
		return err
	}
	// Taken after writeMutex: an open under the gate locks only its own new store.
	registry.openGate.Lock()
	defer registry.openGate.Unlock()
	registry.setDeleted(store.path, true)
	store.deleted.Store(true)
	// The files go away in any case, so an error of the last checkpoint does not matter.
	_ = store.close()
	if err := removeDatabase(store.path); err != nil {
		registry.setDeleted(store.path, false)
		return err
	}
	return nil
}

// setDeleted drops the open store of path and records whether the path is deleted.
func (registry *Registry) setDeleted(path string, deleted bool) {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	delete(registry.byPath, path)
	if deleted {
		registry.deleted[path] = true
	} else {
		delete(registry.deleted, path)
	}
}

// removeDatabase deletes a database file and its journal files. The journals go first,
// so an interrupted removal leaves no journal for a later database of the same name.
func removeDatabase(path string) error {
	for _, suffix := range []string{"-wal", "-shm", ""} {
		if err := os.Remove(path + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Close closes every open store and empties the registry. Call it at shutdown, after
// the last Read or Write has returned.
func (registry *Registry) Close() error {
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	var errs []error
	for path, store := range registry.byPath {
		errs = append(errs, store.close())
		delete(registry.byPath, path)
	}
	return errors.Join(errs...)
}

// Exists reports whether the stores directory holds a store for key, without creating
// one. Like Python's database_exists, a symbolic link to a regular file counts.
func (registry *Registry) Exists(key string) bool {
	if !workspaceKeyPattern.MatchString(key) {
		return false
	}
	info, err := os.Stat(registry.storePath(key))
	return err == nil && info.Mode().IsRegular()
}

// WorkspaceKeys lists the keys of the workspace stores in the stores directory, in name
// order. Only files named as 64 lowercase hex characters plus ".sqlite3" count, so other
// SQLite files are skipped. Stores in the data directory itself, which older versions
// wrote, are not listed. A missing stores directory lists no keys.
func (registry *Registry) WorkspaceKeys() ([]string, error) {
	entries, err := os.ReadDir(registry.storesDir())
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	keys := []string{}
	for _, entry := range entries {
		key, found := strings.CutSuffix(entry.Name(), storeSuffix)
		if found && workspaceKeyPattern.MatchString(key) {
			keys = append(keys, key)
		}
	}
	return keys, nil
}
