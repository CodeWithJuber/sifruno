package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/sitefiles"
)

// A website's Files page: the hosting account's real home folder. Every
// operation goes to the account service, which runs the file helper as the
// site's own user in its home (hostaccounts, "File manager"); the panel
// checks the request and explains the answer. The routes sit under
// /api/v1/websites/, so the wizard's admission applies: an admin session,
// and for a POST also Origin and CSRF. An API token may list, read and
// download, but not change files (tokenRefusedSiteFile).

// WebsiteFile is one name in a folder, or the file a change made.
type WebsiteFile struct {
	Name     string `json:"name" doc:"The name in its folder."`
	Type     string `json:"type" enum:"file,folder,link,other" doc:"link: a symbolic link, shown as itself and never followed. other: a device, socket or pipe."`
	Size     int64  `json:"size" doc:"A file's size in bytes; 0 for the rest."`
	Mode     string `json:"mode" doc:"The permission bits as four octal digits, such as 0644."`
	Modified string `json:"modified" doc:"When it last changed, RFC 3339 in UTC."`
	Version  string `json:"version,omitempty" doc:"For a file: changes whenever the file is replaced or changed. A save sends it back as expected_version."`
	Locked   string `json:"locked,omitempty" doc:"Why the file manager does not rename, move, delete or change it: a folder the platform made, such as public_html or OpenLiteSpeed's .lsns. Empty for the rest."`
}

// WebsiteFolder is one folder of the home.
type WebsiteFolder struct {
	Path      string        `json:"path" doc:"The folder, relative to the home; empty for the home itself."`
	Locked    string        `json:"locked,omitempty" doc:"Why nothing in this folder can be added, changed or removed here; empty for a folder the owner may change."`
	Entries   []WebsiteFile `json:"entries"`
	Skipped   int           `json:"skipped" doc:"Names the file manager cannot show: not UTF-8 text, a control character, or longer than 255 bytes. Use SFTP for them."`
	Truncated bool          `json:"truncated" doc:"The folder holds more than 5000 names; only the first 5000 by name are listed."`
}

// WebsiteFileText is a text file the editor opened.
type WebsiteFileText struct {
	Path    string      `json:"path"`
	File    WebsiteFile `json:"file"`
	Content string      `json:"content"`
}

// WebsiteFileSave saves a text file whole.
type WebsiteFileSave struct {
	Path            string `json:"path" maxLength:"1024"`
	Content         string `json:"content" doc:"The whole file, UTF-8 text without NUL, at most 1 MiB."`
	ExpectedVersion string `json:"expected_version" doc:"The version the editor opened, or empty for a new file. A file changed since is refused (409)."`
}

// WebsiteFilePath names one file or folder; WebsiteFileRename moves one.
type WebsiteFilePath struct {
	Path string `json:"path" maxLength:"1024"`
}
type WebsiteFileRename struct {
	Path string `json:"path" maxLength:"1024"`
	To   string `json:"to" maxLength:"1024" doc:"The new path, relative to the home. A name that is taken is refused."`
}

// WebsiteFileExtract unpacks an archive the website holds into a folder.
type WebsiteFileExtract struct {
	Path      string `json:"path" maxLength:"1024" doc:"The archive: a .zip, .tar, .tar.gz or .tgz file, relative to the home."`
	To        string `json:"to" maxLength:"1024" doc:"The folder to extract into, relative to the home; empty for the home itself. A folder that is not there yet is made, in a folder that is."`
	Overwrite bool   `json:"overwrite" doc:"Replace files of the same name. Without it, any such file refuses the whole extract before anything is written."`
}

// WebsiteFileExtracted says what an extract did.
type WebsiteFileExtracted struct {
	Path      string `json:"path" doc:"The folder the archive was extracted into. If that folder was there already and was made read-only while the archive was extracted, an empty hidden folder named .sifruno-<random>.tmp can stay in it; delete it once the folder is writable again."`
	NewFolder bool   `json:"new_folder" doc:"Whether the extract made that folder."`
	Files     int    `json:"files" doc:"Files written."`
	Folders   int    `json:"folders" doc:"Folders made; a folder that was there already is not counted."`
	Replaced  int    `json:"replaced" doc:"Of those files, how many replaced a file of the same name. A replaced file keeps its permissions."`
	Bytes     int64  `json:"bytes" doc:"The size of the files written."`
	Links     int    `json:"links" doc:"Symbolic and hard links in the archive. They are never extracted."`
	Special   int    `json:"special" doc:"Devices, pipes and sockets in the archive. They are never extracted."`
	Unusable  int    `json:"unusable" doc:"Entries whose names the file manager cannot show (not UTF-8, a control character, or a path too long or too deep). They are not extracted."`
	NotPlaced int    `json:"not_placed" doc:"Files and folders not put in place because the folder changed while the archive was extracted (a name appeared, or a folder became a link). They were removed."`
	Denied    int    `json:"denied" doc:"Files and folders not put in place because the website's own permissions refused them: a folder made read-only while the archive was extracted. They were removed. A folder that is read-only before the extract starts, and that the archive adds or replaces names in, refuses it whole (403)."`
}

// WebsiteFileCompress packs a folder, or names ticked in one folder, into
// a new .zip beside them.
type WebsiteFileCompress struct {
	Path  string   `json:"path" maxLength:"1024" doc:"Without names: the folder to compress, relative to the home; the .zip holds what is in it and goes beside it. With names: the folder that holds the ticked names; the .zip holds them and goes in it."`
	Names []string `json:"names,omitempty" maxItems:"1000" doc:"The names ticked in the folder at path, each one name (no slash), at most 1,000 and 32 KiB in all. Leave it out to compress the folder at path itself."`
	To    string   `json:"to" maxLength:"1024" doc:"The new .zip, relative to the home: its name ends in .zip, it goes in the folder the files are in, and the name must be free. A name that is taken is refused (409); nothing is replaced."`
}

// WebsiteFileCompressed says what a compress made.
type WebsiteFileCompressed struct {
	Path     string `json:"path" doc:"The new .zip, relative to the home. Only the website's own user can read it (0600), as it may hold the website's settings and passwords; change its permissions in the file manager to let the web server serve it."`
	Files    int    `json:"files" doc:"Files in the .zip."`
	Folders  int    `json:"folders" doc:"Folders in the .zip."`
	Bytes    int64  `json:"bytes" doc:"The size of those files before compressing."`
	Size     int64  `json:"size" doc:"The size of the .zip."`
	Links    int    `json:"links" doc:"Symbolic links left out. A link is never followed, and what it points to is not read."`
	Special  int    `json:"special" doc:"Devices, pipes and sockets left out."`
	Locked   int    `json:"locked" doc:"1 when .lsns, OpenLiteSpeed's working folder, was ticked in the home and left out unread; otherwise 0."`
	Unusable int    `json:"unusable" doc:"Names left out that the file manager cannot show (not UTF-8, a control character, or a path too long or too deep). Use SFTP for them."`
}

// WebsiteFileCopy copies names ticked in one folder into another folder of
// the same website.
type WebsiteFileCopy struct {
	Path  string   `json:"path" maxLength:"1024" doc:"The folder that holds the ticked names, relative to the home; empty for the home itself."`
	Names []string `json:"names" maxItems:"1000" doc:"The names ticked in the folder at path: at least one, each one name (no slash), at most 1,000 and 32 KiB in all."`
	To    string   `json:"to" maxLength:"1024" doc:"The folder to copy into, relative to the home; empty for the home itself. It must be there already and cannot be the folder at path, a ticked folder or a folder inside one. A ticked name it already has refuses the whole copy (409); nothing is replaced."`
}

