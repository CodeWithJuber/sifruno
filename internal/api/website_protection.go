package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
)

// A website's Protection page: the folders that ask a visitor for a user name
// and a password, and the addresses the website refuses. The account service
// checks, records and installs them and hashes the passwords
// (internal/hostaccounts/protection.go); the panel reads what a person typed,
// says what is wrong with each field and asks before a person locks itself
// out. A password goes from the request to the account service and nowhere
// else: no answer, error or activity entry holds one.
//
// Both routes sit under /api/v1/websites/ with the admission of the page's
// other changes, and belong to the plan's Domains tool (plan_tools.go).

// WebsiteProtection is what a website's Protection page shows.
type WebsiteProtection struct {
	AccountID   string                     `json:"account_id" doc:"The website's hosting account."`
	Revision    uint64                     `json:"revision" doc:"The hosting account's revision. A change sends it back as expected_revision."`
	Folders     []WebsiteProtectedFolder   `json:"folders" doc:"The folders that ask for a user name and a password, sorted by path."`
	Blocked     []WebsiteBlockedAddress    `json:"blocked" doc:"The addresses and networks that get 403 on the whole website, sorted by address."`
	FileRules   []WebsiteProtectedFileRule `json:"file_rules" doc:"Access rules that came with the website's own files. They are changed in those files, not here."`
	Container   bool                       `json:"container" doc:"An app in a container answers for the website, so its folders are not reached and their passwords are not asked. Blocked addresses hold."`
	FoldersLeft int                        `json:"folders_left" doc:"How many more folders can be protected."`
	UsersLeft   int                        `json:"users_left" doc:"How many more users can be added, for all folders together."`
	BlockedLeft int                        `json:"blocked_left" doc:"How many more addresses and networks can be blocked."`
	YourAddress string                     `json:"your_address,omitempty" doc:"The IPv4 address this request came from. Left out when it came over IPv6 or from the server itself."`
}

// WebsiteProtectedFolder is one folder with its users' names.
type WebsiteProtectedFolder struct {
	Path  string   `json:"path" doc:"The folder's address on the website, such as /members/."`
	Users []string `json:"users"`
}

// WebsiteBlockedAddress is one blocked address or network.
type WebsiteBlockedAddress struct {
	Address string `json:"address" doc:"One IPv4 address, such as 203.0.113.7, or a network, such as 203.0.113.0/24."`
	Note    string `json:"note,omitempty"`
}

// WebsiteProtectedFileRule is a rule of the website's own files.
type WebsiteProtectedFileRule struct {
	Path   string `json:"path"`
	Rule   string `json:"rule" doc:"What it does, in words."`
	Source string `json:"source" enum:"move,htaccess" doc:"move: carried from the old server when the website was moved here. htaccess: from a .htaccess file the website has now."`
	File   string `json:"file,omitempty" doc:"The .htaccess file, for one the website has now."`
}

// websiteProtectionBody is one change.
type websiteProtectionBody struct {
	Change            string `json:"change" enum:"protect_folder,add_user,set_password,remove_user,unprotect_folder,block_address,unblock_address"`
	Folder            string `json:"folder,omitempty" doc:"For a change to a folder: its path in the website, such as members or /shop/private/."`
	User              string `json:"user,omitempty" doc:"For protect_folder, add_user, set_password and remove_user: 1 to 64 letters, digits and . _ @ -."`
	Password          string `json:"password,omitempty" doc:"For protect_folder, add_user and set_password: 8 to 72 characters of an English keyboard. It is kept as a hash and never shown."`
	Address           string `json:"address,omitempty" doc:"For block_address and unblock_address: an IPv4 address or network."`
	Note              string `json:"note,omitempty" doc:"For block_address: why, for whoever reads the list later."`
	ConfirmOwnAddress bool   `json:"confirm_own_address,omitempty" doc:"For block_address: true blocks the address this request comes from too. Without it such a change is refused (409), with errors[0].location body.confirm_own_address."`
	ExpectedRevision  uint64 `json:"expected_revision" minimum:"1" doc:"The revision the website's entry had."`
}

type websiteProtectionInput struct {
	AccountID string `path:"account_id"`
	Body      websiteProtectionBody
}
type websiteProtectionOutput struct{ Body WebsiteProtection }

