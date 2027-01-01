package platform

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---- tiny persistent JSON store (per-user config dir) ----

// Store is a JSON key/value map persisted to disk.
type Store struct {
	mu   sync.Mutex
	path string
	data map[string]json.RawMessage
}

// OpenStore loads (or creates) a store at path.
func OpenStore(path string) *Store {
	s := &Store{path: path, data: map[string]json.RawMessage{}}
	if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
		_ = json.Unmarshal(b, &s.data)
	}
	return s
}

// Get decodes key into v; reports whether the key exists.
func (s *Store) Get(key string, v any) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, ok := s.data[key]
	if !ok {
		return false
	}
	return json.Unmarshal(raw, v) == nil
}

// Set stores v under key and saves.
func (s *Store) Set(key string, v any) {
	if s == nil {
		return
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.mu.Lock()
	s.data[key] = raw
	s.mu.Unlock()
	_ = s.Save()
}

// Delete removes key and saves.
func (s *Store) Delete(key string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	delete(s.data, key)
	s.mu.Unlock()
	_ = s.Save()
}

// Save writes the store atomically.
func (s *Store) Save() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// ---- file walking / cleaning helpers ----

// CleanOpts tunes CleanPath.
type CleanOpts struct {
	MinAge    time.Duration // skip entries modified more recently than this
	SkipNames []string      // entry base names never touched
}

// CleanStats is the result of cleaning one path.
type CleanStats struct {
	Freed   int64
	Removed int
	Errors  []string
}

func addErr(errs *[]string, err error) {
	if err == nil || len(*errs) >= 6 {
		return
	}
	*errs = append(*errs, err.Error())
}

// isLinkLike reports entries that must never be traversed or followed.
func isLinkLike(d fs.DirEntry) bool {
	t := d.Type()
	return t&fs.ModeSymlink != 0 || t&fs.ModeIrregular != 0
}

// walkSize sums regular file sizes under root without following links.
func walkSize(root string) (bytes int64, files int) {
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if path != root && isLinkLike(d) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			if info, ierr := d.Info(); ierr == nil && info.Mode().IsRegular() {
				bytes += info.Size()
				files++
			}
		}
		return nil
	})
	return
}

// CleanPath removes the contents of root (or root itself when it is a file),
// optionally skipping entries younger than opts.MinAge. Links are skipped.
func CleanPath(root string, opts CleanOpts) CleanStats {
	var st CleanStats
	skip := map[string]bool{}
	for _, n := range opts.SkipNames {
		skip[strings.ToLower(n)] = true
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return st // missing or unreadable: nothing to do
	}
	for _, e := range entries {
		name := e.Name()
		if skip[strings.ToLower(name)] {
			continue
		}
		if isLinkLike(e) {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		if opts.MinAge > 0 && time.Since(info.ModTime()) < opts.MinAge {
			continue
		}
		p := filepath.Join(root, name)
		var b int64
		var n int
		if info.IsDir() {
			b, n = walkSize(p)
		} else if info.Mode().IsRegular() {
			b, n = info.Size(), 1
		} else {
			continue
		}
		if rerr := os.RemoveAll(p); rerr != nil {
			addErr(&st.Errors, rerr)
			continue
		}
		st.Freed += b
		st.Removed += n
	}
	return st
}

// CleanRoots cleans every existing root and sums the stats. A root may be a
// directory (its contents are removed) or a single file.
func CleanRoots(roots []string, opts CleanOpts) CleanStats {
	var all CleanStats
	skip := map[string]bool{}
	for _, n := range opts.SkipNames {
		skip[strings.ToLower(n)] = true
	}
	for _, r := range roots {
		fi, err := os.Lstat(r)
		if err != nil {
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 || fi.Mode()&os.ModeIrregular != 0 {
			continue
		}
		if !fi.IsDir() {
			if !fi.Mode().IsRegular() || skip[strings.ToLower(filepath.Base(r))] {
				continue
			}
			if opts.MinAge > 0 && time.Since(fi.ModTime()) < opts.MinAge {
				continue
			}
			if rerr := os.Remove(r); rerr != nil {
				addErr(&all.Errors, rerr)
				continue
			}
			all.Freed += fi.Size()
			all.Removed++
			continue
		}
		st := CleanPath(r, opts)
		all.Freed += st.Freed
		all.Removed += st.Removed
		for _, e := range st.Errors {
			addErr(&all.Errors, errors.New(e))
		}
	}
	return all
}

// ScanRoots sums sizes of every existing root.
func ScanRoots(roots []string) (bytes int64, files int) {
	for _, r := range roots {
		if fi, err := os.Lstat(r); err == nil {
			if fi.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if fi.IsDir() {
				b, n := walkSize(r)
				bytes += b
				files += n
			} else if fi.Mode().IsRegular() {
				bytes += fi.Size()
				files++
			}
		}
	}
	return
}

// FilterExisting keeps the roots that exist on disk.
func FilterExisting(roots []string) []string {
	var out []string
	for _, r := range roots {
		if _, err := os.Lstat(r); err == nil {
			out = append(out, r)
		}
	}
	return out
}

// ---- command helpers ----

// runCmd runs a command with a timeout and returns trimmed combined output.
func runCmd(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	configureCmd(cmd)
	out, err := cmd.CombinedOutput()
	s := strings.TrimSpace(decodeOutput(out))
	if ctx.Err() == context.DeadlineExceeded {
		return s, context.DeadlineExceeded
	}
	return s, err
}

// sortedKeys returns map keys in ascending order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// homeDir returns the user's home directory.
func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	return os.Getenv("USERPROFILE")
}

// junkDef is one platform junk category definition.
type junkDef struct {
	id, title, desc string
	roots           []string
	needsAdmin      bool
	minAge          time.Duration
	skipNames       []string
	cleanable       bool
	note            string
	scan            func() (int64, int)
	clean           func() (int64, int, []string)
}

// cmdOut runs a command and returns its trimmed output, or "" on error.
func cmdOut(timeout time.Duration, name string, args ...string) string {
	out, err := runCmd(timeout, name, args...)
	if err != nil {
		return ""
	}
	return out
}

// firstLine returns the first line of s.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
