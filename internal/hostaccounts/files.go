package hostaccounts

import (
	"context"
	"errors"
	"io"
	"time"

	"sifruno/internal/sitefiles"
)

// The file manager. Every file operation runs the file helper,
// FilesHelper (internal/sitefiles), as the account's own user in its home,
// in a transient unit in the account's user slice: the same site-step
// mechanism as the WordPress install (runSiteProgram), started in the home
// instead of public_html. Root never opens a path inside the home for it,
// so a tenant's links and permissions can only ever affect that tenant.
//
// File operations change no record, so nothing is journaled and the
// account is never marked busy: a suspend or delete ends a running helper
// with the account's other processes. They are refused while the account
// has its own unfinished operation, but another account's does not stop
// them, as for backups (see store.fileReady).

// FilesHelper is where the release installs the helper (root, 0755). The
// broker checks it before every run as it checks its other fixed tools: a
// regular root-owned file with one link, in root-owned folders no one else
// may write, and executable by the site user.
const FilesHelper = "/usr/local/lib/sifruno/bin/sifruno-files"

// fileTimeout bounds a list, read, write, new folder, rename, delete or
// mode change; fileTransferTimeout an upload or a download, whose bytes
// arrive or leave at the caller's pace, an extract, which may write
// sitefiles.MaxExtractBytes, and a compress or a copy, which may read
// sitefiles.MaxCompressBytes, and a deploy from Git, which waits for another
// server (the helper stops a compress, a copy or a deploy itself
// after sitefiles.CompressTime, two minutes sooner, so that it can remove
// what it wrote). Neither follows the caller, so a client that gives up does
// not cut a delete in half.
const (
	fileTimeout         = 2 * time.Minute
	fileTransferTimeout = 15 * time.Minute
)

// maxFileRuns is how many file operations may run at once for one account.
// It keeps one site's transfers from tying up the broker; other accounts
// are not counted against it.
const maxFileRuns = 4

// FileEntry is one name in a folder, or the file an operation read, wrote
// or made (sitefiles.Entry).
type FileEntry = sitefiles.Entry

// FileList is a folder's names, sorted. Skipped counts names the file
// manager cannot show (not UTF-8, control characters, over 255 bytes);
// Truncated says there were more than sitefiles.MaxEntries.
type FileList struct {
	Path      string      `json:"path"`
	Entries   []FileEntry `json:"entries"`
	Skipped   int         `json:"skipped"`
	Truncated bool        `json:"truncated"`
}

// FileExtract says what an extract did (sitefiles.ExtractResult): the
// files and folders it put in place, and the entries it skipped.
type FileExtract = sitefiles.ExtractResult

// FileCompress says what a compress did (sitefiles.CompressResult): the
// files and folders in the new .zip, their bytes, the .zip's size, and the
// names it left out.
type FileCompress = sitefiles.CompressResult

// FileCopy says what a copy did (sitefiles.CopyResult): the files and
// folders it made, their bytes, and the names it left out.
type FileCopy = sitefiles.CopyResult

// GitSource is where a website's files come from and where they go;
// GitStatus is a website's Git settings, its public key and its last deploy
// (sitefiles.GitStatus). GitPulls are the pull requests of its repository's own
// branches, and GitPack is one of those branches, packed.
type (
	GitSource = sitefiles.GitSource
	GitStatus = sitefiles.GitStatus
	GitRun    = sitefiles.GitRun
	GitPull   = sitefiles.GitPull
	GitPulls  = sitefiles.GitPulls
	GitPack   = sitefiles.GitPack
)

// GitDeployInput answers with Replace the question a deploy stopped with
// (GitRun.Question), or names with Unless the commit it is not for: while the
// branch's newest commit is that one, nothing is fetched and Run says Same.
type GitDeployInput struct {
	Replace string
	Unless  string
}

// FileText is a text file the editor opened: at most sitefiles.MaxTextBytes
// of UTF-8 with no NUL byte.
type FileText struct {
	File    FileEntry `json:"file"`
	Content string    `json:"content"`
}

// FileWriteInput saves a text file whole. ExpectedVersion is the Version
// the editor loaded: a file changed since answers "changed". Empty makes a
// new file only: a name that is taken answers "exists".
type FileWriteInput struct {
	Path            string `json:"path"`
	Content         string `json:"content"`
	ExpectedVersion string `json:"expected_version"`
}