const (
	protectionNotSetUp   = "This server does not offer protected folders and blocked addresses, so nothing can be shown or changed here."
	protectionNotActive  = "This website is suspended, so its protection cannot change. Whoever runs this server can resume it."
	protectionUnreadable = "The server did not answer with this website's protected folders and blocked addresses, so they cannot be shown. Reload the page to try again."
	protectionRecovery   = "The server has an unfinished change to check first, so this website's protection cannot be shown. Whoever runs this server can check the hosting account."
	protectionRejected   = "The web server's configuration test failed with this change, so nothing changed. Ask whoever runs this server to check the web server."
	protectionUnanswered = "The change was saved, but the server did not answer with the new list. Reload the page to see it."
	protectionWrong      = "Nothing was saved. Correct what is marked, then try again."
)

var protectionNotSetUpNote = errors.New("account service: no protection operation; update Sifruno, then restart the Panel helper (sifruno-broker)")

// shortNetwork is a network as a person writes it: one address without /32.
func shortNetwork(network string) string { return strings.TrimSuffix(network, "/32") }

// visitorAddress is the IPv4 address a request came from, as a website here
// would see it, or an invalid one: websites are reached over IPv4 only, and
// this server itself is no visitor.
func visitorAddress(ctx context.Context) netip.Addr {
	h, _ := ctx.Value(requestHostKey{}).(requestHost)
	a, err := netip.ParseAddr(h.from)
	if a = a.Unmap(); err != nil || !a.Is4() || a.IsLoopback() {
		return netip.Addr{}
	}
	return a
}

func websiteProtection(ctx context.Context, v hostaccounts.ProtectionView) WebsiteProtection {
	out := WebsiteProtection{AccountID: v.AccountID, Revision: v.Revision, Folders: []WebsiteProtectedFolder{}, Blocked: []WebsiteBlockedAddress{}, FileRules: []WebsiteProtectedFileRule{},
		Container: v.Container, FoldersLeft: max(v.FoldersLeft, 0), UsersLeft: max(v.UsersLeft, 0), BlockedLeft: max(v.BlockedLeft, 0)}
	for _, f := range v.Folders {
		out.Folders = append(out.Folders, WebsiteProtectedFolder(f))
	}
	for _, b := range v.Blocked {
		out.Blocked = append(out.Blocked, WebsiteBlockedAddress{Address: shortNetwork(b.Address), Note: b.Note})
	}
	for _, r := range v.FileRules {
		out.FileRules = append(out.FileRules, WebsiteProtectedFileRule(r))
	}
	if a := visitorAddress(ctx); a.IsValid() {
		out.YourAddress = a.String()
	}
	return out
}