// WebsiteFileCopied says what a copy made.
type WebsiteFileCopied struct {
	To       string `json:"to" doc:"The folder the names were copied into, relative to the home."`
	Files    int    `json:"files" doc:"Files copied. Each keeps its permissions, without setuid, setgid or sticky bits."`
	Folders  int    `json:"folders" doc:"Folders copied, each with its permissions, without setgid or sticky bits."`
	Bytes    int64  `json:"bytes" doc:"The size of the files copied."`
	Links    int    `json:"links" doc:"Symbolic links left out. A link is never followed, and what it points to is not read or copied."`
	Special  int    `json:"special" doc:"Devices, pipes and sockets left out."`
	Unusable int    `json:"unusable" doc:"Names left out that the file manager cannot show (not UTF-8, a control character, or a path too long or too deep where it is or where its copy would go). Use SFTP for them."`
}

type WebsiteFileMode struct {
	Path string `json:"path" maxLength:"1024"`
	Mode string `json:"mode" doc:"Permission bits as three or four octal digits, such as 644 or 0755. setuid, setgid and sticky are refused."`
}

type websiteFilesInput struct {
	AccountID string `path:"account_id"`
	Path      string `query:"path"`
}
type websiteFolderOutput struct{ Body WebsiteFolder }
type websiteFileTextOutput struct{ Body WebsiteFileText }
type websiteFileOutput struct{ Body WebsiteFile }
type websiteFileSaveInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteFileSave
}
type websiteFilePathInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteFilePath
}
type websiteFileRenameInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteFileRename
}
type websiteFileModeInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteFileMode
}
type websiteFileExtractInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteFileExtract
}
type websiteFileExtractedOutput struct{ Body WebsiteFileExtracted }
type websiteFileCompressInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteFileCompress
}
type websiteFileCompressedOutput struct{ Body WebsiteFileCompressed }
type websiteFileCopyInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteFileCopy
}
type websiteFileCopiedOutput struct{ Body WebsiteFileCopied }

const (
	filesBase = "/api/v1/websites/sites/{account_id}/files"
	// The site's own folder: deleting, renaming or changing its mode here
	// would take the site offline, so the file manager refuses it.
	// OpenLiteSpeed's working folder, .lsns, is locked by the helper's own
	// rule (sitefiles.LockedFolder), which an extract applies to every
	// entry of an archive too.
	siteFolder = "public_html"
	// A save carries up to 1 MiB of text, which JSON can grow to six times
	// that (a control character becomes \u0001).
	maxSaveBody = 6*sitefiles.MaxTextBytes + 16<<10
	filesWait   = 3 * time.Minute  // the broker allows a file operation 2
	transfer    = 16 * time.Minute // and an upload, download, extract, compress or copy 15
	// A compress or a copy names up to 1,000 ticked names, 32 KiB of them,
	// which JSON can grow to six times that ("<" becomes \u003c).
	maxCompressBody = 256 << 10
)

// What the file routes say. Each says what happened, why, and what to do.
const (
	filesNotSetUp      = "The file manager is not set up on this server, so nothing was changed."
	filesSuspended     = "This website is suspended, so its files can be looked at and downloaded but not changed. They can be changed again once whoever runs this server resumes it."
	filesBadPath       = "That path cannot be used. A path is relative to the website's home folder; it cannot start with / or hold .., an empty name, or a control character, and each name is at most 255 bytes. Choose another name."
	filesSiteFolder    = "public_html is the folder the website serves, so the file manager does not delete, rename or change the permissions of it. Change what is inside it instead."
	filesLsns          = ".lsns is OpenLiteSpeed's working folder for this website: the website's PHP keeps its temporary files in .lsns/tmp, and the web server makes the folder again whenever it is gone. So the file manager does not rename, move, delete or change it, or anything in it. Nothing was changed. Your website's files are in public_html."
	filesTooLargeText  = "The file is larger than 1 MB, the most the editor opens or saves. Download it to change it on your computer, then upload it."
	filesTooLargeUp    = "The file is larger than 64 MB, the most one upload can be. Use SFTP for large files."
	filesUploadNeeds   = "The upload must be sent as the file's own bytes with its size (Content-Length), not as a form. Upload it from the Files page."
	filesChanged       = "The file changed after you opened it, so your version was not saved and the newer one is kept. Copy your changes, open the file again, and save them there."
	filesBusy          = "The website is busy: a WordPress install or a restore is writing its files, or four file operations are already running. Nothing was changed. Wait for them to finish, then try again."
	filesNotAnswered   = "The server did not answer, so the panel cannot tell whether the change was made. Reload the folder to see it as it is now."
	filesReadFailed    = "The server did not answer, so the folder or file could not be read. Try again in a minute; if it keeps failing, ask whoever runs this server to check the Sifruno services."
	filesNeedsCheck    = "This website's hosting account has an unfinished change that must be checked first, so nothing runs as its user. Nothing was changed. Ask whoever runs this server to check the hosting account."
	filesRefusedByAcct = "The server refused the request as invalid, so nothing was changed. Reload the page; if it happens again, the panel and the server's services may be different versions."
)

// fileErrorText explains the helper's refusal: why, and what to do next.
var fileErrorText = map[string]struct {
	status int
	detail string
}{
	sitefiles.ErrNotFound:    {404, "That file or folder is not there: it may have been moved or deleted meanwhile. Reload the folder and choose it again."},
	sitefiles.ErrExists:      {409, "A file or folder with that name is already there, so nothing was replaced. Choose another name, or delete the other one first."},
	sitefiles.ErrNotAFolder:  {422, "A name on that path is a file, not a folder. Reload the folder and choose it again."},
	sitefiles.ErrIsAFolder:   {422, "That is a folder, not a file. Open it to see what is inside."},
	sitefiles.ErrNotAFile:    {422, "That is not an ordinary file (it is a device, socket or pipe), so the file manager does not open it. Use SFTP if you need it."},
	sitefiles.ErrIsLink:      {422, "That path is, or goes through, a link. The file manager never follows links, so it does not open, change or write through them. Open the folder the link points to inside the home instead, or delete the link itself."},
	sitefiles.ErrTooLarge:    {413, "The file is larger than the file manager allows: 1 MB for the editor, 1 GB for a download. Use SFTP for it."},
	sitefiles.ErrBinary:      {422, "This file is not plain text (it is not UTF-8, or it holds NUL bytes), so the editor does not open it. Download it instead."},
	sitefiles.ErrChanged:     {409, filesChanged},
	sitefiles.ErrPermission:  {403, "The website's own permissions do not allow this: the file or folder is not readable or writable by the website's user. Change its permissions in the file manager, then try again."},
	sitefiles.ErrQuota:       {507, "The website's disk quota is full, so nothing was written. Delete files the website does not need, then try again. If it needs more space, ask whoever runs this server to raise its quota."},
	sitefiles.ErrNoSpace:     {507, "The server's disk is full, so nothing was written. Ask whoever runs this server to free space."},
	sitefiles.ErrTooDeep:     {422, "The folder is nested too deeply to delete from the panel. Delete the deepest folders first, or use SFTP."},
	sitefiles.ErrUnsupported: {422, "The server's filesystem cannot do this here: it cannot move between two disks, or cannot rename without the risk of replacing a file of the same name. Nothing was replaced. To move a file, download it and upload it in the new place. If this keeps happening, ask whoever runs this server to check this website's filesystem."},
	sitefiles.ErrInvalid:     {422, filesBadPath},
	sitefiles.ErrFailed:      {503, "The file manager could not finish this for a reason the server did not name. Reload the folder to see what changed, then try again."},
	sitefiles.ErrLocked:      {409, filesLsns},
}

