package librephotos

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Accounts keeps the LibrePhotos sign-ins of this Pliego process, one per
// server base URL. Tokens live in memory. With "stay signed in" the refresh
// token (never the password, never the access token) is also written to
// <Dir>/librephotos.json (owner-only file), so the next start can renew the
// sign-in. Nothing is ever written into a book folder or a log.
type Accounts struct {
	// Dir is the folder of librephotos.json ("" = never written, e.g. server
	// mode or tests).
	Dir string

	mu     sync.Mutex
	loaded bool
	m      map[string]*Account
}

// Account is one sign-in.
type Account struct {
	Username string
	Access   string // "" until renewed after a restart
	Refresh  string
	Remember bool
}

// FileName is the file under Dir that holds remembered sign-ins.
const FileName = "librephotos.json"

type savedFile struct {
	Accounts []savedAccount `json:"accounts"`
}

type savedAccount struct {
	Server   string `json:"server"`
	Username string `json:"username"`
	Refresh  string `json:"refresh"`
}

// DefaultDir is os.UserConfigDir()/pliego ("" when there is none).
func DefaultDir() string {
	d, err := os.UserConfigDir()
	if err != nil || d == "" {
		return ""
	}
	return filepath.Join(d, "pliego")
}

func (a *Accounts) load() {
	if a.loaded {
		return
	}
	a.loaded = true
	a.m = map[string]*Account{}
	if a.Dir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(a.Dir, FileName))
	if err != nil || len(data) > 1<<20 {
		return
	}
	var f savedFile
	if json.Unmarshal(data, &f) != nil {
		return
	}
	for _, s := range f.Accounts {
		if s.Server != "" && s.Refresh != "" {
			a.m[strings.ToLower(s.Server)] = &Account{Username: s.Username, Refresh: s.Refresh, Remember: true}
		}
	}
}

// save writes the remembered accounts. a.mu held. Errors are ignored: the
// sign-in still works for this session.
func (a *Accounts) save() {
	if a.Dir == "" {
		return
	}
	f := savedFile{Accounts: []savedAccount{}}
	for server, acc := range a.m {
		if acc.Remember && acc.Refresh != "" {
			f.Accounts = append(f.Accounts, savedAccount{Server: server, Username: acc.Username, Refresh: acc.Refresh})
		}
	}
	file := filepath.Join(a.Dir, FileName)
	if len(f.Accounts) == 0 {
		os.Remove(file)
		return
	}
	data, _ := json.MarshalIndent(f, "", "  ")
	if os.MkdirAll(a.Dir, 0o700) != nil {
		return
	}
	tmp, err := os.CreateTemp(a.Dir, ".librephotos-*.tmp")
	if err != nil {
		return
	}
	name := tmp.Name()
	tmp.Chmod(0o600)
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(name, file) != nil {
		os.Remove(name)
	}
}

// Get returns a copy of the sign-in for server, if any.
func (a *Accounts) Get(server string) (Account, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.load()
	acc, ok := a.m[strings.ToLower(server)]
	if !ok {
		return Account{}, false
	}
	return *acc, true
}

// Set stores a sign-in (after sign-in or a token renewal).
func (a *Accounts) Set(server string, acc Account) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.load()
	key := strings.ToLower(server)
	old := a.m[key]
	a.m[key] = &acc
	if acc.Remember || (old != nil && old.Remember) {
		a.save()
	}
}

// Forget removes a sign-in (sign out, or a refused refresh token).
func (a *Accounts) Forget(server string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.load()
	key := strings.ToLower(server)
	old, ok := a.m[key]
	delete(a.m, key)
	if ok && old.Remember {
		a.save()
	}
}