// protectionRefusal is the sentence for a change the account service cannot
// make on this website, and the field of the form it is about. A customer is
// not told which address of the server it is.
func protectionRefusal(ctx context.Context, why *hostaccounts.ProtectionError, in hostaccounts.ProtectionInput) error {
	folder, at := strings.Trim(in.Folder, "/"), why.At
	field, text := "folder", ""
	switch why.Code {
	case hostaccounts.RefusedNoFolder:
		text = "This website has no folder " + folder + ". Make it in Files first, or check its capitals: Members and members are two folders. A page that WordPress or another app makes, such as /shop, has no folder; set a password for it in the app."
	case hostaccounts.RefusedFolderLink:
		text = folder + " is a link to another place, or lies behind one, and a password here would not cover that place. Name the folder the link leads to."
	case hostaccounts.RefusedNotFolder:
		text = folder + " is a file, and only a folder can ask for a password. Put the file in a folder, then protect the folder."
	case hostaccounts.RefusedFolderLocked:
		text = "The website itself may not open the folder " + folder + ". Change the folder's permissions in Files to 755, then try again."
	case hostaccounts.RefusedProtected:
		text = "This folder asks for a password already. Add a user to it instead."
	case hostaccounts.RefusedInside:
		text = "This folder lies in " + at + ", which asks for a password already, so it is covered. Add a user to " + at + " instead."
	case hostaccounts.RefusedAround:
		text = "The folder " + at + " in it asks for a password already. Take that protection off first, then protect the whole folder."
	case hostaccounts.RefusedClosed:
		text = "A rule in the website's own files closes " + at + " to everyone, so a password would let nobody in. Remove that rule from its .htaccess file first."
	case hostaccounts.RefusedFoldersFull:
		text = "This website has as many folders with rules as it can have, those of its own files included. Take the protection off one first."
	case hostaccounts.RefusedUsersFull:
		field, text = "user", fmt.Sprintf("All protected folders of a website together can have at most %d users. Remove one first.", hostaccounts.MaxProtectedUsers)
	case hostaccounts.RefusedNotProtected:
		text = "The folder " + folder + " does not ask for a password any more. Reload the page to see the list as it is now."
	case hostaccounts.RefusedUserTaken:
		field, text = "user", "This folder already has a user "+in.User+". Choose another name, or set a new password for that user."
	case hostaccounts.RefusedNoUser:
		field, text = "user", "This folder has no user "+in.User+" any more. Reload the page to see the list as it is now."
	case hostaccounts.RefusedLastUser:
		field, text = "user", in.User+" is the only user of this folder, and without one nobody could open it. Add another user first, or take the protection off the folder."
	case hostaccounts.RefusedContainer:
		text = "An app in a container answers for this website, so a visitor never reaches its folders. Set a password in the app itself."
	case hostaccounts.RefusedServerAddress:
		own := "one of this server's own addresses"
		if mayNameOthers(ctx) {
			own = at + ", an address of this server itself"
		}
		field, text = "address", "This would block "+own+". The website's own cron jobs open it from there. Block a smaller network, or single addresses."
	case hostaccounts.RefusedBlocked:
		field, text = "address", shortNetwork(in.Address)+" is blocked already."
		if at != in.Address {
			text = shortNetwork(in.Address) + " is blocked already, with " + shortNetwork(at) + "."
		}
	case hostaccounts.RefusedNotBlocked:
		field, text = "address", shortNetwork(in.Address)+" is not blocked any more. Reload the page to see the list as it is now."
	case hostaccounts.RefusedBlockedFull:
		field, text = "address", "This website blocks as many addresses as it can. Unblock one first, or block a network in place of its single addresses."
	default:
		return huma.Error409Conflict(websiteBusy, why)
	}
	return huma.Error409Conflict("Nothing was changed. "+text, &huma.ErrorDetail{Location: "body." + field, Message: text})
}

// protectionInput is the change a person asked for, in the form the account
// service takes, or the answer that names each wrong field. What was typed
// for a password is in neither.
func protectionInput(b websiteProtectionBody) (hostaccounts.ProtectionInput, error) {
	in := hostaccounts.ProtectionInput{Change: b.Change, Folder: b.Folder, User: strings.TrimSpace(b.User), Password: b.Password, Address: b.Address, Note: strings.TrimSpace(b.Note)}
	if path, problem := hostaccounts.ProtectedFolderPath(b.Folder); problem == "" {
		in.Folder = path
	}
	if network, problem := hostaccounts.BlockedNetworkOf(b.Address); problem == "" {
		in.Address = network
	}
	var details []error
	// The account service can protect a whole website, for the previews of
	// pull requests. This page names folders, and changes nothing else.
	if in.Folder == hostaccounts.WholeWebsite {
		_, problem := hostaccounts.ProtectedFolderPath(in.Folder)
		details = append(details, &huma.ErrorDetail{Location: "body.folder", Message: problem})
	}
	for _, p := range hostaccounts.CheckProtectionInput(in) {
		details = append(details, &huma.ErrorDetail{Location: "body." + p.Field, Message: p.Message})
	}
	if len(details) > 0 {
		return in, huma.Error422UnprocessableEntity(protectionWrong, details...)
	}
	return in, nil
}

// protectionReasons are the changes' reasons in the account's history.
var protectionReasons = map[string]string{
	hostaccounts.ProtectFolder:     "Folder protected with a password on the website's page",
	hostaccounts.AddFolderUser:     "User added to a protected folder on the website's page",
	hostaccounts.SetFolderPassword: "Password of a protected folder's user changed on the website's page",
	hostaccounts.RemoveFolderUser:  "User removed from a protected folder on the website's page",
	hostaccounts.UnprotectFolder:   "Protection of a folder removed on the website's page",
	hostaccounts.BlockAddress:      "Address blocked on the website's page",
	hostaccounts.UnblockAddress:    "Address unblocked on the website's page",
}