// What an extract says. The helper's codes mean more here than for one
// file: which entry of the archive, or which name in the folder, is in the
// way. Every refusal left nothing behind (sitefiles' extract writes into a
// hidden folder and removes it on any failure; only a folder to extract
// into made read-only meanwhile keeps the hidden folder's empty name).
const filesNotAnArchive = "Only .zip, .tar, .tar.gz and .tgz archives can be extracted here, so nothing was extracted. Choose an archive with one of those endings, or use SFTP or SSH for other formats."

var extractErrorText = map[string]struct {
	status int
	detail string
}{
	sitefiles.ErrNotArchive: {422, "The archive could not be read, so nothing was extracted: it is damaged or empty, protected by a password, or packed with a compression the file manager does not read (zip with deflate or no compression, tar, and tar with gzip). Make the archive again in one of those forms, upload it, and try again."},
	sitefiles.ErrUnsafe:     {422, "The archive holds a name that would land outside the folder (it starts with / or holds ..), an empty name, or the same name twice, so nothing was extracted. Archives like this can overwrite other files, so the file manager refuses them whole. Make the archive again from the folder itself, then try again."},
	sitefiles.ErrTooMany:    {413, "The archive lists more than the file manager extracts at once (over 100,000 files and folders, or a list of names over 32 MB), so nothing was extracted. Split it into smaller archives, or extract it over SSH."},
	sitefiles.ErrTooLarge:   {413, "The archive unpacks to more than the file manager allows (1 GB for one file, 4 GB in all, or over 200 times its own size, the mark of an archive built to fill a disk), so nothing was extracted. Split it into smaller archives, or extract it over SSH."},
	sitefiles.ErrExists:     {409, "A name the extract needs is already taken, so nothing was extracted and nothing was replaced: files in the archive are already there, or a file or folder with the new folder's name was made while the archive was being extracted. Tick \"Replace files that are already there\" to replace files of the same name, or extract into a new folder with another name."},
	sitefiles.ErrIsLink:     {422, "The folder to extract into is a link, goes through one, or holds a link where the archive puts a file or folder. The file manager never writes through links, so nothing was extracted. Extract into a new folder, or delete the link first."},
	sitefiles.ErrIsAFolder:  {409, "The archive has a file where that folder already has a folder of the same name, so nothing was extracted. Extract into a new folder, or rename that folder first."},
	sitefiles.ErrNotAFolder: {409, "The archive has a folder where that folder already has a file of the same name, or the place to extract into is a file, so nothing was extracted. Extract into a new folder, or rename that file first."},
	sitefiles.ErrNotAFile:   {409, "The archive has a file where that folder holds a device, socket or pipe of the same name, so nothing was extracted. Extract into a new folder."},
	sitefiles.ErrNotFound:   {404, "The archive, or the folder that should hold the new folder, is not there: it may have been moved or deleted meanwhile. Reload the folder and try again."},
	sitefiles.ErrChanged:    {409, "The archive changed while it was being extracted, so nothing was kept. Wait until it has finished uploading, then try again."},
	sitefiles.ErrPermission: {403, "The website's own permissions do not allow this extract, so nothing was extracted: the website's user cannot read the archive, or cannot write in a folder the extract must change (the folder to extract into, a folder in it where the archive adds or replaces files, or, for a new folder, the folder it would be made in). Change the permissions of the archive or of that folder in the file manager, then try again."},
	sitefiles.ErrQuota:      {507, "The website's disk quota filled up while extracting, so nothing was kept: what was written so far was removed. Delete files the website does not need, or ask whoever runs this server to raise its quota, then try again."},
	sitefiles.ErrNoSpace:    {507, "The server's disk does not have enough free space to unpack the archive safely (an extract keeps some space free for the server's other websites), so nothing was extracted, and anything already unpacked was removed. Ask whoever runs this server to free space, then try again."},
	sitefiles.ErrLocked:     {409, "The extract would write into .lsns, OpenLiteSpeed's working folder for this website: the archive holds files or folders for it, or the folder to extract into is in it. The file manager does not add, change or remove anything there, so nothing was extracted. Extract into a new folder instead, or make the archive again without its .lsns folder."},
}

// What a compress says. Every refusal left nothing behind: sitefiles'
// compress writes the .zip into a hidden file and removes it on any
// failure, its own time limit included.
const (
	filesNotAZip       = "Nothing was compressed: a compress makes a .zip archive, so the new file's name must end in .zip. Choose a name such as blog.zip."
	filesZipBeside     = "Nothing was compressed: the .zip is made in the folder that holds what it compresses (beside a folder, or among the ticked names). Choose a name for it in that folder."
	filesCompressHome  = "Nothing was compressed: the home folder itself cannot be packed into a .zip inside it. Open the home folder, tick the files and folders to compress, and choose Compress."
	filesNoneTicked    = "Nothing was compressed: no file or folder was ticked. Tick at least one, or compress the folder itself from its menu."
	filesTickedName    = "Nothing was compressed: each ticked name must be one file or folder in this folder (not empty, no slash or control character, at most 255 bytes), ticked once, and none may have the .zip's own name. Reload the folder, tick again, and give the .zip a name no ticked file has."
	filesTooManyTicked = "Nothing was compressed: more names are ticked than one compress takes (1,000 names, or 32 KB of names in all). Compress the folder that holds them instead, from its menu."
)

var compressErrorText = map[string]struct {
	status int
	detail string
}{
	sitefiles.ErrChanged:    {409, "A file or folder changed during compression, so no .zip was made. Wait for any writes to finish, reload the folder and try again."},
	sitefiles.ErrExists:     {409, "A file or folder with the .zip's name is already there, or one was made with that name while the files were compressed, so no .zip was made and nothing was replaced. Choose another name for the .zip."},
	sitefiles.ErrNotFound:   {404, "The folder to compress, or a ticked file or folder, is not there: it may have been moved or deleted meanwhile, so nothing was compressed. Reload the folder and choose again."},
	sitefiles.ErrIsLink:     {422, "The folder to compress is a link, or its path goes through one, so nothing was compressed: the file manager never follows links. Compress the folder the link points to inside the home instead. (A link inside the folder, or a ticked link, is only left out.)"},
	sitefiles.ErrNotAFolder: {422, "The folder to compress is a file, or a name on its path is a file, so nothing was compressed. To compress files, tick them and choose Compress."},
	sitefiles.ErrPermission: {403, "The website's own permissions do not allow this compress, so nothing was compressed: the website's user cannot read a file or folder to compress, or cannot write in the folder the .zip goes in. Change their permissions in the file manager, then try again."},
	sitefiles.ErrTooMany:    {413, "There is more than the file manager compresses at once (over 100,000 files, folders and links, or over 32 MB of names), so nothing was compressed. Compress smaller folders one at a time, or use SSH."},
	sitefiles.ErrTooLarge:   {413, "The files add up to more than 4 GB, the most the file manager compresses at once, so nothing was compressed. Compress smaller folders one at a time, or use SSH."},
	sitefiles.ErrTimeLimit:  {413, "Compressing took longer than the file manager allows (13 minutes), so it was stopped and no .zip was made: what was written so far was removed. Compress smaller folders one at a time, or use SSH."},
	sitefiles.ErrQuota:      {507, "The website's disk quota filled up while the .zip was written, so no .zip was made: what was written so far was removed. Delete files the website does not need, or ask whoever runs this server to raise its quota, then try again."},
	sitefiles.ErrNoSpace:    {507, "The server's disk does not have enough free space for the .zip (a compress keeps some space free for the server's other websites), so no .zip was made, and anything already written was removed. Ask whoever runs this server to free space, then try again."},
	sitefiles.ErrLocked:     {409, "The folder to compress is .lsns, OpenLiteSpeed's working folder for this website, or is in it. The file manager does not read or change anything there, so nothing was compressed. Your website's files are in public_html."},
}

