package dbhost

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// Registry is the dbmap: which panel account owns which prefixed database
// and user. JSON file with atomic replace; the reference keeps this in
// /var/cpanel/databases — sifruno keeps it in the panel state dir.
type Registry struct {
	path string
	mu   sync.Mutex
	data registryData
}

type registryData struct {
	Databases map[string]Database `json:"databases"`
	Users     map[string]User     `json:"users"`
	// Hosts lists per-account remote MySQL access hosts (batch 2).
	Hosts map[string][]string `json:"hosts,omitempty"`
}

func OpenRegistry(path string) (*Registry, error) {
	r := &Registry{path: path, data: registryData{
		Databases: map[string]Database{}, Users: map[string]User{},
	}}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &r.data); err != nil {
		return nil, err
	}
	if r.data.Databases == nil {
		r.data.Databases = map[string]Database{}
	}
	if r.data.Users == nil {
		r.data.Users = map[string]User{}
	}
	if r.data.Hosts == nil {
		r.data.Hosts = map[string][]string{}
	}
	return r, nil
}

func (r *Registry) flush() error {
	if err := os.MkdirAll(filepath.Dir(r.path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(r.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.path)
}

func (r *Registry) putDatabase(d Database) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	// The last fence: no write moves an entry to another account.
	if have, ok := r.data.Databases[d.Name]; ok && have.Owner != d.Owner {
		return errors.New("access denied: " + d.Name + " belongs to another account")
	}
	r.data.Databases[d.Name] = d
	return r.flush()
}

func (r *Registry) dropDatabase(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.data.Databases, name)
	return r.flush()
}

func (r *Registry) putUser(u User) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if have, ok := r.data.Users[u.Name]; ok && have.Owner != u.Owner {
		return errors.New("access denied: " + u.Name + " belongs to another account")
	}
	r.data.Users[u.Name] = u
	return r.flush()
}

// markLimitChecked records that these users' connection limits were looked
// at. A user removed or given to another account meanwhile is left out.
func (r *Registry) markLimitChecked(users []User) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	changed := false
	for _, u := range users {
		if now, ok := r.data.Users[u.Name]; ok && now.Owner == u.Owner && !now.LimitChecked {
			now.LimitChecked = true
			r.data.Users[u.Name] = now
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return r.flush()
}

func (r *Registry) dropUser(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.data.Users, name)
	return r.flush()
}

func (r *Registry) databases(owner string) []Database {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []Database{}
	for _, d := range r.data.Databases {
		if owner == "" || d.Owner == owner {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *Registry) users(owner string) []User {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []User{}
	for _, u := range r.data.Users {
		if owner == "" || u.Owner == owner {
			out = append(out, u)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *Registry) putHost(owner, host string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.data.Hosts == nil {
		r.data.Hosts = map[string][]string{}
	}
	for _, h := range r.data.Hosts[owner] {
		if h == host {
			return nil
		}
	}
	r.data.Hosts[owner] = append(r.data.Hosts[owner], host)
	sort.Strings(r.data.Hosts[owner])
	return r.flush()
}

func (r *Registry) dropHost(owner, host string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := r.data.Hosts[owner]
	out := list[:0]
	for _, h := range list {
		if h != host {
			out = append(out, h)
		}
	}
	if len(out) == 0 {
		delete(r.data.Hosts, owner)
	} else {
		r.data.Hosts[owner] = out
	}
	return r.flush()
}

func (r *Registry) hosts(owner string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := append([]string{}, r.data.Hosts[owner]...)
	sort.Strings(out)
	return out
}

// ownerOf is the owner of the "database" or the "user" with this name.
func (r *Registry) ownerOf(kind, name string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if kind == "database" {
		d, ok := r.data.Databases[name]
		return d.Owner, ok
	}
	u, ok := r.data.Users[name]
	return u.Owner, ok
}