// registerWebsiteProtection adds the Protection page's read and its changes.
func registerWebsiteProtection(a huma.API, o Options) {
	const route = "/api/v1/websites/sites/{account_id}/protection"
	target := func(ctx context.Context, id string) (hostaccounts.ProtectionService, hostaccounts.Account, error) {
		site, account, err := findWebsite(ctx, o, id)
		if err != nil {
			return nil, account, err
		}
		service, ok := o.Accounts.(hostaccounts.ProtectionService)
		switch {
		case site.State == partlyDeleted:
			return nil, account, huma.Error409Conflict(websitePartly)
		case !ok:
			return nil, account, huma.Error503ServiceUnavailable(protectionNotSetUp, protectionNotSetUpNote)
		}
		return service, account, nil
	}
	huma.Register(a, huma.Operation{OperationID: "get-website-protection", Method: http.MethodGet, Path: route, SkipValidateParams: true}, func(ctx context.Context, in *websiteInput) (*websiteProtectionOutput, error) {
		service, account, err := target(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		view, err := service.Protection(ctx, account.ID)
		switch {
		case errors.Is(err, hostaccounts.ErrNotFound):
			return nil, huma.Error404NotFound(websiteNotFound)
		case errors.Is(err, hostaccounts.ErrBusy):
			return nil, serverBusy(err)
		case errors.Is(err, hostaccounts.ErrRecovery):
			return nil, huma.Error503ServiceUnavailable(protectionRecovery, websiteRecoveryNote)
		case err != nil:
			return nil, huma.Error503ServiceUnavailable(protectionUnreadable, errors.New("account service: "+err.Error()))
		}
		return &websiteProtectionOutput{Body: websiteProtection(ctx, view)}, nil
	})
	huma.Register(a, huma.Operation{OperationID: "change-website-protection", Method: http.MethodPost, Path: route, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true}, func(ctx context.Context, in *websiteProtectionInput) (*websiteProtectionOutput, error) {
		defer func() { in.Body.Password = "" }()
		if _, known := protectionReasons[in.Body.Change]; known {
			noteActivityVariant(ctx, strings.ReplaceAll(in.Body.Change, "_", "-"))
		}
		service, account, err := target(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		switch {
		case in.Body.ExpectedRevision == 0:
			return nil, huma.Error422UnprocessableEntity(websiteNoRevision)
		case in.Body.ExpectedRevision != account.Revision:
			return nil, huma.Error409Conflict(websiteStale)
		case account.State == "recovery_required":
			return nil, huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
		case account.State != "active":
			return nil, huma.Error409Conflict(protectionNotActive, websiteSuspendedNote)
		}
		change, problem := protectionInput(in.Body)
		if problem != nil {
			return nil, problem
		}
		if change.Change == hostaccounts.BlockAddress {
			network := netip.MustParsePrefix(change.Address)
			// The account service knows the addresses this server has; behind
			// a router its public one is known only here.
			if own, err := netip.ParseAddr(strings.TrimSpace(o.ServerAddress)); err == nil && network.Contains(own.Unmap()) {
				return nil, protectionRefusal(ctx, &hostaccounts.ProtectionError{Code: hostaccounts.RefusedServerAddress, At: own.Unmap().String()}, change)
			}
			if you := visitorAddress(ctx); you.IsValid() && network.Contains(you) && !in.Body.ConfirmOwnAddress {
				text := "This would block " + you.String() + ", the address you are using now, and you could not open the website from here."
				return nil, huma.Error409Conflict("Nothing was changed. "+text, &huma.ErrorDetail{Location: "body.confirm_own_address", Message: text})
			}
		}
		change.ExpectedRevision, change.Reason = account.Revision, protectionReasons[change.Change]
		changeCtx, cancel := context.WithTimeout(ctx, websiteChangeLimit)
		defer cancel()
		changed, err := service.ChangeProtection(changeCtx, account.ID, change, siteActor(ctx))
		change.Password = ""
		var why *hostaccounts.ProtectionError
		switch {
		case errors.As(err, &why):
			return nil, protectionRefusal(ctx, why, change)
		case err != nil:
			return nil, websiteChangeError(err, protectionRejected)
		}
		view, err := service.Protection(ctx, account.ID)
		if err != nil || view.Revision < changed.Revision {
			return nil, huma.Error503ServiceUnavailable(protectionUnanswered)
		}
		return &websiteProtectionOutput{Body: websiteProtection(ctx, view)}, nil
	})
}

// requestFrom is the address a request came from, without its port.
func requestFrom(r *http.Request) string {
	from, _, _ := net.SplitHostPort(r.RemoteAddr)
	return from
}