// websiteCompressError explains a compress's answer: the helper's code in
// a compress's words where it has them.
func websiteCompressError(err error) error {
	var failed *hostaccounts.FileError
	if errors.As(err, &failed) {
		if known, ok := compressErrorText[failed.Code]; ok {
			return huma.NewError(known.status, known.detail, errors.New("account service: "+err.Error()))
		}
	}
	return websiteFileError(err, true)
}

// checkCompress refuses what a compress cannot do before the account
// service is asked: a .zip that is not one, not in the folder of what it
// compresses, or the folder itself; the home without ticked names; ticked
// names that are not one name each, ticked once, other than the .zip's, or
// more than one compress takes; and anything in OpenLiteSpeed's folder.
func checkCompress(b WebsiteFileCompress) error {
	ticked := b.Names != nil
	if !ticked && b.Path == "" {
		return huma.Error422UnprocessableEntity(filesCompressHome)
	}
	if err := checkFilePath(b.Path, !ticked); err != nil {
		return err
	}
	if err := checkFilePath(b.To, true); err != nil {
		return err
	}
	zipName := path.Base(b.To)
	if sitefiles.ArchiveKind(zipName) != "zip" {
		return huma.Error422UnprocessableEntity(filesNotAZip)
	}
	folder := b.Path
	if !ticked {
		folder = path.Dir(b.Path)
	}
	if folder == "." {
		folder = ""
	}
	if dir := path.Dir(b.To); (dir == "." && folder != "") || (dir != "." && dir != folder) {
		return huma.Error422UnprocessableEntity(filesZipBeside)
	}
	if ticked {
		if len(b.Names) == 0 {
			return huma.Error422UnprocessableEntity(filesNoneTicked)
		}
		total := 0
		for _, n := range b.Names {
			total += len(n)
		}
		if len(b.Names) > sitefiles.MaxCompressNames || total > sitefiles.MaxCompressNameBytes {
			return huma.Error413RequestEntityTooLarge(filesTooManyTicked)
		}
		seen := map[string]bool{zipName: true}
		for _, n := range b.Names {
			if !sitefiles.ValidName(n) || seen[n] {
				return huma.Error422UnprocessableEntity(filesTickedName)
			}
			seen[n] = true
		}
	}
	if why := lockedFile(b.Path, false); why != "" {
		return huma.Error409Conflict(why)
	}
	if !ticked && b.To == b.Path {
		return huma.Error409Conflict(compressErrorText[sitefiles.ErrExists].detail)
	}
	if sitefiles.Validate(sitefiles.Request{Op: sitefiles.OpCompress, Path: b.Path, To: b.To, Names: b.Names}) != nil {
		return huma.Error422UnprocessableEntity(filesBadPath)
	}
	return nil
}

// What a copy says. Every refusal left nothing behind: sitefiles' copy
// writes into a hidden folder and removes it, and any copy it already put
// in place, on any failure, its own time limit included.
const (
	filesCopySame      = "Nothing was copied: the folder to copy into is the folder the files are in. Choose another folder; a copy never replaces anything."
	filesCopyInto      = "Nothing was copied: a folder cannot be copied into itself or into a folder inside it. Choose a folder outside it."
	filesCopyNone      = "Nothing was copied: no file or folder was ticked. Tick at least one, or choose Copy from a file's or folder's menu."
	filesCopyTicked    = "Nothing was copied: each ticked name must be one file or folder in this folder (not empty, no slash or control character, at most 255 bytes), ticked once. Reload the folder and tick again."
	filesCopyTooMany   = "Nothing was copied: more names are ticked than one copy takes (1,000 names, or 32 KB of names in all). Copy the folder that holds them instead, from its menu."
	filesCopyLsns      = "Nothing was copied: .lsns is OpenLiteSpeed's working folder for this website, so the file manager copies nothing out of the home's .lsns and puts nothing there, a folder named .lsns copied into the home included. Your website's files are in public_html; copy into another folder, or rename the folder first."
	filesCopyTakenName = "Nothing was copied and nothing was replaced: %s is already in the folder you chose. Rename or delete it there first, or copy into another folder."
)

var copyErrorText = map[string]struct {
	status int
	detail string
}{
	sitefiles.ErrExists:     {409, "Nothing was copied and nothing was replaced: a ticked name is already in the folder you chose, or one was made there while the files were copied. Rename or delete it there first, or copy into another folder."},
	sitefiles.ErrChanged:    {409, "A ticked file or folder changed while it was copied, so nothing was copied: what was written so far was removed. Wait for any writes to finish, reload the folder and try again."},
	sitefiles.ErrNotFound:   {404, "Nothing was copied: the folder to copy into, the folder the files are in, or a ticked file or folder is not there. It may have been moved or deleted meanwhile. Reload the folder and choose again."},
	sitefiles.ErrIsLink:     {422, "Nothing was copied: the folder to copy into, or the folder the files are in, is a link or its path goes through one, and the file manager never follows links. Choose the folder the link points to inside the home instead. (A link inside a copied folder, or a ticked link, is only left out.)"},
	sitefiles.ErrNotAFolder: {422, "Nothing was copied: the place to copy into, or the folder the files are in, is a file, or a name on its path is a file. Choose a folder."},
	sitefiles.ErrPermission: {403, "The website's own permissions do not allow this copy, so nothing was copied: the website's user cannot read a ticked file or folder, or cannot write in the folder to copy into. Change their permissions in the file manager, then try again."},
	sitefiles.ErrTooMany:    {413, "There is more than the file manager copies at once (over 100,000 files, folders and links, or over 32 MB of names), so nothing was copied. Copy smaller folders one at a time, or use SSH."},
	sitefiles.ErrTooLarge:   {413, "The files add up to more than 4 GB, the most the file manager copies at once, so nothing was copied. Copy smaller folders one at a time, or use SSH."},
	sitefiles.ErrTimeLimit:  {413, "Copying took longer than the file manager allows (13 minutes), so it was stopped and nothing was copied: what was written so far was removed. Copy smaller folders one at a time, or use SSH."},
	sitefiles.ErrQuota:      {507, "The website's disk quota filled up while the files were copied, so nothing was copied: what was written so far was removed. Delete files the website does not need, or ask whoever runs this server to raise its quota, then try again."},
	sitefiles.ErrNoSpace:    {507, "The server's disk does not have enough free space for the copy (a copy keeps some space free for the server's other websites), so nothing was copied, and anything already written was removed. Ask whoever runs this server to free space, then try again."},
	sitefiles.ErrLocked:     {409, filesCopyLsns},
}

// websiteCopyError explains a copy's answer: the helper's code in a copy's
// words where it has them, and for a taken name, which one, when the
// destination still shows it.
func websiteCopyError(ctx context.Context, files hostaccounts.FilesService, accountID string, b WebsiteFileCopy, err error) error {
	var failed *hostaccounts.FileError
	if !errors.As(err, &failed) {
		return websiteFileError(err, true)
	}
	known, ok := copyErrorText[failed.Code]
	if !ok {
		return websiteFileError(err, true)
	}
	technical := errors.New("account service: " + err.Error())
	if failed.Code == sitefiles.ErrExists {
		if name := takenName(ctx, files, accountID, b); name != "" {
			return huma.NewError(known.status, fmt.Sprintf(filesCopyTakenName, strconv.Quote(name)), technical)
		}
	}
	return huma.NewError(known.status, known.detail, technical)
}

