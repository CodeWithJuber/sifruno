package hostaccounts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
)

// MaxSSHKeys bounds one account's key set so the whole request stays inside
// MaxRequestBytes and the record stays inside the store's value bound.
const MaxSSHKeys = 10

const maxSSHKeyLine = 1200

// SSHKey is the public description of one admitted key, with its canonical
// line. A key set is replaced whole (SSHKeysInput), so a caller that adds or
// removes one key must send the others back exactly as they are; Line is
// that text. It is public key material, never a secret.
type SSHKey struct {
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"`
	Comment     string `json:"comment"`
	Line        string `json:"line"`
}

// SSHKeysInput replaces the account's whole key set. An empty list removes
// SFTP access. Each entry is "type base64 [comment]" exactly as ssh-keygen
// prints a .pub file; an options prefix is refused.
type SSHKeysInput struct {
	Keys             []string `json:"keys"`
	ExpectedRevision uint64   `json:"expected_revision"`
	Reason           string   `json:"reason"`
}

// SSHKeysResult returns the updated account with the admitted keys.
type SSHKeysResult struct {
	Account Account  `json:"account"`
	Keys    []SSHKey `json:"keys"`
}

// SSHKeyService is the SFTP key surface of the broker. It is separate from
// Service so existing Service implementations keep compiling; callers that
// need keys assert for it.
type SSHKeyService interface {
	SSHKeys(ctx context.Context, id string) (SSHKeysResult, error)
	SetSSHKeys(ctx context.Context, id string, in SSHKeysInput, actor string) (SSHKeysResult, error)
}

var sshCommentPattern = regexp.MustCompile(`^[A-Za-z0-9@._+=:,/-]+( [A-Za-z0-9@._+=:,/-]+)*$`)
var sshDigestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

// sshKeyOptions is prepended to every key the broker writes. "restrict" turns
// off forwarding, PTY and user rc, and the forced command limits the session
// to the in-process SFTP server, so a key can never yield a shell even if the
// host's sshd policy is later loosened.
const sshKeyOptions = `restrict,command="internal-sftp"`

const sshKeyFileHeader = "# Managed by Sifruno. This file is rewritten from the panel's key list.\n"

// normalizeSSHKey admits one public key line and returns its canonical form
// "type base64[ comment]" with its public description. Only the listed key
// types are accepted, and the blob must be exactly one well-formed key of
// the type the line names, re-encoding to the same base64 text.
func normalizeSSHKey(line string) (string, SSHKey, bool) {
	if len(line) == 0 || len(line) > maxSSHKeyLine || strings.ContainsAny(line, "\x00\r\n\t\"'\\#") {
		return "", SSHKey{}, false
	}
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return "", SSHKey{}, false
	}
	kind, encoded := fields[0], fields[1]
	blob, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || base64.StdEncoding.EncodeToString(blob) != encoded || !validSSHBlob(kind, blob) {
		return "", SSHKey{}, false
	}
	comment := strings.Join(fields[2:], " ")
	if comment != "" && (len(comment) > 80 || !sshCommentPattern.MatchString(comment)) {
		return "", SSHKey{}, false
	}
	canonical := kind + " " + encoded
	if comment != "" {
		canonical += " " + comment
	}
	sum := sha256.Sum256(blob)
	key := SSHKey{Type: kind, Fingerprint: "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:]), Comment: comment, Line: canonical}
	return canonical, key, true
}

// SSHKeyProblem checks one public key line exactly as SetSSHKeys will: the
// key's description when the line is admitted, else what is wrong in words
// for the person who pasted it. The words never quote the line, because a
// private key pasted by mistake must not be shown or stored again.
func SSHKeyProblem(line string) (SSHKey, string) {
	if _, key, ok := normalizeSSHKey(line); ok {
		return key, ""
	}
	return SSHKey{}, sshKeyRefusal(line)
}

const sshKeyTypesAccepted = "The server accepts ed25519, ECDSA (nistp256, nistp384 or nistp521) and RSA keys of 2048 to 4096 bits."

