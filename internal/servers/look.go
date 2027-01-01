// Package servers shows an admin its other Sifruno servers. Each one answers a
// short reading (Look) to a Look only API token made there; this panel keeps
// the address and the token and asks while the Servers page is open. That
// token changes nothing. An admin may save a second one for a server, with
// Websites only access there (tokens.go): with it this panel suspends, resumes
// and makes websites on that server, by the few fixed requests in manage.go.
package servers

// Look is what a server answers at GET /api/v1/look. It leaves the server with
// a token, so it holds no secret, no customer, no path and no log line. A
// field added here goes to every server that looks at this one.
type Look struct {
	Name    string     `json:"name" doc:"The server's host name."`
	Version string     `json:"version" doc:"The Sifruno version: a release tag, dev (<commit>) or unknown."`
	Update  string     `json:"update" doc:"available: a newer release than this server runs is published. none. unknown: the server could not tell."`
	Disk    *LookSpace `json:"disk,omitempty" doc:"All disks together. Left out while it cannot be measured."`
	Memory  *LookSpace `json:"memory,omitempty" doc:"Memory. Left out while it cannot be measured."`
	// Offers says which parts run, which the asking panel shows as what the
	// server is for. It is read from the services, so nobody can have typed
	// something else. Left out by a release from before it.
	Offers        *LookOffers `json:"offers,omitempty" doc:"Which parts of hosting this server offers, as its services say. Left out by an older Sifruno."`
	WebsitesKnown bool        `json:"websites_known" doc:"False when the websites could not be listed: website_count and websites then say nothing."`
	WebsiteCount  int         `json:"website_count" doc:"How many websites there are; websites holds at most 5000 of them."`
	Websites      []LookSite  `json:"websites"`
}

// What Look.Update says.
const (
	UpdateAvailable = "available"
	UpdateNone      = "none"
	UpdateUnknown   = "unknown"
)

// LookOffers is what a server does, each part in one word.
type LookOffers struct {
	Websites string `json:"websites" enum:"on,stopped,off,unknown" doc:"on: its web server runs. stopped: it is installed and does not run. off: not installed. unknown: the server could not tell."`
	Email    string `json:"email" enum:"on,stopped,off,unknown" doc:"The same for its mail server."`
	DNS      string `json:"dns" enum:"on,stopped,off,unknown" doc:"The same for its name server."`
}

// The words of LookOffers.
const (
	OfferOn      = "on"
	OfferStopped = "stopped"
	OfferOff     = "off"
	OfferUnknown = "unknown"
)

// LookSpace is how much of a disk or of memory is used.
type LookSpace struct {
	UsedBytes  uint64 `json:"used_bytes"`
	TotalBytes uint64 `json:"total_bytes"`
}

// LookSite is one website, by its domain.
type LookSite struct {
	ID        string   `json:"id" doc:"The hosting account's ID, for the website's own page."`
	Domain    string   `json:"domain"`
	State     string   `json:"state" doc:"active, suspended, recovery_required or partly_deleted."`
	Attention []string `json:"attention" doc:"Why the website needs a look, as words from a fixed list: repair, folder_changed, certificate_expired, certificate_not_renewed, no_certificate, disk, backup, or other for one the asking panel does not know. Empty when nothing does."`
}

// MaxSites is the most websites a Look holds.
const MaxSites = 5000

// The reasons a website needs a look.
const (
	Repair                = "repair"
	FolderChanged         = "folder_changed"
	CertificateExpired    = "certificate_expired"
	CertificateNotRenewed = "certificate_not_renewed"
	NoCertificate         = "no_certificate"
	Disk                  = "disk"
	Backup                = "backup"
)