// takenName is the first ticked name the destination of a refused copy
// shows, or "" when its list cannot be read or shows none of them (it may
// be past the list's bound, or gone again).
func takenName(ctx context.Context, files hostaccounts.FilesService, accountID string, b WebsiteFileCopy) string {
	list, err := files.ListFiles(ctx, accountID, b.To, siteActor(ctx))
	if err != nil {
		return ""
	}
	there := map[string]bool{}
	for _, e := range list.Entries {
		there[e.Name] = true
	}
	for _, n := range b.Names {
		if there[n] {
			return n
		}
	}
	return ""
}

// checkCopy refuses what a copy cannot do before the account service is
// asked: paths that cannot be used, no ticked names, names that are not
// one name each or ticked twice, more than one copy takes, the same
// folder, a folder into itself, and anything out of or into
// OpenLiteSpeed's folder.
func checkCopy(b WebsiteFileCopy) error {
	if err := checkFilePath(b.Path, false); err != nil {
		return err
	}
	if err := checkFilePath(b.To, false); err != nil {
		return err
	}
	if len(b.Names) == 0 {
		return huma.Error422UnprocessableEntity(filesCopyNone)
	}
	total := 0
	for _, n := range b.Names {
		total += len(n)
	}
	if len(b.Names) > sitefiles.MaxCompressNames || total > sitefiles.MaxCompressNameBytes {
		return huma.Error413RequestEntityTooLarge(filesCopyTooMany)
	}
	seen := map[string]bool{}
	for _, n := range b.Names {
		if !sitefiles.ValidName(n) || seen[n] {
			return huma.Error422UnprocessableEntity(filesCopyTicked)
		}
		seen[n] = true
	}
	req := sitefiles.Request{Op: sitefiles.OpCopy, Path: b.Path, To: b.To, Names: b.Names}
	if sitefiles.CopyLocked(req) {
		return huma.Error409Conflict(filesCopyLsns)
	}
	if b.To == b.Path {
		return huma.Error422UnprocessableEntity(filesCopySame)
	}
	for _, n := range b.Names {
		ticked := path.Join(b.Path, n)
		if b.To == ticked || strings.HasPrefix(b.To, ticked+"/") {
			return huma.Error422UnprocessableEntity(filesCopyInto)
		}
	}
	if sitefiles.Validate(req) != nil {
		return huma.Error422UnprocessableEntity(filesBadPath)
	}
	return nil
}

// websiteFileError explains an answer of the account service. write says
// whether the request could have changed something.
func websiteFileError(err error, write bool) error {
	technical := errors.New("account service: " + err.Error())
	var failed *hostaccounts.FileError
	if errors.As(err, &failed) {
		known, ok := fileErrorText[failed.Code]
		if !ok {
			known = fileErrorText[sitefiles.ErrFailed]
		}
		return huma.NewError(known.status, known.detail, technical)
	}
	return accountFileError(err, write, technical)
}

// websiteExtractError explains an extract's answer: the helper's code in an
// extract's words where it has them.
func websiteExtractError(err error) error {
	var failed *hostaccounts.FileError
	if errors.As(err, &failed) {
		if known, ok := extractErrorText[failed.Code]; ok {
			return huma.NewError(known.status, known.detail, errors.New("account service: "+err.Error()))
		}
	}
	return websiteFileError(err, true)
}

// accountFileError explains a refusal of the account service itself.
func accountFileError(err error, write bool, technical error) error {
	switch {
	case errors.Is(err, hostaccounts.ErrConflict):
		return huma.Error409Conflict(filesBusy, technical)
	case errors.Is(err, hostaccounts.ErrNotFound):
		return huma.Error404NotFound(websiteNotFound, technical)
	case errors.Is(err, hostaccounts.ErrInvalid):
		return huma.Error422UnprocessableEntity(filesRefusedByAcct, technical)
	case errors.Is(err, hostaccounts.ErrBusy):
		return serverBusy(err)
	case errors.Is(err, hostaccounts.ErrRecovery):
		return huma.Error503ServiceUnavailable(filesNeedsCheck, technical)
	case write:
		return huma.Error503ServiceUnavailable(filesNotAnswered, technical)
	default:
		return huma.Error503ServiceUnavailable(filesReadFailed, technical)
	}
}

// filesFor finds the website and its account service. A change needs the
// site to be active; a read works for a suspended site too.
func filesFor(ctx context.Context, o Options, id string, write bool) (hostaccounts.FilesService, hostaccounts.Account, error) {
	site, account, err := findWebsite(ctx, o, id)
	if err != nil {
		return nil, hostaccounts.Account{}, err
	}
	files, ok := o.Accounts.(hostaccounts.FilesService)
	switch {
	case !ok:
		return nil, hostaccounts.Account{}, huma.Error503ServiceUnavailable(filesNotSetUp, errors.New("the panel runs without the Panel helper's file operations"))
	case site.State == partlyDeleted:
		return nil, hostaccounts.Account{}, huma.Error409Conflict(websitePartly)
	case account.State == "recovery_required":
		return nil, hostaccounts.Account{}, huma.Error503ServiceUnavailable(filesNeedsCheck, websiteRecoveryNote)
	case write && account.State == "suspended":
		return nil, hostaccounts.Account{}, huma.Error409Conflict(filesSuspended)
	}
	return files, account, nil
}

func checkFilePath(p string, target bool) error {
	names, ok := sitefiles.SplitPath(p)
	if !ok || (target && len(names) == 0) {
		return huma.Error422UnprocessableEntity(filesBadPath)
	}
	return nil
}

// lockedFile answers why the file manager does not change path, or "" when
// it may. whole: the change renames, moves, deletes or re-permissions path
// itself, not only what is inside it. The site folder is locked as a whole;
// OpenLiteSpeed's folder with everything in it, from and to, by the rule
// the helper applies to an extract's entries (sitefiles.Locked).
func lockedFile(path string, whole bool) string {
	switch {
	case sitefiles.Locked(path):
		return filesLsns
	case whole && path == siteFolder:
		return filesSiteFolder
	}
	return ""
}

// lockedNote is the short reason the Files page shows beside a locked
// entry; the refusal says the rest.
func lockedNote(path string) string {
	switch lockedFile(path, true) {
	case filesLsns:
		return "OpenLiteSpeed's working folder for this website's PHP. The web server makes it, so it is not changed here."
	case filesSiteFolder:
		return "The folder the website serves. Change what is inside it."
	}
	return ""
}

func webFile(e hostaccounts.FileEntry) WebsiteFile {
	return WebsiteFile{Name: e.Name, Type: e.Type, Size: e.Size, Mode: e.Mode, Modified: e.Modified, Version: e.Version}
}

// fileRoutes are the file POSTs that take a JSON body, by their last path
// element, with their fields; upload takes the file's bytes instead.
var fileRoutes = map[string][]wizardField{
	"save":   {{name: "path"}, {name: "content"}, {name: "expected_version"}},
	"folder": {{name: "path"}},
	"rename": {{name: "path"}, {name: "to"}},
	"delete": {{name: "path"}, {name: "trash", flag: true, optional: true}},
	// The trash's changes (website_trash.go).
	"put-back":    {{name: "id"}},
	"purge":       {{name: "id"}},
	"empty-trash": {},
	"mode":        {{name: "path"}, {name: "mode"}},
	"extract":     {{name: "path"}, {name: "to"}, {name: "overwrite", flag: true}},
	// names is a list, which prepareNamesJSON checks.
	"compress": {{name: "path"}, {name: "names"}, {name: "to"}},
	"copy":     {{name: "path"}, {name: "names"}, {name: "to"}},
}

