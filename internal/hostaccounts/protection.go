package hostaccounts

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"sifruno/internal/htaccess"
	"sifruno/internal/olsweb"
	"sifruno/internal/sitefiles"
)

// A website's protection is what a person sets on its Protection page: the
// folders that ask for a user name and a password, and the addresses the
// website refuses (olsweb/protect.go). It stands beside the access rules of
// the website's own files, which it never changes: the ones a move converted
// (folders.go) and the ones its .htaccess files hold now (access.go).
//
// The broker keeps it in the account's record, never in the website's files,
// journals each change as one operation like the PHP settings, and has
// OpenLiteSpeed test the config before it counts. A password is hashed here
// with bcrypt and kept as the hash alone: in the record, and in a user file
// of root's in olsweb.RealmRoot that the web server user may read. It is in no
// log, error, journal row or answer. Each folder's file is named after its
// content (olsweb.OwnRealmFile), so a change writes a new file beside the one
// in use, and the old one goes once the config names the new one.

// The changes a person can make, one at a time.
const (
	ProtectFolder     = "protect_folder"
	AddFolderUser     = "add_user"
	SetFolderPassword = "set_password"
	RemoveFolderUser  = "remove_user"
	UnprotectFolder   = "unprotect_folder"
	BlockAddress      = "block_address"
	UnblockAddress    = "unblock_address"
)

const (
	// MaxProtectedUsers bounds the users of all of a website's protected
	// folders together.
	MaxProtectedUsers = 64
	// MinFolderPassword and MaxFolderPassword bound a folder's password.
	// bcrypt reads 72 bytes.
	MinFolderPassword = 8
	MaxFolderPassword = 72
	// MaxBlockedNote bounds the note of a blocked address.
	MaxBlockedNote = 80
	// folderPasswordCost is bcrypt's: a check takes about 16 ms of a core.
	// OpenLiteSpeed checks a password in the process that serves every
	// website's requests and remembers a right one, so each step up doubles
	// what a stream of wrong ones costs every website here. A step down would
	// halve what it costs to guess a password from a hash that got out, and 8
	// is the least for that.
	folderPasswordCost = 8
	// maxProtectionBytes bounds a set as the record holds it, quoted inside
	// the record. The largest allowed set, each note full of characters JSON
	// writes as six, fits (TestLargestProtectionFitsTheRecord).
	maxProtectionBytes = 72 << 10
	// folderCheckTimeout bounds the look at the folder before it is protected.
	folderCheckTimeout = 15 * time.Second
)

// WholeWebsite is the Folder of a website that asks for a password
// everywhere, its certificate challenge apart, as the previews of pull
// requests do. ProtectedFolderPath never makes it, so nobody can type it.
const WholeWebsite = olsweb.WholeSite

// ProtectionInput is one change. Folder is WholeWebsite or a path
// ProtectedFolderPath made, Address a network BlockedNetwork made; each change
// takes the fields it needs and no other.
type ProtectionInput struct {
	Change           string `json:"change"`
	Folder           string `json:"folder,omitempty"`
	User             string `json:"user,omitempty"`
	Password         string `json:"password,omitempty"`
	Address          string `json:"address,omitempty"`
	Note             string `json:"note,omitempty"`
	ExpectedRevision uint64 `json:"expected_revision"`
	Reason           string `json:"reason"`
}

// ProtectionProblem is one field of a change that cannot be used, and what
// it must be. It never repeats a password.
type ProtectionProblem struct {
	Field   string
	Message string
}

// ProtectedFolder is one folder that asks for a password.
type ProtectedFolder struct {
	Path  string   `json:"path"`
	Users []string `json:"users"`
}

// BlockedNetwork is one address, as a /32, or network the website refuses.
type BlockedNetwork struct {
	Address string `json:"address"`
	Note    string `json:"note,omitempty"`
}

// FileRule is an access rule that came with the website's own files, which
// this page shows and does not change. Source is "move" for one a move
// converted from the old server's files and "htaccess" for one of a .htaccess
// file the website has now, which File names.
type FileRule struct {
	Path   string `json:"path"`
	Rule   string `json:"rule"`
	Source string `json:"source"`
	File   string `json:"file,omitempty"`
}

// ProtectionView is a website's protection. Container says that an app in a
// container answers for the website, so its folders are not reached and their
// passwords are not asked; its blocked addresses hold. The numbers left count
// what can still be added.
type ProtectionView struct {
	AccountID   string            `json:"account_id"`
	Revision    uint64            `json:"revision"`
	Folders     []ProtectedFolder `json:"folders"`
	Blocked     []BlockedNetwork  `json:"blocked"`
	FileRules   []FileRule        `json:"file_rules"`
	Container   bool              `json:"container"`
	FoldersLeft int               `json:"folders_left"`
	UsersLeft   int               `json:"users_left"`
	BlockedLeft int               `json:"blocked_left"`
}