// FileUploadInput is an upload of Size bytes to Path; Overwrite lets it
// replace an existing file.
type FileUploadInput struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Overwrite bool   `json:"overwrite"`
}

// FileExtractInput unpacks the archive at Path (.zip, .tar, .tar.gz or
// .tgz) into the folder at To: "" is the home, and a folder that is not
// there yet is made, in a folder that is. Overwrite lets it replace files
// of the same name; without it, any such file refuses the whole extract
// before anything is written.
type FileExtractInput struct {
	Path      string `json:"path"`
	To        string `json:"to"`
	Overwrite bool   `json:"overwrite"`
}

// FileCompressInput packs into a new .zip at To, which must end in ".zip"
// and must not be there yet: without Names, the folder at Path, with To in
// the folder that holds it; with Names, those names in the folder at Path
// (each one name, at most sitefiles.MaxCompressNames), with To in that
// folder. Links, devices, pipes, sockets and the home's locked folder are
// left out and counted.
type FileCompressInput struct {
	Path  string   `json:"path"`
	Names []string `json:"names"`
	To    string   `json:"to"`
}

// FileCopyInput copies Names, ticked in the folder at Path (each one name,
// 1 to sitefiles.MaxCompressNames), into the folder at To, which is there
// already, is not Path, and is not a ticked folder or inside one. A name
// To already has refuses the whole copy; nothing is replaced. Links,
// devices, pipes and sockets are left out and counted.
type FileCopyInput struct {
	Path  string   `json:"path"`
	Names []string `json:"names"`
	To    string   `json:"to"`
}

// ErrFileFailed is a file operation the helper refused or could not do.
var ErrFileFailed = errors.New("file operation failed")

// FileError says why a file operation failed, as one of sitefiles' codes
// (for example "is_link", "exists", "quota", "changed"). A write or upload
// that fails leaves the file as it was; a folder delete that fails part way
// leaves what it had not reached.
type FileError struct {
	Code string
	// Detail is what git or ssh said about a failed Git operation, as plain
	// text on one line; "" for the rest. It comes from the website's side:
	// it is shown to people and nothing is decided from it.
	Detail string
}

func (e *FileError) Error() string        { return "file operation failed: " + e.Code }
func (e *FileError) Is(target error) bool { return target == ErrFileFailed }

// FilesService is implemented by the client; the broker serves it from the
// store. Paths are relative to the account's home ("" is the home).
type FilesService interface {
	ListFiles(ctx context.Context, id, path, actor string) (FileList, error)
	ReadFile(ctx context.Context, id, path, actor string) (FileText, error)
	WriteFile(ctx context.Context, id string, in FileWriteInput, actor string) (FileEntry, error)
	// UploadFile sends exactly in.Size bytes from body.
	UploadFile(ctx context.Context, id string, in FileUploadInput, body io.Reader, actor string) (FileEntry, error)
	// DownloadFile answers the file and its bytes, exactly FileEntry.Size of
	// them; the caller closes the reader.
	DownloadFile(ctx context.Context, id, path, actor string) (FileEntry, io.ReadCloser, error)
	MakeFolder(ctx context.Context, id, path, actor string) (FileEntry, error)
	RenameFile(ctx context.Context, id, from, to, actor string) (FileEntry, error)
	// DeleteFile removes a file, a link (never its target) or a folder with
	// everything in it, without following links.
	DeleteFile(ctx context.Context, id, path, actor string) (FileEntry, error)
	// SetFileMode sets the permission bits only ("0644"); setuid, setgid
	// and sticky are refused.
	SetFileMode(ctx context.Context, id, path, mode, actor string) (FileEntry, error)
	// ExtractArchive unpacks an archive as the site's user: files and
	// folders only, never a link or a special bit; a failure leaves
	// nothing (sitefiles' extract).
	ExtractArchive(ctx context.Context, id string, in FileExtractInput, actor string) (FileExtract, error)
	// CompressFiles packs a folder, or names ticked in one, into a new .zip
	// as the site's user: files and folders only, never a link's target;
	// a failure leaves nothing (sitefiles' compress).
	CompressFiles(ctx context.Context, id string, in FileCompressInput, actor string) (FileCompress, error)
	// CopyFiles copies names ticked in one folder into another as the
	// site's user: files and folders only, never a link's target, never
	// over a name that is there; a failure leaves nothing (sitefiles'
	// copy).
	CopyFiles(ctx context.Context, id string, in FileCopyInput, actor string) (FileCopy, error)
	// GitStatus reads a website's Git settings and its last deploy.
	GitStatus(ctx context.Context, id, actor string) (GitStatus, error)
	// ConnectGit saves which repository a website takes its files from, and
	// makes the website's own key when it has none. It uses no network and
	// changes no file of the website.
	ConnectGit(ctx context.Context, id string, in GitSource, actor string) (GitStatus, error)
	// DeployGit fetches the branch as the site's user and puts its files in
	// place. A file in the way that did not come from Git, or was changed
	// since, stops it before anything changes: Run says which, and asks the
	// question that in.Replace answers.
	DeployGit(ctx context.Context, id string, in GitDeployInput, actor string) (GitStatus, error)
	// DisconnectGit forgets the settings and the key; the files stay.
	DisconnectGit(ctx context.Context, id, actor string) (GitStatus, error)
}