// fileRoute names a file POST: "save", "folder", "rename", "delete",
// "mode", "extract", "compress", "copy", "put-back", "purge", "empty-trash"
// or "upload", or "" for any other
// request.
func fileRoute(r *http.Request) string {
	if r.Method != http.MethodPost {
		return ""
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/websites/sites/")
	parts := strings.Split(rest, "/")
	if !ok || len(parts) != 3 || !websiteAccountID.MatchString(parts[0]) || parts[1] != "files" {
		return ""
	}
	if _, known := fileRoutes[parts[2]]; known || parts[2] == "upload" {
		return parts[2]
	}
	return ""
}

func allowedFileMutation(r *http.Request) bool { return fileRoute(r) != "" }

// prepareFileJSON applies the wizard's strict body rules with this route's
// fields; a save may be up to maxSaveBody. An upload is the file's bytes,
// which its handler reads as a stream.
func prepareFileJSON(w http.ResponseWriter, r *http.Request) bool {
	route := fileRoute(r)
	if route == "upload" {
		return true
	}
	if route == "compress" || route == "copy" {
		return prepareNamesJSON(w, r, route)
	}
	limit := int64(4096)
	if route == "save" {
		limit = maxSaveBody
	}
	return prepareStrictJSONWithin(w, r, fileRoutes[route], limit)
}

// prepareNamesJSON applies the same strict body rules to a compress or a
// copy, whose names are a list: JSON, at most maxCompressBody, one object
// with only path, names and to, each once, path and to text, and names a
// list of text (null is refused). A compress may leave names out to pack
// the folder itself; a copy must send them.
func prepareNamesJSON(w http.ResponseWriter, r *http.Request, route string) bool {
	notList := "names must be a list of the ticked names, each text. Leave it out to compress the folder itself."
	if route == "copy" {
		notList = "names must be a list of the ticked names to copy, each text."
	}
	fail := func(status int, message string) bool {
		operator.WriteError(w, status, "invalid_request", message)
		return false
	}
	ct, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ct != "application/json" || (params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) {
		return fail(415, "Send the request as JSON.")
	}
	// 1,000 names take longer to arrive than a form's few fields.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(30 * time.Second))
	defer http.NewResponseController(w).SetReadDeadline(time.Time{})
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxCompressBody+1))
	if err != nil {
		return fail(400, "The request could not be read.")
	}
	if len(raw) > maxCompressBody {
		return fail(413, "The request is larger than 256 KB.")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' || !utf8.Valid(raw) || !json.Valid(raw) {
		return fail(400, "The request must be one JSON object.")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if _, err := d.Token(); err != nil {
		return fail(400, "The request must be one JSON object.")
	}
	seen := map[string]bool{}
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok {
			return fail(400, "The request must be one JSON object.")
		}
		if key != "path" && key != "names" && key != "to" {
			return fail(422, "The request has a field this form does not use. Send only path, names and to.")
		}
		if seen[key] {
			return fail(422, "The request has the field "+key+" more than once.")
		}
		seen[key] = true
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return fail(400, "The request must be one JSON object.")
		}
		v := bytes.TrimSpace(value)
		if key != "names" {
			if len(v) == 0 || v[0] != '"' {
				return fail(422, key+" must be text.")
			}
			continue
		}
		var items []json.RawMessage
		if bytes.Equal(v, []byte("null")) || json.Unmarshal(v, &items) != nil {
			return fail(422, notList)
		}
		for _, item := range items {
			if t := bytes.TrimSpace(item); len(t) == 0 || t[0] != '"' {
				return fail(422, notList)
			}
		}
	}
	if route == "copy" && (!seen["path"] || !seen["names"] || !seen["to"]) {
		return fail(422, "Send path, names and to: the folder the files are in, the ticked names, and the folder to copy into. Use an empty path or to for the home folder.")
	}
	if !seen["path"] || !seen["to"] {
		return fail(422, "Send both path and to. Use an empty path only for names selected in the home folder.")
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.ContentLength = int64(len(raw))
	return true
}

// fileRouteWait is how long a files request may take to answer, or 0 for
// any other request.
func fileRouteWait(r *http.Request) time.Duration {
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/websites/sites/")
	parts := strings.Split(rest, "/")
	if !ok || len(parts) < 2 || parts[1] != "files" {
		return 0
	}
	if len(parts) == 3 && (parts[2] == "upload" || parts[2] == "download" || parts[2] == "extract" || parts[2] == "compress" || parts[2] == "copy") {
		return transfer
	}
	return filesWait
}

// tokenRefusedSiteFiles are a website's file routes a token may not use:
// every change. Listing, reading and downloading stay open to tokens, as
// backup lists do; a script that writes a site's files could plant code
// the site then runs, which a billing system never needs.
var tokenRefusedSiteFiles = []string{"save", "upload", "folder", "rename", "delete", "mode", "extract", "compress", "copy", "put-back", "purge", "empty-trash"}

func tokenRefusedSiteFile(p string) bool {
	rest, ok := strings.CutPrefix(p, "/api/v1/websites/sites/")
	if !ok {
		return false
	}
	parts := strings.Split(rest, "/")
	return len(parts) >= 3 && parts[1] == "files" && slices.Contains(tokenRefusedSiteFiles, parts[2])
}