// ProtectionService reads and changes a website's protection. It is
// implemented by the client; the broker serves it from its store.
type ProtectionService interface {
	Protection(ctx context.Context, id string) (ProtectionView, error)
	ChangeProtection(ctx context.Context, id string, in ProtectionInput, actor string) (Account, error)
}

// Why a change that is well formed cannot be made on this website.
const (
	RefusedNoFolder      = "no_folder"       // the website has no folder there
	RefusedFolderLink    = "folder_link"     // the path is, or goes through, a link
	RefusedNotFolder     = "not_a_folder"    // it is a file
	RefusedFolderLocked  = "folder_locked"   // the website's own user may not open it
	RefusedProtected     = "protected"       // it is protected already
	RefusedInside        = "inside"          // it lies in the protected folder At
	RefusedAround        = "around"          // the protected folder At lies in it
	RefusedClosed        = "closed"          // a rule of the website's files closes At to everyone
	RefusedFoldersFull   = "folders_full"    // no folder more
	RefusedUsersFull     = "users_full"      // no user more
	RefusedNotProtected  = "not_protected"   // the folder is not protected (any more)
	RefusedUserTaken     = "user_taken"      // the folder has a user of that name
	RefusedNoUser        = "no_user"         // it has none of that name (any more)
	RefusedLastUser      = "last_user"       // it would be left without one
	RefusedContainer     = "container"       // an app in a container answers
	RefusedServerAddress = "server_address"  // the network holds the server's address At
	RefusedBlocked       = "already_blocked" // the blocked network At holds it
	RefusedNotBlocked    = "not_blocked"     // it is not blocked (any more)
	RefusedBlockedFull   = "blocked_full"    // no address more
)

var protectionRefusals = []string{RefusedNoFolder, RefusedFolderLink, RefusedNotFolder, RefusedFolderLocked, RefusedProtected, RefusedInside, RefusedAround,
	RefusedClosed, RefusedFoldersFull, RefusedUsersFull, RefusedNotProtected, RefusedUserTaken, RefusedNoUser, RefusedLastUser, RefusedContainer,
	RefusedServerAddress, RefusedBlocked, RefusedNotBlocked, RefusedBlockedFull}

// ErrProtectionRefused is what every ProtectionError is.
var ErrProtectionRefused = errors.New("the website's protection cannot be changed this way")

// ProtectionError says why a change was refused before anything changed. At is
// the folder, network or address the reason speaks of, or "".
type ProtectionError struct{ Code, At string }

func (e *ProtectionError) Error() string        { return "protection refused: " + e.Code }
func (e *ProtectionError) Is(target error) bool { return target == ErrProtectionRefused }

func refused(code, at string) error { return &ProtectionError{Code: code, At: at} }

// readProtectionError is the error a broker's answer names, or nil for one
// this client does not know.
func readProtectionError(code, at string) error {
	if !slices.Contains(protectionRefusals, code) || at != "" && !validText(at, 256) {
		return nil
	}
	return refused(code, at)
}

// ---- What a person may write -------------------------------------------------