// sshKeyRefusal says why normalizeSSHKey refused a line. It only explains:
// admission is normalizeSSHKey's alone, and a refusal it cannot name still
// gets the last, general answer.
func sshKeyRefusal(line string) string {
	fields := strings.Fields(line)
	switch {
	case strings.Contains(line, "PRIVATE KEY") || strings.HasPrefix(strings.TrimSpace(line), "PuTTY-User-Key-File"):
		return "This is a private key, so it was not saved. Keep it secret, and paste its public key instead: the .pub file next to it."
	case strings.Contains(line, "BEGIN SSH2 PUBLIC KEY"):
		return `This public key is in the SSH2 format that PuTTYgen saves. Paste its one-line OpenSSH form instead, which PuTTYgen shows under "Public key for pasting into OpenSSH authorized_keys file".`
	case strings.ContainsAny(line, "\r\n"):
		return "Paste one key per line."
	case len(fields) == 0:
		return "Paste a public key: one line that starts with ssh-ed25519, ecdsa-sha2- or ssh-rsa."
	}
	kind := fields[0]
	if !sshKeyTypes[kind] {
		for _, f := range fields[1:] {
			if sshKeyTypes[f] {
				return "Remove what comes before the key type (such as restrict or command=). The server puts its own options in front of every key."
			}
		}
		switch {
		case strings.ContainsAny(kind, "=,"):
			return "Remove what comes before the key type (such as restrict or command=). The server puts its own options in front of every key."
		case strings.HasSuffix(kind, "-cert-v01@openssh.com"):
			return "SSH certificates are not accepted. Paste the plain public key. " + sshKeyTypesAccepted
		case strings.HasPrefix(kind, "sk-"):
			return "Security key (FIDO) keys are not accepted. " + sshKeyTypesAccepted
		case kind == "ssh-dss":
			return "DSA keys are not accepted. " + sshKeyTypesAccepted + " To make a new key: ssh-keygen -t ed25519."
		}
		return "This is not a public key line the server accepts: the line starts with the key's type. " + sshKeyTypesAccepted
	}
	if len(fields) < 2 {
		return "The key text is missing: after the type comes a long run of letters and digits. Copy the whole line again."
	}
	blob, err := base64.StdEncoding.DecodeString(fields[1])
	if err != nil || base64.StdEncoding.EncodeToString(blob) != fields[1] {
		return "The key text is not valid: it is cut short or was changed. Copy the whole line again."
	}
	if !validSSHBlob(kind, blob) {
		if name, _, ok := sshString(blob); ok && string(name) != kind {
			return "The key text is not a valid " + kind + " key: it holds another type. Copy the whole line again."
		}
		if bits, ok := sshRSABits(kind, blob); ok && (bits < 2048 || bits > 4096) {
			return fmt.Sprintf("This RSA key has %d bits. The server accepts RSA keys of 2048 to 4096 bits; a new ed25519 key is better: ssh-keygen -t ed25519.", bits)
		}
		return "The key text is not valid: it is cut short or was changed. Copy the whole line again."
	}
	comment := strings.Join(fields[2:], " ")
	switch {
	case len(line) > maxSSHKeyLine:
		return "The line is longer than 1200 characters, which no accepted key needs. Shorten the comment after the key, or copy the line again."
	case strings.ContainsAny(line, "\t"):
		return "Separate the parts of the line with spaces, not tabs."
	case comment != "" && (len(comment) > 80 || !sshCommentPattern.MatchString(comment)):
		return "The comment after the key may have up to 80 characters: letters A to Z, digits, spaces and @ . _ + = : , / -. Change it or remove it."
	}
	return "This line is not a public key the server accepts. Copy the line from the .pub file again."
}