// registerWebsiteFiles adds a website's Files page: list, read and save
// through Huma, and upload and download as streams on the mux.
func registerWebsiteFiles(mux *routeMux, a huma.API, o Options) {
	read := func(id, path string) huma.Operation {
		return huma.Operation{OperationID: id, Method: http.MethodGet, Path: path, SkipValidateParams: true}
	}
	change := func(id, action string, maxBody int64) huma.Operation {
		return huma.Operation{OperationID: id, Method: http.MethodPost, Path: filesBase + "/" + action, MaxBodyBytes: maxBody, BodyReadTimeout: 30 * time.Second, SkipValidateBody: true, SkipValidateParams: true}
	}
	huma.Register(a, read("list-website-files", filesBase), func(ctx context.Context, in *websiteFilesInput) (*websiteFolderOutput, error) {
		files, account, err := filesFor(ctx, o, in.AccountID, false)
		if err != nil {
			return nil, err
		}
		if err := checkFilePath(in.Path, false); err != nil {
			return nil, err
		}
		list, err := files.ListFiles(ctx, account.ID, in.Path, siteActor(ctx))
		if err != nil {
			return nil, websiteFileError(err, false)
		}
		out := WebsiteFolder{Path: list.Path, Entries: make([]WebsiteFile, 0, len(list.Entries)), Skipped: list.Skipped, Truncated: list.Truncated}
		if lockedFile(list.Path, false) != "" {
			out.Locked = lockedNote(list.Path)
		}
		for _, e := range list.Entries {
			// The trash has its own view, which is the place to put things
			// back; anything else at its name is shown, so it can be removed.
			if list.Path == "" && e.Name == sitefiles.TrashFolder && e.Type == "folder" {
				continue
			}
			f := webFile(e)
			if list.Path == "" {
				f.Locked = lockedNote(e.Name)
			} else {
				f.Locked = lockedNote(list.Path + "/" + e.Name)
			}
			out.Entries = append(out.Entries, f)
		}
		return &websiteFolderOutput{Body: out}, nil
	})
	huma.Register(a, read("read-website-file", filesBase+"/content"), func(ctx context.Context, in *websiteFilesInput) (*websiteFileTextOutput, error) {
		files, account, err := filesFor(ctx, o, in.AccountID, false)
		if err != nil {
			return nil, err
		}
		if err := checkFilePath(in.Path, true); err != nil {
			return nil, err
		}
		text, err := files.ReadFile(ctx, account.ID, in.Path, siteActor(ctx))
		if err != nil {
			return nil, websiteFileError(err, false)
		}
		return &websiteFileTextOutput{Body: WebsiteFileText{Path: in.Path, File: webFile(text.File), Content: text.Content}}, nil
	})
	huma.Register(a, change("save-website-file", "save", maxSaveBody), func(ctx context.Context, in *websiteFileSaveInput) (*websiteFileOutput, error) {
		b := in.Body
		if err := checkFilePath(b.Path, true); err != nil {
			return nil, err
		}
		if len(b.Content) > sitefiles.MaxTextBytes {
			return nil, huma.Error413RequestEntityTooLarge(filesTooLargeText)
		}
		if !sitefiles.Text([]byte(b.Content)) {
			return nil, huma.Error422UnprocessableEntity(fileErrorText[sitefiles.ErrBinary].detail)
		}
		if b.ExpectedVersion != "" && !versionForm(b.ExpectedVersion) {
			return nil, huma.Error422UnprocessableEntity("expected_version must be the version the editor opened (16 hexadecimal digits), or empty for a new file. Open the file again, then save.")
		}
		if why := lockedFile(b.Path, false); why != "" {
			return nil, huma.Error409Conflict(why)
		}
		files, account, err := filesFor(ctx, o, in.AccountID, true)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, filesWait)
		defer cancel()
		e, err := files.WriteFile(ctx, account.ID, hostaccounts.FileWriteInput{Path: b.Path, Content: b.Content, ExpectedVersion: b.ExpectedVersion}, siteActor(ctx))
		if err != nil {
			return nil, websiteFileError(err, true)
		}
		return &websiteFileOutput{Body: webFile(e)}, nil
	})
	simple := func(action string, call func(context.Context, hostaccounts.FilesService, string, string) (hostaccounts.FileEntry, error)) func(context.Context, string, string, ...string) (*websiteFileOutput, error) {
		return func(ctx context.Context, accountID, path string, more ...string) (*websiteFileOutput, error) {
			if err := checkFilePath(path, true); err != nil {
				return nil, err
			}
			for _, p := range more {
				if err := checkFilePath(p, true); err != nil {
					return nil, err
				}
			}
			if why := lockedFile(path, action != "folder"); why != "" {
				return nil, huma.Error409Conflict(why)
			}
			// A rename's new place: nothing moves into a locked folder.
			for _, p := range more {
				if why := lockedFile(p, false); why != "" {
					return nil, huma.Error409Conflict(why)
				}
			}
			files, account, err := filesFor(ctx, o, accountID, true)
			if err != nil {
				return nil, err
			}
			ctx, cancel := context.WithTimeout(ctx, filesWait)
			defer cancel()
			e, err := call(ctx, files, account.ID, siteActor(ctx))
			if err != nil {
				return nil, websiteFileError(err, true)
			}
			return &websiteFileOutput{Body: webFile(e)}, nil
		}
	}
	huma.Register(a, change("create-website-folder", "folder", 4096), func(ctx context.Context, in *websiteFilePathInput) (*websiteFileOutput, error) {
		return simple("folder", func(ctx context.Context, f hostaccounts.FilesService, id, actor string) (hostaccounts.FileEntry, error) {
			return f.MakeFolder(ctx, id, in.Body.Path, actor)
		})(ctx, in.AccountID, in.Body.Path)
	})
	huma.Register(a, change("rename-website-file", "rename", 4096), func(ctx context.Context, in *websiteFileRenameInput) (*websiteFileOutput, error) {
		if in.Body.To == in.Body.Path || strings.HasPrefix(in.Body.To, in.Body.Path+"/") {
			return nil, huma.Error422UnprocessableEntity("The new path is the same as the old one, or inside it. Choose another place.")
		}
		return simple("rename", func(ctx context.Context, f hostaccounts.FilesService, id, actor string) (hostaccounts.FileEntry, error) {
			return f.RenameFile(ctx, id, in.Body.Path, in.Body.To, actor)
		})(ctx, in.AccountID, in.Body.Path, in.Body.To)
	})
	huma.Register(a, change("delete-website-file", "delete", 4096), func(ctx context.Context, in *websiteFileDeleteInput) (*websiteFileOutput, error) {
		if in.Body.Trash {
			return moveToTrash(ctx, o, in.AccountID, in.Body.Path)
		}
		return simple("delete", func(ctx context.Context, f hostaccounts.FilesService, id, actor string) (hostaccounts.FileEntry, error) {
			return f.DeleteFile(ctx, id, in.Body.Path, actor)
		})(ctx, in.AccountID, in.Body.Path)
	})
	huma.Register(a, change("set-website-file-mode", "mode", 4096), func(ctx context.Context, in *websiteFileModeInput) (*websiteFileOutput, error) {
		if _, ok := sitefiles.ParseMode(in.Body.Mode); !ok {
			return nil, huma.Error422UnprocessableEntity("mode must be three or four octal digits from 000 to 0777, such as 644 or 0755. setuid, setgid and sticky cannot be set here.")
		}
		return simple("mode", func(ctx context.Context, f hostaccounts.FilesService, id, actor string) (hostaccounts.FileEntry, error) {
			return f.SetFileMode(ctx, id, in.Body.Path, in.Body.Mode, actor)
		})(ctx, in.AccountID, in.Body.Path)
	})
	huma.Register(a, change("extract-website-archive", "extract", 4096), func(ctx context.Context, in *websiteFileExtractInput) (*websiteFileExtractedOutput, error) {
		b := in.Body
		if err := checkFilePath(b.Path, true); err != nil {
			return nil, err
		}
		if err := checkFilePath(b.To, false); err != nil {
			return nil, err
		}
		names, _ := sitefiles.SplitPath(b.Path)
		if sitefiles.ArchiveKind(names[len(names)-1]) == "" {
			return nil, huma.Error422UnprocessableEntity(filesNotAnArchive)
		}
		if b.To == b.Path || strings.HasPrefix(b.To, b.Path+"/") {
			return nil, huma.Error422UnprocessableEntity("The folder to extract into cannot be the archive itself or inside it. Choose another folder.")
		}
		if why := lockedFile(b.To, false); why != "" {
			return nil, huma.Error409Conflict(why)
		}
		files, account, err := filesFor(ctx, o, in.AccountID, true)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, transfer)
		defer cancel()
		x, err := files.ExtractArchive(ctx, account.ID, hostaccounts.FileExtractInput{Path: b.Path, To: b.To, Overwrite: b.Overwrite}, siteActor(ctx))
		if err != nil {
			return nil, websiteExtractError(err)
		}
		return &websiteFileExtractedOutput{Body: WebsiteFileExtracted{
			Path: b.To, NewFolder: x.NewFolder, Files: x.Files, Folders: x.Folders, Replaced: x.Replaced, Bytes: x.Bytes,
			Links: x.Links, Special: x.Special, Unusable: x.Unusable, NotPlaced: x.NotPlaced, Denied: x.Denied,
		}}, nil
	})
	huma.Register(a, change("compress-website-files", "compress", maxCompressBody), func(ctx context.Context, in *websiteFileCompressInput) (*websiteFileCompressedOutput, error) {
		b := in.Body
		if err := checkCompress(b); err != nil {
			return nil, err
		}
		files, account, err := filesFor(ctx, o, in.AccountID, true)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, transfer)
		defer cancel()
		x, err := files.CompressFiles(ctx, account.ID, hostaccounts.FileCompressInput{Path: b.Path, Names: b.Names, To: b.To}, siteActor(ctx))
		if err != nil {
			return nil, websiteCompressError(err)
		}
		return &websiteFileCompressedOutput{Body: WebsiteFileCompressed{
			Path: b.To, Files: x.Files, Folders: x.Folders, Bytes: x.Bytes, Size: x.Size,
			Links: x.Links, Special: x.Special, Locked: x.Locked, Unusable: x.Unusable,
		}}, nil
	})
	huma.Register(a, change("copy-website-files", "copy", maxCompressBody), func(ctx context.Context, in *websiteFileCopyInput) (*websiteFileCopiedOutput, error) {
		b := in.Body
		if err := checkCopy(b); err != nil {
			return nil, err
		}
		files, account, err := filesFor(ctx, o, in.AccountID, true)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, transfer)
		defer cancel()
		x, err := files.CopyFiles(ctx, account.ID, hostaccounts.FileCopyInput{Path: b.Path, Names: b.Names, To: b.To}, siteActor(ctx))
		if err != nil {
			return nil, websiteCopyError(ctx, files, account.ID, b, err)
		}
		return &websiteFileCopiedOutput{Body: WebsiteFileCopied{
			To: b.To, Files: x.Files, Folders: x.Folders, Bytes: x.Bytes, Links: x.Links, Special: x.Special, Unusable: x.Unusable,
		}}, nil
	})

	registerWebsiteTrash(a, o, change)

	mux.HandleFunc("GET "+filesBase+"/download", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		q, ok := fileQuery(r.URL.RawQuery, "path")
		if !ok {
			writeFileProblem(w, huma.Error422UnprocessableEntity(filesBadPath))
			return
		}
		if err := checkFilePath(q["path"], true); err != nil {
			writeFileProblem(w, err)
			return
		}
		files, account, err := filesFor(ctx, o, r.PathValue("account_id"), false)
		if err != nil {
			writeFileProblem(w, err)
			return
		}
		extendDeadlines(w, transfer)
		ctx, cancel := context.WithTimeout(ctx, transfer)
		defer cancel()
		e, body, err := files.DownloadFile(ctx, account.ID, q["path"], siteActor(ctx))
		if err != nil {
			writeFileProblem(w, websiteFileError(err, false))
			return
		}
		defer body.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": e.Name}))
		w.Header().Set("Content-Length", strconv.FormatInt(e.Size, 10))
		w.WriteHeader(http.StatusOK)
		// A stream that breaks after the headers ends the response short,
		// which the browser reports as a failed download.
		_, _ = io.CopyN(w, body, e.Size)
	})
	mux.HandleFunc("POST "+filesBase+"/upload", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		q, ok := fileQuery(r.URL.RawQuery, "path", "overwrite")
		overwrite := q["overwrite"] == "true"
		if !ok || (q["overwrite"] != "true" && q["overwrite"] != "false") {
			writeFileProblem(w, huma.Error422UnprocessableEntity("The upload needs path and overwrite (true or false) in its address, and nothing else."))
			return
		}
		if err := checkFilePath(q["path"], true); err != nil {
			writeFileProblem(w, err)
			return
		}
		if why := lockedFile(q["path"], false); why != "" {
			writeFileProblem(w, huma.Error409Conflict(why))
			return
		}
		media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/octet-stream" || len(params) != 0 || r.ContentLength < 0 || len(r.TransferEncoding) != 0 {
			writeFileProblem(w, huma.NewError(http.StatusUnsupportedMediaType, filesUploadNeeds))
			return
		}
		if r.ContentLength > sitefiles.MaxUploadBytes {
			writeFileProblem(w, huma.Error413RequestEntityTooLarge(filesTooLargeUp))
			return
		}
		files, account, err := filesFor(ctx, o, r.PathValue("account_id"), true)
		if err != nil {
			writeFileProblem(w, err)
			return
		}
		extendDeadlines(w, transfer)
		ctx, cancel := context.WithTimeout(ctx, transfer)
		defer cancel()
		body := http.MaxBytesReader(w, r.Body, r.ContentLength)
		e, err := files.UploadFile(ctx, account.ID, hostaccounts.FileUploadInput{Path: q["path"], Size: r.ContentLength, Overwrite: overwrite}, body, siteActor(ctx))
		if err != nil {
			writeFileProblem(w, websiteFileError(err, true))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(webFile(e))
	})
	documentFileTransfers(a)
}