// TrashItem and TrashList are what is in a website's trash
// (sitefiles/trash.go).
type (
	TrashItem = sitefiles.TrashItem
	TrashList = sitefiles.TrashAnswer
)

// TrashService is the file manager's trash. It is implemented by the client;
// the broker serves it from the store. A Panel helper older than it answers
// ErrNotFound, as for any route it does not know.
type TrashService interface {
	// TrashFile moves a file, a link (never its target) or a folder into the
	// website's trash, where it counts against the disk quota until it is
	// removed. A move that fails leaves it where it was.
	TrashFile(ctx context.Context, id, path, actor string) (FileEntry, error)
	ListTrash(ctx context.Context, id, actor string) (TrashList, error)
	// RestoreTrash puts an item back where it was, making missing parent
	// folders, never over a name that is there.
	RestoreTrash(ctx context.Context, id, item, actor string) (TrashItem, error)
	// PurgeTrash removes an item for good, and EmptyTrash everything in the
	// trash. Each answers how much it did not remove.
	PurgeTrash(ctx context.Context, id, item, actor string) (int, error)
	EmptyTrash(ctx context.Context, id, actor string) (int, error)
}

// GitPreviewService is what previews of pull requests need of the website
// whose repository they come from (sitefiles/git_preview.go). Both run as
// that website's user and change none of its files. It is implemented by the
// client.
type GitPreviewService interface {
	// GitPulls asks the Git host for the pull requests of the repository's
	// own branches.
	GitPulls(ctx context.Context, id, actor string) (GitStatus, error)
	// PackGit fetches the branch and packs its files at
	// sitefiles.GitPackFile.
	PackGit(ctx context.Context, id, branch, actor string) (GitStatus, error)
}

// fileWrites are the operations that change the tenant's files: refused
// for a suspended account and while a WordPress install or restore runs.
func fileWrites(op string) bool {
	switch op {
	case sitefiles.OpWrite, sitefiles.OpUpload, sitefiles.OpMkdir, sitefiles.OpRename, sitefiles.OpDelete, sitefiles.OpMode, sitefiles.OpExtract, sitefiles.OpCompress, sitefiles.OpCopy,
		sitefiles.OpGitConnect, sitefiles.OpGitDeploy, sitefiles.OpGitDisconnect, sitefiles.OpGitPulls, sitefiles.OpGitPack,
		sitefiles.OpTrash, sitefiles.OpTrashRestore, sitefiles.OpTrashPurge, sitefiles.OpTrashEmpty:
		return true
	}
	return false
}

// fileLimit is the operation's own time limit.
func fileLimit(op string) time.Duration {
	if op == sitefiles.OpUpload || op == sitefiles.OpDownload || op == sitefiles.OpExtract || op == sitefiles.OpCompress || op == sitefiles.OpCopy || op == sitefiles.OpGitDeploy || op == sitefiles.OpGitPack {
		return fileTransferTimeout
	}
	return fileTimeout
}

// validFileCall checks what every file operation takes besides the
// request: the account ID, the actor and the request itself.
func validFileCall(id, actor string, req sitefiles.Request) bool {
	return idPattern.MatchString(id) && validText(actor, 120) && sitefiles.Validate(req) == nil
}
