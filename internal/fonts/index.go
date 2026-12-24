package fonts

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Sources of a face.
const (
	SourceProject  = "project"
	SourceSystem   = "system"
	SourceFotoPrix = "fotoprix"
	SourceFallback = "fallback"
)

// FileEntry is one indexed font file.
type FileEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	MTime  int64  `json:"mtime"`
	Source string `json:"source"`
	Faces  []Face `json:"faces"`
}

// Dir is a folder to index with the source it stands for.
type Dir struct {
	Path   string
	Source string
}

// LocalDirs returns the system and FotoPrix font folders of this OS (§5.1).
func LocalDirs() []Dir {
	var out []Dir
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "windows":
		if w := os.Getenv("WINDIR"); w != "" {
			out = append(out, Dir{filepath.Join(w, "Fonts"), SourceSystem})
		}
		if l := os.Getenv("LOCALAPPDATA"); l != "" {
			out = append(out, Dir{filepath.Join(l, "Microsoft", "Windows", "Fonts"), SourceSystem})
		}
		if a := os.Getenv("APPDATA"); a != "" {
			out = append(out, Dir{filepath.Join(a, "FotoPrix", "FotoLibro", "Fonts"), SourceFotoPrix})
		}
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
			if p := os.Getenv(env); p != "" {
				out = append(out, Dir{filepath.Join(p, "FotoPrix", "FotoLibro", "Fonts"), SourceFotoPrix})
			}
		}
	case "darwin":
		out = append(out, Dir{"/System/Library/Fonts", SourceSystem}, Dir{"/Library/Fonts", SourceSystem})
		if home != "" {
			out = append(out, Dir{filepath.Join(home, "Library", "Fonts"), SourceSystem})
		}
	default:
		out = append(out, Dir{"/usr/share/fonts", SourceSystem}, Dir{"/usr/local/share/fonts", SourceSystem})
		if home != "" {
			out = append(out, Dir{filepath.Join(home, ".local", "share", "fonts"), SourceSystem},
				Dir{filepath.Join(home, ".fonts"), SourceSystem})
		}
	}
	return out
}

// IsFontFile reports whether a file name has a font extension.
func IsFontFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".ttf", ".otf", ".ttc", ".otc", ".woff2":
		return true
	}
	return false
}

// parseFile parses one font file (best effort).
func parseFile(path string) []Face {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	faces, err := ParseFont(f, st.Size(), path)
	if err != nil {
		return nil
	}
	return faces
}

var (
	fileCacheMu sync.Mutex
	fileCache   = map[string]FileEntry{}
)

// ParseFileCached parses a font file, caching by (path, size, mtime).
func ParseFileCached(path, source string) (FileEntry, bool) {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return FileEntry{}, false
	}
	fileCacheMu.Lock()
	e, ok := fileCache[path]
	fileCacheMu.Unlock()
	if ok && e.Size == st.Size() && e.MTime == st.ModTime().UnixNano() {
		e.Source = source
		return e, len(e.Faces) > 0
	}
	e = FileEntry{Path: path, Size: st.Size(), MTime: st.ModTime().UnixNano(), Source: source, Faces: parseFile(path)}
	fileCacheMu.Lock()
	fileCache[path] = e
	fileCacheMu.Unlock()
	return e, len(e.Faces) > 0
}

// Index is the local (system + FotoPrix) font index, built in the background.
type Index struct {
	dirs      []Dir
	cacheFile string
	ready     chan struct{}
	once      sync.Once
	mu        sync.RWMutex
	files     []FileEntry
}

// NewIndex creates an index of dirs, cached in cacheFile ("" = no cache).
func NewIndex(dirs []Dir, cacheFile string) *Index {
	return &Index{dirs: dirs, cacheFile: cacheFile, ready: make(chan struct{})}
}

// DefaultCacheFile is os.UserCacheDir()/pliego/fonts-index.json.
func DefaultCacheFile() string {
	d, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "pliego", "fonts-index.json")
}