func versionForm(s string) bool {
	if len(s) != 16 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// fileQuery reads a query that holds exactly these keys, each once.
func fileQuery(raw string, keys ...string) (map[string]string, bool) {
	values, err := url.ParseQuery(raw)
	if err != nil || len(values) != len(keys) {
		return nil, false
	}
	out := map[string]string{}
	for _, k := range keys {
		v, ok := values[k]
		if !ok || len(v) != 1 {
			return nil, false
		}
		out[k] = v[0]
	}
	return out, true
}

// extendDeadlines lets a transfer run past the listener's own read and
// write deadlines, up to the transfer's limit.
func extendDeadlines(w http.ResponseWriter, limit time.Duration) {
	rc := http.NewResponseController(w)
	until := time.Now().Add(limit)
	_ = rc.SetReadDeadline(until)
	_ = rc.SetWriteDeadline(until)
}

// writeFileProblem writes a Huma error from a mux handler in the same
// problem form the Huma routes answer with.
func writeFileProblem(w http.ResponseWriter, err error) {
	status, body := http.StatusInternalServerError, any(huma.ErrorModel{Title: "Internal Server Error", Status: 500, Detail: "The panel could not answer."})
	var se huma.StatusError
	if errors.As(err, &se) {
		status, body = se.GetStatus(), se
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// documentFileTransfers describes the two stream routes in the API
// description, as the Huma routes are.
func documentFileTransfers(a huma.API) {
	path := &huma.Param{Name: "path", In: "query", Required: true, Schema: &huma.Schema{Type: "string", MaxLength: intPtr(sitefiles.MaxPathBytes)}, Description: "The file, relative to the website's home folder."}
	id := &huma.Param{Name: "account_id", In: "path", Required: true, Schema: &huma.Schema{Type: "string", Pattern: websiteAccountForm}}
	problem := map[string]*huma.MediaType{"application/problem+json": {Schema: &huma.Schema{Type: "object"}}}
	errorsFor := func(codes ...string) map[string]*huma.Response {
		out := map[string]*huma.Response{}
		for _, c := range codes {
			out[c] = &huma.Response{Description: "A problem: what happened, why and what to do; the Panel helper's own word is in errors[0].message.", Content: problem}
		}
		return out
	}
	download := &huma.Operation{OperationID: "download-website-file", Method: http.MethodGet, Path: filesBase + "/download", Summary: "Download one file of a website's home folder", Description: "Streams the file's bytes as an attachment, at most 1 GiB. Runs as the website's own user; a link is refused, never followed. Admin session or API token.", Parameters: []*huma.Param{id, path}, Responses: errorsFor("403", "404", "409", "413", "422", "503")}
	download.Responses["200"] = &huma.Response{Description: "The file's bytes.", Content: map[string]*huma.MediaType{"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}}
	a.OpenAPI().AddOperation(download)
	overwrite := &huma.Param{Name: "overwrite", In: "query", Required: true, Schema: &huma.Schema{Type: "string", Enum: []any{"true", "false"}}, Description: "true replaces a file of that name; false refuses (409)."}
	upload := &huma.Operation{OperationID: "upload-website-file", Method: http.MethodPost, Path: filesBase + "/upload", Summary: "Upload one file into a website's home folder", Description: "The body is the file's own bytes (application/octet-stream) with a Content-Length of at most 64 MiB, streamed to the website's user, so its disk quota applies. The file appears whole or not at all. Admin session with Origin and CSRF; not an API token.", Parameters: []*huma.Param{id, path, overwrite}, RequestBody: &huma.RequestBody{Required: true, Content: map[string]*huma.MediaType{"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary", MaxLength: intPtr(sitefiles.MaxUploadBytes)}}}}, Responses: errorsFor("403", "404", "409", "413", "415", "422", "503", "507")}
	upload.Responses["200"] = &huma.Response{Description: "The uploaded file.", Content: map[string]*huma.MediaType{"application/json": {Schema: &huma.Schema{Type: "object"}}}}
	a.OpenAPI().AddOperation(upload)
}

func intPtr(n int) *int { return &n }
