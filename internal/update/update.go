// Package update asks GitHub whether a newer Pliego release exists (docs/desktop.md, "Updates").
//
// One unauthenticated GET of https://api.github.com/repos/<repo>/releases/latest, at most every 12 hours
// (the answer is cached in memory and in <user cache dir>/pliego/update.json, so restarts do not ask again).
// Nothing about the user or their books is sent; the User-Agent is "Pliego/<version>". Pliego never downloads
// or installs anything by itself: the user is shown the release page.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Repo is the GitHub repository releases come from.
const Repo = "jdmasa/pliego"

// TTL is how long an answer is reused; MinForce is the shortest gap between forced checks.
const (
	TTL      = 12 * time.Hour
	MinForce = time.Minute
)

// Info is the result of a check.
type Info struct {
	Current string    `json:"current"`
	Latest  string    `json:"latest"`           // "" = no release published yet
	Newer   bool      `json:"newer"`            // Latest is newer than Current
	URL     string    `json:"url,omitempty"`    // the release page (https://github.com/<repo>/releases/…)
	Name    string    `json:"name,omitempty"`   // the release title
	Checked time.Time `json:"checked,omitzero"` // when GitHub was asked
}

// Checker asks GitHub, caching the answer.
type Checker struct {
	Current   string
	API       string // default https://api.github.com/repos/<Repo>/releases/latest
	CacheFile string // "" = no disk cache
	Client    *http.Client

	mu      sync.Mutex
	cached  *Info
	asked   time.Time
	lastErr error
}

// New returns a checker for version current with the default cache file.
func New(current string) *Checker {
	c := &Checker{Current: current}
	if d, err := os.UserCacheDir(); err == nil {
		c.CacheFile = filepath.Join(d, "pliego", "update.json")
	}
	return c
}

// Check returns the latest release info: the cached answer when it is younger than TTL (unless force), else a
// fresh one from GitHub. force is ignored within MinForce of the last request.
func (c *Checker) Check(ctx context.Context, force bool) (Info, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if c.cached == nil {
		c.cached = c.load()
	}
	if c.cached != nil && (now.Sub(c.cached.Checked) < TTL && !force || now.Sub(c.asked) < MinForce) {
		return c.with(*c.cached), nil
	}
	if c.cached == nil && now.Sub(c.asked) < MinForce { // the last try failed a moment ago
		return Info{Current: c.Current}, c.lastErr
	}
	c.asked = now
	info, err := c.fetch(ctx)
	c.lastErr = err
	if err != nil {
		if c.cached != nil {
			return c.with(*c.cached), err
		}
		return Info{Current: c.Current}, err
	}
	info.Checked = now
	c.cached = &info
	c.save(info)
	return c.with(info), nil
}

// with fills Current and Newer for this build (a cached answer may come from an older version).
func (c *Checker) with(i Info) Info {
	i.Current = c.Current
	i.Newer = i.Latest != "" && Newer(i.Latest, c.Current)
	return i
}

var releasePage = regexp.MustCompile(`^https://github\.com/` + regexp.QuoteMeta(Repo) + `/releases/`)

func (c *Checker) fetch(ctx context.Context) (Info, error) {
	api := c.API
	if api == "" {
		api = "https://api.github.com/repos/" + Repo + "/releases/latest"
	}
	cl := c.Client
	if cl == nil {
		cl = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api, nil)
	if err != nil {
		return Info{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Pliego/"+c.Current)
	res, err := cl.Do(req)
	if err != nil {
		return Info{}, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound { // no release yet
		return Info{}, nil
	}
	if res.StatusCode != http.StatusOK {
		return Info{}, fmt.Errorf("GitHub answered %s", res.Status)
	}
	var rel struct {
		Tag        string `json:"tag_name"`
		Name       string `json:"name"`
		URL        string `json:"html_url"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&rel); err != nil {
		return Info{}, err
	}
	v := strings.TrimPrefix(rel.Tag, "v")
	if rel.Draft || rel.Prerelease || parse(v) == nil {
		return Info{}, nil
	}
	if !releasePage.MatchString(rel.URL) {
		return Info{}, errors.New("unexpected release URL")
	}
	name := rel.Name
	if len(name) > 200 {
		name = name[:200]
	}
	return Info{Latest: v, URL: rel.URL, Name: name}, nil
}

func (c *Checker) load() *Info {
	if c.CacheFile == "" {
		return nil
	}
	b, err := os.ReadFile(c.CacheFile)
	if err != nil {
		return nil
	}
	var i Info
	if json.Unmarshal(b, &i) != nil || i.Checked.IsZero() || i.Checked.After(time.Now()) {
		return nil
	}
	if i.URL != "" && !releasePage.MatchString(i.URL) {
		return nil
	}
	return &i
}

func (c *Checker) save(i Info) {
	if c.CacheFile == "" {
		return
	}
	if os.MkdirAll(filepath.Dir(c.CacheFile), 0o755) != nil {
		return
	}
	b, _ := json.Marshal(i)
	tmp := c.CacheFile + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		os.Rename(tmp, c.CacheFile)
	}
}

// parse reads "1.2.3" (an optional leading "v"); nil when it is not three numbers.
func parse(v string) []int {
	p := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(p) != 3 {
		return nil
	}
	out := make([]int, 3)
	for i, s := range p {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return nil
		}
		out[i] = n
	}
	return out
}

// Newer reports whether version a is newer than b ("1.10.0" > "1.9.3"). A version that is not x.y.z is never
// newer, and any release is newer than a build whose version is not x.y.z.
func Newer(a, b string) bool {
	pa, pb := parse(a), parse(b)
	if pa == nil {
		return false
	}
	if pb == nil {
		return true
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}