// Start builds the index in the background (once).
func (ix *Index) Start() {
	ix.once.Do(func() { go ix.build() })
}

// Wait starts the build if needed and waits until it is done or the timeout
// passes. It reports whether the index is ready.
func (ix *Index) Wait(timeout time.Duration) bool {
	ix.Start()
	select {
	case <-ix.ready:
		return true
	case <-time.After(timeout):
		return false
	}
}

func (ix *Index) build() {
	defer close(ix.ready)
	cached := map[string]FileEntry{}
	if ix.cacheFile != "" {
		if data, err := os.ReadFile(ix.cacheFile); err == nil {
			var list []FileEntry
			if json.Unmarshal(data, &list) == nil {
				for _, e := range list {
					cached[e.Path] = e
				}
			}
		}
	}
	var files []FileEntry
	seen := map[string]bool{}
	changed := false
	for _, d := range ix.dirs {
		filepath.WalkDir(d.Path, func(p string, de fs.DirEntry, err error) error {
			if err != nil {
				if de != nil && de.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if de.IsDir() || !IsFontFile(p) || strings.EqualFold(filepath.Ext(p), ".woff2") {
				return nil
			}
			key := strings.ToLower(p)
			if seen[key] {
				return nil
			}
			seen[key] = true
			info, err := de.Info()
			if err != nil {
				return nil
			}
			if c, ok := cached[p]; ok && c.Size == info.Size() && c.MTime == info.ModTime().UnixNano() {
				c.Source = d.Source
				if len(c.Faces) > 0 {
					files = append(files, c)
				}
				return nil
			}
			changed = true
			e := FileEntry{Path: p, Size: info.Size(), MTime: info.ModTime().UnixNano(), Source: d.Source, Faces: parseFile(p)}
			cached[p] = e
			if len(e.Faces) > 0 {
				files = append(files, e)
			}
			return nil
		})
	}
	ix.mu.Lock()
	ix.files = files
	ix.mu.Unlock()
	if ix.cacheFile != "" && (changed || len(cached) != len(seen)) {
		if data, err := json.Marshal(files); err == nil {
			os.MkdirAll(filepath.Dir(ix.cacheFile), 0o755)
			tmp := ix.cacheFile + ".tmp"
			if os.WriteFile(tmp, data, 0o644) == nil {
				os.Rename(tmp, ix.cacheFile)
			}
		}
	}
}

// FaceRef is a face with the file it lives in.
type FaceRef struct {
	Source string
	Path   string // absolute path; "" for embedded fallback faces
	Rel    string // project-relative path for project faces
	Face   Face
	data   []byte // embedded fallback bytes
}

// Lookup returns the local faces that match a family, best match level only.
// Sources are tried in order: system, then FotoPrix.
func (ix *Index) Lookup(family string) []FaceRef {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	for _, src := range []string{SourceSystem, SourceFotoPrix} {
		var refs []FaceRef
		for _, fe := range ix.files {
			if fe.Source != src {
				continue
			}
			for _, f := range fe.Faces {
				refs = append(refs, FaceRef{Source: src, Path: fe.Path, Face: f})
			}
		}
		if m := bestMatches(refs, family); len(m) > 0 {
			return m
		}
	}
	return nil
}

// bestMatches keeps the faces with the best match level, one per (weight, style).
func bestMatches(refs []FaceRef, family string) []FaceRef {
	best := 0
	for _, r := range refs {
		if l := r.Face.matchLevel(family); l > 0 && (best == 0 || l < best) {
			best = l
		}
	}
	if best == 0 {
		return nil
	}
	var out []FaceRef
	seen := map[[2]int]bool{}
	for _, r := range refs {
		if r.Face.matchLevel(family) != best {
			continue
		}
		k := [2]int{r.Face.Weight, map[bool]int{false: 0, true: 1}[r.Face.Italic]}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, r)
	}
	return out
}