// sshRSABits is the modulus size of an RSA blob that is well formed apart
// from its size.
func sshRSABits(kind string, blob []byte) (int, bool) {
	if kind != "ssh-rsa" {
		return 0, false
	}
	_, rest, ok := sshString(blob)
	if !ok {
		return 0, false
	}
	e, rest, ok := sshString(rest)
	if !ok {
		return 0, false
	}
	n, rest, ok := sshString(rest)
	if !ok || len(rest) != 0 {
		return 0, false
	}
	if _, ok := sshPositiveInt(e); !ok {
		return 0, false
	}
	return sshPositiveInt(n)
}

// normalizeSSHKeys admits a whole key set: bounded, no duplicates by
// fingerprint, canonical order preserved as given.
func normalizeSSHKeys(lines []string) ([]string, []SSHKey, bool) {
	if len(lines) > MaxSSHKeys {
		return nil, nil, false
	}
	canonical := make([]string, 0, len(lines))
	keys := make([]SSHKey, 0, len(lines))
	seen := map[string]bool{}
	for _, line := range lines {
		c, key, ok := normalizeSSHKey(line)
		if !ok || seen[key.Fingerprint] {
			return nil, nil, false
		}
		seen[key.Fingerprint] = true
		canonical = append(canonical, c)
		keys = append(keys, key)
	}
	return canonical, keys, true
}

// sshKeysDigest names a key set in the operation journal without copying the
// keys into audit rows.
func sshKeysDigest(canonical []string) string {
	sum := sha256.Sum256([]byte(strings.Join(canonical, "\n")))
	return hex.EncodeToString(sum[:])
}

// renderAuthorizedKeys is the exact file content for a canonical key set.
func renderAuthorizedKeys(canonical []string) []byte {
	var b bytes.Buffer
	b.WriteString(sshKeyFileHeader)
	for _, line := range canonical {
		b.WriteString(sshKeyOptions)
		b.WriteByte(' ')
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// sshString reads one RFC 4251 string and returns it with the rest.
func sshString(b []byte) ([]byte, []byte, bool) {
	if len(b) < 4 {
		return nil, nil, false
	}
	n := binary.BigEndian.Uint32(b)
	if uint64(n) > uint64(len(b)-4) {
		return nil, nil, false
	}
	return b[4 : 4+n], b[4+n:], true
}

// sshPositiveInt checks an RFC 4251 mpint is positive and minimally encoded
// and returns its bit length.
func sshPositiveInt(b []byte) (int, bool) {
	if len(b) == 0 || b[0]&0x80 != 0 {
		return 0, false
	}
	if b[0] == 0 {
		if len(b) == 1 || b[1]&0x80 == 0 {
			return 0, false
		}
		b = b[1:]
	}
	bits := (len(b) - 1) * 8
	for top := b[0]; top != 0; top >>= 1 {
		bits++
	}
	return bits, true
}

func validSSHBlob(kind string, blob []byte) bool {
	name, rest, ok := sshString(blob)
	if !ok || string(name) != kind {
		return false
	}
	switch kind {
	case "ssh-ed25519":
		key, rest, ok := sshString(rest)
		return ok && len(key) == 32 && len(rest) == 0
	case "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521":
		curve, rest, ok := sshString(rest)
		if !ok || string(curve) != strings.TrimPrefix(kind, "ecdsa-sha2-") {
			return false
		}
		point, rest, ok := sshString(rest)
		size := map[string]int{"nistp256": 65, "nistp384": 97, "nistp521": 133}[string(curve)]
		// Uncompressed points only, as OpenSSH writes them.
		return ok && len(rest) == 0 && len(point) == size && point[0] == 4
	case "ssh-rsa":
		e, rest, ok := sshString(rest)
		if !ok {
			return false
		}
		n, rest, ok := sshString(rest)
		if !ok || len(rest) != 0 {
			return false
		}
		eBits, eOK := sshPositiveInt(e)
		nBits, nOK := sshPositiveInt(n)
		return eOK && nOK && eBits >= 2 && eBits <= 33 && nBits >= 2048 && nBits <= 4096
	}
	return false
}