// ProtectedFolderPath is the folder a person typed as the address of a folder
// of the website, "/members/", or the reason it cannot be one. It is the one
// place that decides: the slashes around it may be left out, and everything
// that could stand for another path is refused, not repaired.
func ProtectedFolderPath(typed string) (path, problem string) {
	name := strings.TrimSpace(typed)
	switch {
	case name == "":
		return "", "Write the folder's name, such as members or shop/private."
	case strings.Trim(name, "/") == "":
		return "", "This is the whole website. Name a folder in it, such as members."
	case strings.Contains(name, "://"):
		return "", "Write only the folder, such as members, without the website's address."
	case strings.Contains(name, `\`):
		return "", "Write / between two folder names."
	case strings.Contains(name, "//"):
		return "", "Write one / between two folder names."
	case strings.Contains(name, "%"):
		return "", "Write the folder's name as it is on the server, without % codes."
	}
	path = "/" + strings.Trim(name, "/") + "/"
	for _, part := range strings.Split(strings.Trim(path, "/"), "/") {
		switch {
		case part == "." || part == "..":
			return "", "Write the folder's full path in the website, without . or .. in it."
		case strings.HasPrefix(part, "."):
			return "", "A folder whose name starts with a dot cannot be protected here. The website does not show such folders, except the one for certificates, which must stay open."
		}
	}
	if !olsweb.ValidFolderPath(path) {
		return "", "The path can hold letters, digits and . _ @ ~ - and at most 200 characters. Rename the folder in Files if its name has others."
	}
	return path, ""
}

// BlockedNetworkOf is the address or network a person typed as a canonical
// IPv4 network, "203.0.113.7/32", or the reason it cannot be one.
func BlockedNetworkOf(typed string) (network, problem string) {
	const form = "Write one address, such as 203.0.113.7, or a network, such as 203.0.113.0/24."
	name := strings.TrimSpace(typed)
	if name == "" {
		return "", form
	}
	if a, _, _ := strings.Cut(name, "/"); strings.Contains(a, ":") {
		return "", "This is an IPv6 address, and only IPv4 addresses can be blocked here. A visitor who comes through Cloudflare over IPv6 can be blocked at Cloudflare."
	}
	p, err := netip.ParsePrefix(name)
	if a, e := netip.ParseAddr(name); e == nil {
		p, err = netip.PrefixFrom(a, 32), nil
	}
	switch {
	case err != nil:
		return "", form
	case p.Bits() == 0:
		return "", "This is every address there is, so nobody could open the website. To close it, suspend it."
	case p.Bits() < olsweb.MinBlockedBits:
		return "", fmt.Sprintf("This network is too large. The largest that can be blocked ends in /%d.", olsweb.MinBlockedBits)
	case p != p.Masked():
		return "", fmt.Sprintf("%s is not the start of a network of that size. Write %s for the network, or %s for the one address.", p.Addr(), p.Masked(), p.Addr())
	}
	return p.String(), ""
}

var folderUser = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

func folderPasswordProblem(password string) string {
	switch {
	case len(password) < MinFolderPassword || len(password) > MaxFolderPassword:
		return fmt.Sprintf("Use %d to %d characters.", MinFolderPassword, MaxFolderPassword)
	case strings.ContainsFunc(password, func(r rune) bool { return r < ' ' || r > '~' }):
		return "Use the letters A to Z, digits and the signs of an English keyboard. Browsers do not agree on how to send others."
	case strings.TrimSpace(password) != password:
		return "A password cannot start or end with a space: the web server drops it."
	}
	return ""
}

// CheckProtectionInput finds what of a change cannot be used, whatever the
// website, each field once. Folder and Address are checked as
// ProtectedFolderPath and BlockedNetworkOf made them.
func CheckProtectionInput(in ProtectionInput) []ProtectionProblem {
	problems := []ProtectionProblem{}
	add := func(field, message string) {
		problems = append(problems, ProtectionProblem{Field: field, Message: message})
	}
	folder, user, password, address, note := false, false, false, false, false
	switch in.Change {
	case ProtectFolder, AddFolderUser, SetFolderPassword:
		folder, user, password = true, true, true
	case RemoveFolderUser:
		folder, user = true, true
	case UnprotectFolder:
		folder = true
	case BlockAddress:
		address, note = true, true
	case UnblockAddress:
		address = true
	default:
		add("change", "This is not a change this page can make.")
		return problems
	}
	unused := "This change does not take it."
	if path, problem := ProtectedFolderPath(in.Folder); folder && in.Folder != WholeWebsite && (problem != "" || path != in.Folder) {
		add("folder", cmp.Or(problem, "Write the folder as "+path+"."))
	} else if !folder && in.Folder != "" {
		add("folder", unused)
	}
	if user && !folderUser.MatchString(in.User) {
		add("user", "Use 1 to 64 letters, digits and . _ @ - without spaces.")
	} else if !user && in.User != "" {
		add("user", unused)
	}
	if problem := folderPasswordProblem(in.Password); password && problem != "" {
		add("password", problem)
	} else if !password && in.Password != "" {
		add("password", unused)
	}
	if network, problem := BlockedNetworkOf(in.Address); address && (problem != "" || network != in.Address) {
		add("address", cmp.Or(problem, "Write the address as "+network+"."))
	} else if !address && in.Address != "" {
		add("address", unused)
	}
	if in.Note != "" && !note {
		add("note", unused)
	} else if in.Note != "" && !validText(in.Note, MaxBlockedNote) {
		add("note", fmt.Sprintf("Use at most %d characters, without line breaks.", MaxBlockedNote))
	}
	return problems
}

func validProtectionInput(in ProtectionInput, actor string) bool {
	return len(CheckProtectionInput(in)) == 0 && in.ExpectedRevision != 0 && validText(in.Reason, 500) && validText(actor, 120)
}

// ---- What the record holds ---------------------------------------------------

// siteProtection is a record's set: the folders sorted by path, their users
// by name, and the blocked networks sorted as text, as olsweb takes them.
// The canonical JSON is a string in the record, as the PHP settings are.
type siteProtection struct {
	Folders []storedFolder   `json:"folders,omitempty"`
	Blocked []BlockedNetwork `json:"blocked,omitempty"`
}

type storedFolder struct {
	Path  string       `json:"path"`
	Users []storedUser `json:"users"`
}

type storedUser struct {
	Name string `json:"name"`
	Hash string `json:"hash"`
}

var (
	protectionDigestPattern = regexp.MustCompile(`^protection=[0-9a-f]{64}$`)
	folderHash              = regexp.MustCompile(`^\$2b\$(0[4-9]|1[0-2])\$[./A-Za-z0-9]{53}$`)
)

// hashFolderPassword is a password as a user file holds it. Go writes the
// prefix $2a$; $2b$ names the same algorithm for a password of at most 72
// bytes, and is a prefix htaccess.NormalizeUserFile lets in.
func hashFolderPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), folderPasswordCost)
	rest, ok := bytes.CutPrefix(hash, []byte("$2a$"))
	if err != nil || !ok {
		return "", ErrUnavailable
	}
	return "$2b$" + string(rest), nil
}

func (p siteProtection) users() (n int) {
	for _, f := range p.Folders {
		n += len(f.Users)
	}
	return n
}

// names are the folders and their users, without what the users sign in with.
func (p siteProtection) names() []ProtectedFolder {
	out := []ProtectedFolder{}
	for _, f := range p.Folders {
		folder := ProtectedFolder{Path: f.Path, Users: []string{}}
		for _, u := range f.Users {
			folder.Users = append(folder.Users, u.Name)
		}
		out = append(out, folder)
	}
	return out
}

func encodeProtection(p siteProtection) string {
	if len(p.Folders) == 0 && len(p.Blocked) == 0 {
		return ""
	}
	b, err := json.Marshal(p)
	if err != nil {
		return ""
	}
	return string(b)
}

// decodeProtection reads a record's set, which must be canonical and keep
// every rule a change is checked by.
func decodeProtection(encoded string) (siteProtection, bool) {
	if encoded == "" {
		return siteProtection{}, true
	}
	if quoted, err := json.Marshal(encoded); err != nil || len(quoted) > maxProtectionBytes {
		return siteProtection{}, false
	}
	var p siteProtection
	d := json.NewDecoder(strings.NewReader(encoded))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || encodeProtection(p) != encoded || p.users() > MaxProtectedUsers {
		return siteProtection{}, false
	}
	for _, f := range p.Folders {
		if len(f.Users) == 0 {
			return siteProtection{}, false
		}
		for i, u := range f.Users {
			if !folderUser.MatchString(u.Name) || !folderHash.MatchString(u.Hash) || i > 0 && f.Users[i-1].Name >= u.Name {
				return siteProtection{}, false
			}
		}
	}
	networks := make([]string, len(p.Blocked))
	for i, b := range p.Blocked {
		if b.Note != "" && !validText(b.Note, MaxBlockedNote) {
			return siteProtection{}, false
		}
		networks[i] = b.Address
	}
	return p, olsweb.CheckBlocked(networks) == nil
}

// validStoredProtection checks a recorded set for the account's site.
func validStoredProtection(id, encoded string) bool {
	p, ok := decodeProtection(encoded)
	if !ok || !idPattern.MatchString(id) {
		return false
	}
	folders, _ := p.render(siteName(id))
	return olsweb.CheckProtected(siteName(id), nil, folders) == nil
}

// protectionDigest is the journal target of a protection operation.
func protectionDigest(encoded string) string {
	sum := sha256.Sum256([]byte(encoded))
	return "protection=" + hex.EncodeToString(sum[:])
}

// version is the version a record is stored with: 2 with a protection set or
// one being installed, otherwise 1. A release that takes version 1 only
// refuses such a record, so none that cannot keep the set serves the website
// without it. What a later release adds that must not be left out takes the
// next number, which this one refuses.
func (r record) version() int {
	if r.Protection != "" || r.ProtectionNext != "" {
		return 2
	}
	return 1
}

// recordOwnProtection is the set a record's website is rendered with: the one
// an unfinished protection operation installs, or the recorded one. records()
// has checked both.
func recordOwnProtection(r record) siteProtection {
	encoded := r.Protection
	if r.Pending != nil && r.Pending.Action == "protection" {
		encoded = r.ProtectionNext
	}
	p, _ := decodeProtection(encoded)
	return p
}

// render is the set as olsweb takes it, and the user files it names.
func (p siteProtection) render(site string) ([]olsweb.ProtectedFolder, map[string][]byte) {
	var folders []olsweb.ProtectedFolder
	files := map[string][]byte{}
	for _, f := range p.Folders {
		var users bytes.Buffer
		for _, u := range f.Users {
			users.WriteString(u.Name + ":" + u.Hash + "\n")
		}
		path := olsweb.OwnRealmFile(site, f.Path, users.Bytes())
		folders = append(folders, olsweb.ProtectedFolder{Path: f.Path, UserFile: path})
		files[path] = users.Bytes()
	}
	return folders, files
}

func (p siteProtection) blocked() []string {
	var out []string
	for _, b := range p.Blocked {
		out = append(out, b.Address)
	}
	return out
}

// changed is the set after one change whose fields were checked, with hash
// for its password. rules are the folders the website's own files have rules
// for. The set itself is not changed.
func (p siteProtection) changed(in ProtectionInput, hash string, rules []olsweb.Folder) (siteProtection, error) {
	p.Folders, p.Blocked = slices.Clone(p.Folders), slices.Clone(p.Blocked)
	byPath := func(f storedFolder, path string) int { return strings.Compare(f.Path, path) }
	byName := func(u storedUser, name string) int { return strings.Compare(u.Name, name) }
	byAddress := func(b BlockedNetwork, address string) int { return strings.Compare(b.Address, address) }
	switch in.Change {
	case ProtectFolder:
		at, there := slices.BinarySearchFunc(p.Folders, in.Folder, byPath)
		if there {
			return p, refused(RefusedProtected, in.Folder)
		}
		for _, f := range p.Folders {
			if strings.HasPrefix(in.Folder, f.Path) {
				return p, refused(RefusedInside, f.Path)
			}
			if strings.HasPrefix(f.Path, in.Folder) {
				return p, refused(RefusedAround, f.Path)
			}
		}
		for _, f := range rules {
			if f.Hosts == olsweb.HostsNone && strings.HasPrefix(in.Folder, f.Path) {
				return p, refused(RefusedClosed, f.Path)
			}
		}
		if len(rules)+len(p.Folders) >= olsweb.MaxFoldersPerSite {
			return p, refused(RefusedFoldersFull, "")
		}
		if p.users() >= MaxProtectedUsers {
			return p, refused(RefusedUsersFull, "")
		}
		p.Folders = slices.Insert(p.Folders, at, storedFolder{Path: in.Folder, Users: []storedUser{{Name: in.User, Hash: hash}}})
	case AddFolderUser, SetFolderPassword, RemoveFolderUser, UnprotectFolder:
		at, there := slices.BinarySearchFunc(p.Folders, in.Folder, byPath)
		if !there {
			return p, refused(RefusedNotProtected, in.Folder)
		}
		if in.Change == UnprotectFolder {
			p.Folders = slices.Delete(p.Folders, at, at+1)
			break
		}
		users := slices.Clone(p.Folders[at].Users)
		i, known := slices.BinarySearchFunc(users, in.User, byName)
		switch {
		case in.Change == AddFolderUser && known:
			return p, refused(RefusedUserTaken, in.User)
		case in.Change == AddFolderUser && p.users() >= MaxProtectedUsers:
			return p, refused(RefusedUsersFull, "")
		case in.Change == AddFolderUser:
			users = slices.Insert(users, i, storedUser{Name: in.User, Hash: hash})
		case !known:
			return p, refused(RefusedNoUser, in.User)
		case in.Change == SetFolderPassword:
			users[i].Hash = hash
		case len(users) == 1:
			return p, refused(RefusedLastUser, in.User)
		default:
			users = slices.Delete(users, i, i+1)
		}
		p.Folders[at].Users = users
	case BlockAddress:
		network, err := netip.ParsePrefix(in.Address)
		if err != nil {
			return p, ErrInvalid
		}
		for _, b := range p.Blocked {
			if old, e := netip.ParsePrefix(b.Address); e == nil && old.Bits() <= network.Bits() && old.Contains(network.Addr()) {
				return p, refused(RefusedBlocked, b.Address)
			}
		}
		if len(p.Blocked) >= olsweb.MaxBlockedNetworks {
			return p, refused(RefusedBlockedFull, "")
		}
		at, _ := slices.BinarySearchFunc(p.Blocked, in.Address, byAddress)
		p.Blocked = slices.Insert(p.Blocked, at, BlockedNetwork{Address: in.Address, Note: in.Note})
	case UnblockAddress:
		at, there := slices.BinarySearchFunc(p.Blocked, in.Address, byAddress)
		if !there {
			return p, refused(RefusedNotBlocked, in.Address)
		}
		p.Blocked = slices.Delete(p.Blocked, at, at+1)
	}
	return p, nil
}

// ---- The broker's part ---------------------------------------------------------

// fileFolders are the folders the website's own files have rules for, as its
// config carries them, and the .htaccess each of today's came from.
func (s *store) fileFolders(r record) (folders []olsweb.Folder, from map[string]string) {
	folders, from = recordProtection(r).Folders, map[string]string{}
	if checked, ok := s.access[r.Account.ID]; ok && checked.Public == r.Ownership.Public {
		var added []htaccess.FolderRule
		folders, added, _ = accessFolders(siteName(r.Account.ID), folders, checked.Rules, len(recordOwnProtection(r).Folders))
		for _, rule := range added {
			from[rule.Path] = rule.File
		}
	}
	return folders, from
}

func (s *store) inContainer(id string) bool {
	app, has := s.apps[id]
	return has && app.serves()
}

// protection reads a website's protection.
func (s *store) protection(ctx context.Context, id string) (ProtectionView, error) {
	if snapshotReentry(ctx, s) {
		return ProtectionView{}, ErrConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx == nil || !idPattern.MatchString(id) {
		return ProtectionView{}, ErrInvalid
	}
	if s.healthy() != nil {
		return ProtectionView{}, ErrUnavailable
	}
	if err := s.refreshed(ctx); err != nil {
		return ProtectionView{}, err
	}
	items, err := s.records()
	if err != nil {
		return ProtectionView{}, err
	}
	index := slices.IndexFunc(items, func(r record) bool { return r.Account.ID == id })
	if index < 0 {
		return ProtectionView{}, ErrNotFound
	}
	r := items[index]
	p := recordOwnProtection(r)
	rules, from := s.fileFolders(r)
	v := ProtectionView{AccountID: id, Revision: r.Account.Revision, Folders: p.names(), Blocked: slices.Clone(p.Blocked), FileRules: []FileRule{}, Container: s.inContainer(id),
		FoldersLeft: olsweb.MaxFoldersPerSite - len(rules) - len(p.Folders), UsersLeft: MaxProtectedUsers - p.users(), BlockedLeft: olsweb.MaxBlockedNetworks - len(p.Blocked)}
	if v.Blocked == nil {
		v.Blocked = []BlockedNetwork{}
	}
	slices.SortFunc(v.Blocked, func(a, b BlockedNetwork) int {
		x, _ := netip.ParsePrefix(a.Address)
		y, _ := netip.ParsePrefix(b.Address)
		return cmp.Or(x.Addr().Compare(y.Addr()), cmp.Compare(x.Bits(), y.Bits()))
	})
	for _, f := range rules {
		rule := FileRule{Path: f.Path, Rule: folderText(f), Source: "move"}
		if f.Realm != nil && slices.ContainsFunc(p.Folders, func(own storedFolder) bool { return own.Path == f.Path }) {
			rule.Rule += "; the password set on this page counts instead"
		}
		if file, now := from[f.Path]; now {
			rule.Source, rule.File = "htaccess", "public_html/"+file
		}
		v.FileRules = append(v.FileRules, rule)
	}
	return v, nil
}

// folderText says what a folder's rule is, as a move reports it.
func folderText(f olsweb.Folder) string {
	rule := htaccess.FolderRule{Path: f.Path, Hosts: htaccess.Hosts{Kind: htaccess.HostKind(f.Hosts), Networks: f.Networks}, Allow: f.Allow}
	if f.Realm != nil {
		rule.Realm = &htaccess.Realm{Name: f.Realm.Name, Users: f.Realm.Users}
	}
	if f.Deny != nil {
		rule.Deny = &htaccess.Names{Exact: f.Deny.Names, Endings: f.Deny.Endings}
	}
	return ruleText(rule)
}

// lookAtFolder refuses a path the website has no folder of its own at. An
// address a program only makes up, as WordPress does for its pages, has
// others that show the same page (/?page_id=7), so a password on it would
// keep nobody out. The site helper looks, as the website's own user, and
// goes through no link; that the folder goes away afterwards opens nothing.
func (s *store) lookAtFolder(ctx context.Context, id, path string) error {
	r, release, err := s.fileReady(ctx, id, true)
	if err != nil {
		return err
	}
	defer release()
	look, cancel := context.WithTimeout(ctx, folderCheckTimeout)
	defer cancel()
	_, err = s.askHelper(look, r, sitefiles.Request{Op: sitefiles.OpList, Path: strings.TrimSuffix("public_html/"+strings.Trim(path, "/"), "/")}, nil, nil)
	var failed *FileError
	if !errors.As(err, &failed) {
		return err
	}
	switch failed.Code {
	case sitefiles.ErrNotFound:
		return refused(RefusedNoFolder, path)
	case sitefiles.ErrIsLink:
		return refused(RefusedFolderLink, path)
	case sitefiles.ErrNotAFolder, sitefiles.ErrNotAFile:
		return refused(RefusedNotFolder, path)
	case sitefiles.ErrPermission:
		return refused(RefusedFolderLocked, path)
	}
	return ErrUnavailable
}

// loopback is never blocked: nothing but this server asks from it.
var loopback = netip.MustParsePrefix("127.0.0.0/8")

// serverAddress finds an address of this server in a network. A website that
// refused it would refuse the jobs and programs here that open their own
// website, WordPress's among them.
func (s *store) serverAddress(network netip.Prefix) (string, error) {
	if network.Overlaps(loopback) {
		return "127.0.0.1", nil
	}
	read := s.interfaces
	if read == nil {
		read = net.InterfaceAddrs
	}
	addresses, err := read()
	if err != nil {
		return "", ErrUnavailable
	}
	for _, a := range addresses {
		if p, err := netip.ParsePrefix(a.String()); err == nil && network.Contains(p.Addr().Unmap()) {
			return p.Addr().Unmap().String(), nil
		}
	}
	return "", nil
}

// changeProtection makes one change to a live website's protection, checked,
// journaled and installed as a PHP settings change is. The user files of the
// new set are written first, beside the ones in use, then the intent with the
// new set, then the site list, which OpenLiteSpeed tests before it counts; a
// config it refuses goes back, journaled as rejected, and the account is
// unchanged. Files no set names any more go last.
func (s *store) changeProtection(ctx context.Context, id string, in ProtectionInput, actor string) (Account, error) {
	if ctx == nil || !idPattern.MatchString(id) || !validProtectionInput(in, actor) {
		return Account{}, ErrInvalid
	}
	if snapshotReentry(ctx, s) {
		return Account{}, ErrConflict
	}
	// The look at the folder and the hash take a moment, so neither holds
	// the other websites up.
	if in.Change == ProtectFolder {
		if err := s.lookAtFolder(ctx, id, in.Folder); err != nil {
			return Account{}, err
		}
	}
	hash := ""
	if in.Password != "" {
		var err error
		if hash, err = hashFolderPassword(in.Password); err != nil {
			return Account{}, err
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.web == nil {
		return Account{}, ErrUnavailable
	}
	items, err := s.mutationReady(ctx)
	if err != nil {
		return Account{}, err
	}
	index := slices.IndexFunc(items, func(r record) bool { return r.Account.ID == id })
	if index < 0 {
		return Account{}, ErrNotFound
	}
	r := items[index]
	// As for the PHP settings: a running WordPress install is left alone, and
	// a suspended site keeps its suspended config.
	if r.Account.Revision != in.ExpectedRevision || r.Account.State != "active" || !r.Web.enabled() || s.installing[id] {
		return Account{}, ErrConflict
	}
	if in.Change == ProtectFolder && s.inContainer(id) {
		return Account{}, refused(RefusedContainer, "")
	}
	if in.Change == BlockAddress {
		at, err := s.serverAddress(netip.MustParsePrefix(in.Address))
		if err != nil {
			return Account{}, err
		}
		if at != "" {
			return Account{}, refused(RefusedServerAddress, at)
		}
	}
	rules, _ := s.fileFolders(r)
	want, err := recordOwnProtection(r).changed(in, hash, rules)
	if err != nil {
		return Account{}, err
	}
	return s.installProtection(ctx, items, index, want, rules, actor, in.Reason)
}

// installProtection installs want as the whole set of items[index], journaled,
// with the store lock held. rules are the folders of the website's own files.
func (s *store) installProtection(ctx context.Context, items []record, index int, want siteProtection, rules []olsweb.Folder, actor, reason string) (Account, error) {
	r := items[index]
	id := r.Account.ID
	encoded := encodeProtection(want)
	folders, files := want.render(siteName(id))
	if !validStoredProtection(id, encoded) || olsweb.CheckProtected(siteName(id), rules, folders) != nil {
		return Account{}, ErrInvalid
	}
	if r.Account.Revision == ^uint64(0) {
		return Account{}, recovery("protection", r, "revision at its limit", ErrConflict)
	}
	if !historyRoom(r, operationRows, false) {
		return Account{}, ErrConflict
	}
	if s.native.Verify(ctx, r) != nil {
		return Account{}, ErrConflict
	}
	applyCtx, cancel := webContext(ctx)
	defer cancel()
	if len(files) > 0 {
		if err := s.native.WriteOwnRealms(applyCtx, siteName(id), files); err != nil {
			return Account{}, err
		}
	}
	r.Pending = &pending{Action: "protection", Target: protectionDigest(encoded), Actor: actor, Reason: reason}
	r.ProtectionNext = encoded
	r.Version = r.version()
	next := append([]record(nil), items...)
	next[index] = r
	sites := s.sites(next, "", s.access)
	operationID, e := randomID()
	if e != nil {
		return Account{}, e
	}
	r.Pending.OperationID = operationID
	before := r.Account
	after := r.Account
	after.Revision++
	intent := operationEvent{OperationID: operationID, Action: "protection", Status: "intended", Actor: actor, Reason: reason, Before: &before, After: after}
	r, err := s.appendEvent(r, intent)
	if err != nil {
		return Account{}, ErrRecovery
	}
	switch e := s.native.ApplySites(applyCtx, sites, s.tenantBroken(next, id)); {
	case errors.Is(e, ErrWebRejected):
		operation := *r.Pending
		r.Pending, r.ProtectionNext = nil, ""
		r.Version = r.version()
		if _, e := s.resultEvent(r, operation, "rejected"); e != nil {
			return Account{}, ErrRecovery
		}
		s.keepOwnRealms(applyCtx, r)
		return Account{}, ErrWebRejected
	case e != nil:
		s.recoveryRequired(r, *r.Pending, "site list", e)
		return Account{}, ErrRecovery
	}
	r.Protection, r.ProtectionNext = encoded, ""
	r.Version = r.version()
	r.Account.Revision++
	r.Account.UpdatedAt = time.Now().UTC()
	r.Actor, r.Reason = actor, reason
	operation := *r.Pending
	r.Pending = nil
	if _, e := s.resultEvent(r, operation, "succeeded"); e != nil {
		return Account{}, ErrRecovery
	}
	s.keepOwnRealms(applyCtx, r)
	return withWeb(r), nil
}

// keepOwnRealms removes the user files of protected folders that the record's
// set does not name. It cannot change an answer: a file that stays is named
// by no config, and the next change or start removes it.
func (s *store) keepOwnRealms(ctx context.Context, r record) {
	site := siteName(r.Account.ID)
	_, files := recordOwnProtection(r).render(site)
	if s.native.KeepOwnRealms(ctx, site, files) != nil {
		logCleanup(r.Account.ID, "remove the old password files of protected folders", ErrUnavailable)
	}
}

// ownRealmsAtStart writes the user files a record's set names, as they are
// made from it, for the web server user of now, and removes every other one.
// A file that is there and right is left alone.
func (s *store) ownRealmsAtStart(ctx context.Context, r record) error {
	site := siteName(r.Account.ID)
	_, files := recordOwnProtection(r).render(site)
	if len(files) > 0 {
		if err := s.native.WriteOwnRealms(ctx, site, files); err != nil {
			return err
		}
	}
	return s.native.KeepOwnRealms(ctx, site, files)
}

// finishProtection finishes an interrupted protection operation at start: the
// new set was durable before the config changed, its user files are made from
// it again, and installing the site list is idempotent. A config that now
// fails its test ends it rejected, unchanged; any other failure leaves it
// pending for the next start.
func (s *store) finishProtection(ctx context.Context, items []record, r record) error {
	operation := *r.Pending
	applyCtx, cancel := webContext(ctx)
	defer cancel()
	e := error(nil)
	if _, files := recordOwnProtection(r).render(siteName(r.Account.ID)); len(files) > 0 {
		e = s.native.WriteOwnRealms(applyCtx, siteName(r.Account.ID), files)
	}
	if e == nil {
		e = s.native.ApplySites(applyCtx, s.sites(items, "", s.access), s.tenantBroken(items, r.Account.ID))
	}
	switch {
	case errors.Is(e, ErrWebRejected):
		r.Pending, r.ProtectionNext = nil, ""
		r.Version = r.version()
		if _, e := s.resultEvent(r, operation, "rejected"); e != nil {
			return ErrRecovery
		}
		s.keepOwnRealms(applyCtx, r)
		return nil
	case e != nil:
		logRecovery(operation.Action, r, "finish at start", e)
		return nil
	}
	r.Protection, r.ProtectionNext = r.ProtectionNext, ""
	r.Version = r.version()
	r.Account.Revision++
	r.Account.UpdatedAt = time.Now().UTC()
	r.Actor, r.Reason = operation.Actor, operation.Reason
	r.Pending = nil
	if _, e := s.resultEvent(r, operation, "reconciled"); e != nil {
		return ErrRecovery
	}
	s.keepOwnRealms(applyCtx, r)
	return nil
}

// ---- The panel's client ----------------------------------------------------------

func validProtectionView(v ProtectionView, id string) bool {
	if v.AccountID != id || v.Revision == 0 || v.Folders == nil || v.Blocked == nil || v.FileRules == nil ||
		len(v.Folders) > olsweb.MaxFoldersPerSite || len(v.Blocked) > olsweb.MaxBlockedNetworks || len(v.FileRules) > olsweb.MaxFoldersPerSite {
		return false
	}
	for _, f := range v.Folders {
		if f.Path != WholeWebsite && !olsweb.ValidFolderPath(f.Path) || len(f.Users) == 0 || slices.ContainsFunc(f.Users, func(u string) bool { return !folderUser.MatchString(u) }) {
			return false
		}
	}
	for _, b := range v.Blocked {
		if olsweb.CheckBlocked([]string{b.Address}) != nil || b.Note != "" && !validText(b.Note, MaxBlockedNote) {
			return false
		}
	}
	return true
}

// Protection reads a website's protection.
func (c *client) Protection(ctx context.Context, id string) (ProtectionView, error) {
	if !idPattern.MatchString(id) {
		return ProtectionView{}, ErrInvalid
	}
	var out ProtectionView
	if err := c.requestBounded(ctx, "GET", "/v1/accounts/"+id+"/protection", nil, &out, maxAccessRulesResponseBytes); err != nil {
		return ProtectionView{}, err
	}
	if !validProtectionView(out, id) {
		return ProtectionView{}, ErrUnavailable
	}
	return out, nil
}

// ChangeProtection asks the broker for one change. A ProtectionError says why
// it cannot be made on this website; web_rejected means that the web server
// refused the config with it, which was put back.
func (c *client) ChangeProtection(ctx context.Context, id string, in ProtectionInput, actor string) (Account, error) {
	if !idPattern.MatchString(id) || !validProtectionInput(in, actor) {
		return Account{}, ErrInvalid
	}
	var out Account
	// The change runs the web apply, which can take minutes on a busy host.
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/protection", struct {
		Input ProtectionInput `json:"input"`
		Actor string          `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// The panel reaches these through a type assertion.
var _ ProtectionService = (*client)(nil)
