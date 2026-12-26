package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Bump when list assembly changes, so rows written by an old version are not shown without reassembly
const cacheVersion = 2

// cached is the Scan result for one jsonl. Headless is not in Meta's JSON, so it is kept separately
type cached struct {
	Size     int64 `json:"size"`
	ModNano  int64 `json:"mod"`
	Meta     Meta  `json:"meta"`
	Headless bool  `json:"headless"`
}

type cacheFile struct {
	Version int               `json:"version"`
	Exe     string            `json:"exe"`
	Entries map[string]cached `json:"entries"`
}

// exeKey identifies the running binary. A new version pulled by nix run changes the store path, discarding old rows without rewriting them
func exeKey() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	fi, err := os.Stat(p)
	if err != nil {
		return p
	}
	return fmt.Sprintf("%s|%d|%d", p, fi.Size(), fi.ModTime().UnixNano())
}

func loadCache(path, exe string) map[string]cached {
	b, err := os.ReadFile(path)
	if err != nil {
		return map[string]cached{}
	}
	var c cacheFile
	if json.Unmarshal(b, &c) != nil || c.Version != cacheVersion || c.Exe != exe || c.Entries == nil {
		return map[string]cached{}
	}
	return c.Entries
}

// saveCache writes under another name and renames, so parallel pick and list do not read a half-written file
func saveCache(path, exe string, entries map[string]cached) {
	b, err := json.Marshal(cacheFile{Version: cacheVersion, Exe: exe, Entries: entries})
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".meta-*.json")
	if err != nil {
		return
	}
	_, werr := tmp.Write(b)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), path) != nil {
		os.Remove(tmp.Name())
	}
}

// ScanAllCached returns the same list as ScanAll. jsonl with unchanged size and mtime are not reread; results kept in cachePath are used.
// History reaches several GB, and reading it all takes seconds before pick shows the list. Nothing is kept if cachePath is empty.
func ScanAllCached(paths []string, cachePath string) []Meta {
	if cachePath == "" {
		return ScanAll(paths)
	}
	exe := exeKey()
	old := loadCache(cachePath, exe)
	next := make(map[string]cached, len(paths))
	var stale []string
	stats := map[string]os.FileInfo{}
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		stats[p] = fi
		if c, ok := old[p]; ok && c.Size == fi.Size() && c.ModNano == fi.ModTime().UnixNano() {
			next[p] = c
			continue
		}
		stale = append(stale, p)
	}
	for i, m := range scanEach(stale, nil) {
		fi := stats[stale[i]]
		if m == nil {
			continue
		}
		next[stale[i]] = cached{Size: fi.Size(), ModNano: fi.ModTime().UnixNano(), Meta: *m, Headless: m.Headless}
	}
	// Rows from other kinds of calls (such as list, which also reads the hub) are kept while the file exists, even if not in these paths
	for p, c := range old {
		if _, ok := next[p]; ok {
			continue
		}
		if _, seen := stats[p]; seen {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			next[p] = c
		}
	}
	if len(stale) > 0 || len(next) != len(old) {
		saveCache(cachePath, exe, next)
	}

	metas := make([]Meta, 0, len(paths))
	for _, p := range paths {
		c, ok := next[p]
		if !ok {
			continue
		}
		m := c.Meta
		m.Headless = c.Headless
		metas = append(metas, m)
	}
	return finish(metas)
}
