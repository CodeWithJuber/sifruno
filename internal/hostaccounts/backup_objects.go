package hostaccounts

import (
	"bytes"
	"crypto/sha1" // #nosec G505 -- MariaDB's mysql_native_password format, over 128 random bits
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"sifruno/internal/cpsource"
)

// A database's views, triggers, stored routines and events run with the
// rights of the MariaDB user their DEFINER names. A backup keeps them in a
// file of their own beside the dump of the tables and rows, without that
// name, and a restore makes them signed in as the account's own database
// user, so MariaDB itself records that user as their DEFINER. That user has
// neither SUPER nor SET USER, so MariaDB refuses (error 1227) any statement
// that still names someone else.
//
// The file is written here and not by mariadb-dump: 10.11's mariadb-dump
// never ends on a trigger or event whose text holds ";;" (MDEV-27571), and
// writes ones it cannot load again when they hold a comment (MDEV-30295) or
// when a routine ends in one (MDEV-36183). A tenant writes that text.

const (
	// maxDatabaseObjects and the byte limits bound what one database's
	// definitions may take of the broker's memory; the server's own
	// max_allowed_packet (16 MiB) bounds one statement, written here as
	// hexadecimal, twice its length.
	maxDatabaseObjects = 1000
	maxObjectBytes     = 4 << 20
	maxObjectsBytes    = 16 << 20
	maxObjectsFile     = 2*maxObjectsBytes + 4<<20
)

// objectKinds are the kinds a backup keeps, in the order a restore makes
// them: a view may call a function, and MariaDB checks that when the view is
// made; it checks a routine's, trigger's or event's text only when it runs.
var objectKinds = []string{"function", "procedure", "view", "trigger", "event"}

// objectName is one object as the first query lists it.
type objectName struct{ kind, name string }

// label names the object in a message: view "orders". Names are the
// tenant's, so only printable ASCII passes.
func (o objectName) label() string { return o.kind + " " + strconv.QuoteToASCII(o.name) }

// databaseObject is one object as MariaDB prints it, with its DEFINER taken
// out. create is in the character set charset names, as MariaDB stores it.
type databaseObject struct {
	objectName
	create                                []byte
	sqlMode, charset, collation, timeZone string
}

// objectsName is the file's name beside the database's dump.
func objectsName(db string) string { return db + ".objects.sql" }

// listObjectsSQL lists the database's objects, one line each: the kind, a
// tab and the name as hexadecimal. A database that is gone is "missing".
// Triggers come in the order they fire.
func listObjectsSQL(db string) string {
	q := sqlString(db)
	return "SELECT 'missing', '' FROM DUAL WHERE NOT EXISTS (SELECT 1 FROM information_schema.SCHEMATA WHERE SCHEMA_NAME=" + q + ");\n" +
		"SELECT LOWER(ROUTINE_TYPE), HEX(ROUTINE_NAME) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA=" + q + " ORDER BY ROUTINE_TYPE, ROUTINE_NAME;\n" +
		"SELECT 'view', HEX(TABLE_NAME) FROM information_schema.VIEWS WHERE TABLE_SCHEMA=" + q + " ORDER BY TABLE_NAME;\n" +
		"SELECT 'trigger', HEX(TRIGGER_NAME) FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA=" + q + " ORDER BY EVENT_OBJECT_TABLE, ACTION_TIMING, EVENT_MANIPULATION, ACTION_ORDER, TRIGGER_NAME;\n" +
		"SELECT 'event', HEX(EVENT_NAME) FROM information_schema.EVENTS WHERE EVENT_SCHEMA=" + q + " ORDER BY EVENT_NAME;\n"
}

// parseObjectList reads listObjectsSQL's answer. A kind this version does
// not keep (an Oracle-mode package) is refused by name, so nothing is left
// out of a backup in silence.
func parseObjectList(out []byte, db string) ([]objectName, error) {
	items := []objectName{}
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if line == "" {
			continue
		}
		kind, encoded, ok := strings.Cut(line, "\t")
		if kind == "missing" {
			return nil, &BackupError{Step: "database", Detail: "The database " + db + " does not exist."}
		}
		name, err := hex.DecodeString(encoded)
		if !ok || err != nil || len(name) == 0 {
			return nil, &BackupError{Step: "database", Detail: "The list of views, triggers, routines and events in the database " + db + " could not be read."}
		}
		o := objectName{kind, string(name)}
		if strings.HasPrefix(kind, "package") {
			return nil, &BackupError{Step: "database", Detail: "The database " + db + " has an Oracle-mode package, " + strconv.QuoteToASCII(o.name) + ", which backups do not cover yet, so this database cannot be backed up. If the website does not use it, remove it, then back up again."}
		}
		if !slices.Contains(objectKinds, kind) {
			return nil, &BackupError{Step: "database", Detail: "The database " + db + " has a " + o.label() + ", a kind backups do not cover yet, so this database cannot be backed up."}
		}
		items = append(items, o)
	}
	if len(items) > maxDatabaseObjects {
		return nil, &BackupError{Step: "database", Detail: fmt.Sprintf("The database %s has %d views, triggers, routines and events, more than the %d a backup takes of one database.", db, len(items), maxDatabaseObjects)}
	}
	return items, nil
}

// quoteIdentifier backquotes a name; every name goes to MariaDB inside a
// hexadecimal literal, so the client never reads a tenant's text itself.
func quoteIdentifier(name string) string { return "`" + strings.ReplaceAll(name, "`", "``") + "`" }

// immediate is one statement as MariaDB's EXECUTE IMMEDIATE takes it: the
// server reads the bytes as exactly one statement, in character_set_client,
// and the client that carries it sees hexadecimal digits only.
func immediate(statement []byte) string {
	return "EXECUTE IMMEDIATE 0x" + hex.EncodeToString(statement)
}

// showObjectsArgs runs showObjectsSQL as root: as rootSQLArgs, but the
// client escapes tabs and line ends inside values, so each row is one line.
func showObjectsArgs() []string {
	return []string{"--no-defaults", "--protocol=socket", "--socket=" + mariadbSocket, "--user=root", "--default-character-set=utf8mb4", "--batch", "--skip-column-names"}
}

// showObjectsSQL asks for each object's definition. character_set_results
// NULL hands the stored bytes over unchanged. MariaDB prints a view that no
// longer works too (its table is gone, say), but lists no column of it.
func showObjectsSQL(db string, items []objectName) string {
	var b strings.Builder
	b.WriteString("SET SESSION sql_mode='', sql_quote_show_create=1;\nUSE " + quoteIdentifier(db) + ";\nSET character_set_results=NULL;\n")
	for _, o := range items {
		b.WriteString(immediate([]byte("SHOW CREATE "+strings.ToUpper(o.kind)+" "+quoteIdentifier(o.name))) + ";\n")
		if o.kind == "view" {
			b.WriteString("SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=" + sqlString(db) + " AND TABLE_NAME=CONVERT(0x" + hex.EncodeToString([]byte(o.name)) + " USING utf8mb4);\n")
		}
	}
	return b.String()
}

// showColumns says where SHOW CREATE puts each value, by kind: how many
// columns there are, then the index of the statement, its SQL mode, the
// client character set, the connection collation and the time zone; -1 when
// that kind has none.
var showColumns = map[string]struct{ count, create, mode, charset, collation, zone int }{
	"view":      {4, 1, -1, 2, 3, -1},
	"trigger":   {7, 2, 1, 3, 4, -1},
	"function":  {6, 2, 1, 3, 4, -1},
	"procedure": {6, 2, 1, 3, 4, -1},
	"event":     {7, 3, 1, 4, 5, 2},
}

// A routine made under ANSI_QUOTES prints its names in double quotes.
const (
	quotedName    = "`(?:[^`]|``)*`"
	definerName   = "(?:" + quotedName + "|\"(?:[^\"]|\"\")*\")"
	definerClause = "DEFINER=" + definerName + "(?:@" + definerName + ")? "
)

// definerForms are the only ways MariaDB prints each kind; the DEFINER, a
// user or a role, stands between the two groups.
var definerForms = map[string]*regexp.Regexp{
	"view":      regexp.MustCompile("^(CREATE ALGORITHM=(?:UNDEFINED|MERGE|TEMPTABLE) )" + definerClause + "(SQL SECURITY (?:DEFINER|INVOKER) VIEW )"),
	"trigger":   regexp.MustCompile("^(CREATE (?:OR REPLACE )?)" + definerClause + "((?i:TRIGGER)\\s)"),
	"function":  regexp.MustCompile("^(CREATE )" + definerClause + "((?:AGGREGATE )?FUNCTION )"),
	"procedure": regexp.MustCompile("^(CREATE )" + definerClause + "(PROCEDURE )"),
	"event":     regexp.MustCompile("^(CREATE )" + definerClause + "(EVENT )"),
}

var (
	charsetPattern  = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
	sqlModePattern  = regexp.MustCompile(`^[A-Z0-9_,]{0,1000}$`)
	timeZonePattern = regexp.MustCompile(`^[A-Za-z0-9_+:/-]{1,64}$`)
)

// unescapeBatch undoes what the client's --batch does to a value.
func unescapeBatch(s []byte) ([]byte, bool) {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			out = append(out, s[i])
			continue
		}
		i++
		if i == len(s) {
			return nil, false
		}
		switch s[i] {
		case 'n':
			out = append(out, '\n')
		case 't':
			out = append(out, '\t')
		case '0':
			out = append(out, 0)
		case '\\':
			out = append(out, '\\')
		default:
			return nil, false
		}
	}
	return out, true
}

// parseObjects reads showObjectsSQL's answer, one line per object in the
// order asked, and takes each DEFINER out.
func parseObjects(out []byte, db string, items []objectName) ([]databaseObject, error) {
	unreadable := func(o objectName) error {
		return &BackupError{Step: "database", Detail: "The " + o.label() + " in the database " + db + " could not be read in a form a backup can bring back. If the website does not use it, remove it, then back up again."}
	}
	lines := bytes.Split(bytes.TrimSuffix(out, []byte("\n")), []byte("\n"))
	objects := make([]databaseObject, 0, len(items))
	at := 0
	next := func() ([]byte, bool) {
		if at >= len(lines) {
			return nil, false
		}
		at++
		return lines[at-1], true
	}
	for _, o := range items {
		line, ok := next()
		where := showColumns[o.kind]
		raw := bytes.Split(line, []byte("\t"))
		if !ok || len(raw) != where.count {
			return nil, unreadable(o)
		}
		value := func(i int) string {
			if i < 0 {
				return ""
			}
			return string(raw[i])
		}
		name, okName := unescapeBatch(raw[0])
		create, okCreate := unescapeBatch(raw[where.create])
		form := definerForms[o.kind].FindSubmatchIndex(create)
		d := databaseObject{objectName: o, sqlMode: value(where.mode), charset: value(where.charset), collation: value(where.collation), timeZone: value(where.zone)}
		if !okName || !okCreate || string(name) != o.name || form == nil || len(create) > maxObjectBytes ||
			!sqlModePattern.MatchString(d.sqlMode) || !charsetPattern.MatchString(d.charset) || !charsetPattern.MatchString(d.collation) ||
			where.zone >= 0 && !timeZonePattern.MatchString(d.timeZone) {
			return nil, unreadable(o)
		}
		// create[form[3]:form[4]] is the DEFINER clause.
		d.create = append(slices.Clone(create[:form[3]]), create[form[4]:]...)
		if o.kind == "view" {
			columns, ok := next()
			if !ok {
				return nil, unreadable(o)
			}
			if string(columns) == "0" {
				return nil, &BackupError{Step: "database", Detail: "The " + o.label() + " in the database " + db + " no longer works: something it reads, such as a table or a function, is gone, so a backup could not bring it back. Repair or remove the view, then back up again."}
			}
		}
		objects = append(objects, d)
	}
	if at != len(lines) {
		return nil, &BackupError{Step: "database", Detail: "The views, triggers, routines and events in the database " + db + " could not be read."}
	}
	return objects, nil
}

// viewSource finds the tables and views a view reads, as MariaDB prints
// them: after FROM or JOIN, or first inside a bracket.
var viewSource = regexp.MustCompile("(?:from |join |\\()(?:(" + quotedName + ")\\.)?(" + quotedName + ")")

// orderObjects puts the objects in the order a restore makes them: by kind,
// and a view after the views it reads, which MariaDB needs to exist.
func orderObjects(db string, objects []databaseObject) ([]databaseObject, error) {
	out := make([]databaseObject, 0, len(objects))
	for _, kind := range objectKinds {
		group := []databaseObject{}
		for _, o := range objects {
			if o.kind == kind {
				group = append(group, o)
			}
		}
		if kind != "view" {
			out = append(out, group...)
			continue
		}
		index := map[string]int{}
		for i, v := range group {
			index[quoteIdentifier(v.name)] = i
		}
		needs := make([]map[int]bool, len(group))
		for i, v := range group {
			needs[i] = map[int]bool{}
			for _, m := range viewSource.FindAllSubmatch(v.create, -1) {
				if j, ok := index[string(m[2])]; ok && j != i && (len(m[1]) == 0 || string(m[1]) == quoteIdentifier(db)) {
					needs[i][j] = true
				}
			}
		}
		done := map[int]bool{}
		for len(done) < len(group) {
			before := len(done)
			for i, v := range group {
				if done[i] {
					continue
				}
				ready := true
				for j := range needs[i] {
					ready = ready && done[j]
				}
				if ready {
					done[i] = true
					out = append(out, v)
				}
			}
			if len(done) == before {
				names := []string{}
				for i, v := range group {
					if !done[i] {
						names = append(names, strconv.QuoteToASCII(v.name))
					}
				}
				return nil, &BackupError{Step: "database", Detail: backupDetail([]byte("The database " + db + " has views that seem to read each other, so a backup cannot tell which to bring back first: " + strings.Join(names, ", ")))}
			}
		}
	}
	return out, nil
}

// objectsHeader starts the file; the kinds it holds follow. A restore reads
// them to choose the database user before it changes anything.
const objectsHeader = "-- Sifruno database objects 1:"

var objectsHeaderPattern = regexp.MustCompile(`^-- Sifruno database objects 1:((?: (?:function|procedure|view|trigger|event))+)$`)

// objectsGuard stops the file when an administrator loads it: every object
// in it would then belong to that administrator and run with those rights.
// An ordinary user sees only its own rows in this table.
const objectsGuard = `-- Load this file as the website's own database user, never as an
-- administrator: these objects run with the rights of whoever loads them.
DELIMITER ;;
BEGIN NOT ATOMIC
  IF EXISTS (SELECT 1 FROM information_schema.USER_PRIVILEGES WHERE PRIVILEGE_TYPE IN ('SUPER', 'SET USER', 'CREATE USER')) THEN
    SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'Load this file as the website database user, not as an administrator';
  END IF;
END;;
DELIMITER ;
`

// objectsFile writes the ordered objects as SQL any mariadb client loads.
// Each replaces the one of the same name. Dropping it is a statement of its
// own, in utf8mb4, the names' character set; the definition then runs with
// the settings it was first made with.
func objectsFile(objects []databaseObject) []byte {
	held := []string{}
	for _, kind := range objectKinds {
		if slices.ContainsFunc(objects, func(o databaseObject) bool { return o.kind == kind }) {
			held = append(held, kind)
		}
	}
	var b bytes.Buffer
	b.WriteString(objectsHeader + " " + strings.Join(held, " ") + "\n" + objectsGuard)
	for _, o := range objects {
		b.WriteString("-- " + o.label() + "\nSET NAMES utf8mb4;\nSET sql_mode='';\n" +
			immediate([]byte("DROP "+strings.ToUpper(o.kind)+" IF EXISTS "+quoteIdentifier(o.name))) + ";\n" +
			"SET character_set_client=" + o.charset + ", collation_connection=" + o.collation + ", sql_mode='" + o.sqlMode + "'")
		if o.timeZone != "" {
			b.WriteString(", time_zone='" + o.timeZone + "'")
		}
		b.WriteString(";\n" + immediate(o.create) + ";\n")
	}
	return b.Bytes()
}

// objectsFileKinds reads the kinds from the file's first line.
func objectsFileKinds(file []byte) ([]string, bool) {
	first, _, _ := bytes.Cut(file, []byte("\n"))
	m := objectsHeaderPattern.FindSubmatch(first)
	if m == nil {
		return nil, false
	}
	return strings.Fields(string(m[1])), true
}

var (
	objectLabelLine    = regexp.MustCompile(`^-- ((?:function|procedure|view|trigger|event) "[ -~]{1,1000}")$`)
	objectSettingsLine = regexp.MustCompile(`^SET character_set_client=([a-z0-9_]{1,64}), collation_connection=[a-z0-9_]{1,64}, sql_mode='([A-Z0-9_,]{0,1000})'(?:, time_zone='([A-Za-z0-9_+:/-]{1,64})')?;$`)
	objectCreateLine   = regexp.MustCompile(`^EXECUTE IMMEDIATE 0x((?:[0-9a-f]{2})+);$`)
)

// eventZone is a time zone by name that an event in a backup runs in.
type eventZone struct{ event, zone string }

// objectsHere is a backup's objects file as a database here takes it, and
// the named time zones its events run in. names gives the new name of each
// restored database that is called something else here: MariaDB keeps a
// trigger, routine or event as it was typed, and prints the name before a
// function a view calls, so a definition may name the old database, where
// the user that makes it has no right. left names each one that cannot
// follow for certain (renameDatabases), which the file then lacks: made as
// it is, a trigger would stop every change to its table.
func objectsHere(file []byte, names map[string]string) (here []byte, zones []eventZone, left []string) {
	lines := bytes.Split(file, []byte("\n"))
	label := "first definition"
	for i, line := range lines {
		if m := objectLabelLine.FindSubmatch(line); m != nil {
			// A long name written in escapes would fill the message.
			if label = string(m[1]); len(label) > 100 {
				label = label[:97] + "..."
			}
			continue
		}
		set := objectSettingsLine.FindSubmatch(line)
		if set == nil {
			continue
		}
		if zone := string(set[3]); zone != "" && zone != "SYSTEM" && zone[0] != '+' && zone[0] != '-' {
			zones = append(zones, eventZone{label, zone})
		}
		if len(names) == 0 {
			continue
		}
		var create []byte
		if i+1 < len(lines) {
			if m := objectCreateLine.FindSubmatch(lines[i+1]); m != nil {
				create, _ = hex.DecodeString(string(m[1]))
			}
		}
		renamed, ok := renameDatabases(create, string(set[1]), string(set[2]), names)
		if len(create) > 0 && ok {
			lines[i+1] = []byte(immediate(renamed) + ";")
			continue
		}
		// Neither made nor, on the line before its settings, dropped.
		left = append(left, label)
		for _, j := range []int{i - 1, i + 1} {
			if j >= 0 && j < len(lines) {
				lines[j] = nil
			}
		}
	}
	return bytes.Join(lines, []byte("\n")), zones, left
}

// plainCharsets are the client character sets whose every byte below 0x80
// is the ASCII character. In others, such as sjis and gbk, a backquote or
// backslash can be half of a letter.
var plainCharsets = []string{"ascii", "binary", "utf8", "utf8mb3", "utf8mb4", "latin1", "latin2", "latin5", "latin7", "cp850", "cp852", "cp866", "cp1250", "cp1251", "cp1256", "cp1257", "greek", "hebrew", "koi8r", "koi8u"}

// renameDatabases gives a definition the new names of the databases it
// names (names: old to new). Only a name that a dot follows is changed, so
// the text of a string or comment stays. The old name in any other place, as
// a table, a column or an alias, would make that ambiguous: ok is then
// false, as it is for text this cannot read for certain.
func renameDatabases(text []byte, charset, sqlMode string, names map[string]string) (renamed []byte, ok bool) {
	named := false
	for old := range names {
		named = named || bytes.Contains(text, []byte(old))
	}
	if !named {
		return text, true
	}
	if !slices.Contains(plainCharsets, charset) {
		return nil, false
	}
	modes := strings.Split(sqlMode, ",")
	ansi, plainBackslash := slices.Contains(modes, "ANSI_QUOTES"), slices.Contains(modes, "NO_BACKSLASH_ESCAPES")
	out := make([]byte, 0, len(text)+64)
	afterDot := false
	for i := 0; i < len(text); {
		start := i
		if i, ok = skipBlank(text, i); !ok {
			return nil, false
		} else if i > start {
			out = append(out, text[start:i]...)
			continue
		}
		name := ""
		switch c := text[i]; {
		case c == '`' || c == '"' && ansi:
			if name, i, ok = quotedText(text, i, false); !ok {
				return nil, false
			}
		case c == '\'' || c == '"':
			if _, i, ok = quotedText(text, i, !plainBackslash); !ok {
				return nil, false
			}
		case c == '@':
			// A variable's name may hold dots: @olduser_wp.x is one name.
			for i < len(text) && (text[i] == '@' || text[i] == '.' || wordByte(text[i])) {
				i++
			}
			if i < len(text) && i == start+1 && (text[i] == '`' || text[i] == '"' || text[i] == '\'') {
				if _, i, ok = quotedText(text, i, text[i] != '`' && !plainBackslash); !ok {
					return nil, false
				}
			}
		case wordByte(c):
			for i < len(text) && wordByte(text[i]) {
				i++
			}
			name = string(text[start:i])
		default:
			i++
		}
		if to := names[name]; to != "" {
			next := i
			for more := true; more; {
				before := next
				if next, ok = skipBlank(text, next); !ok {
					return nil, false
				}
				more = next > before
			}
			if afterDot || next == len(text) || text[next] != '.' {
				return nil, false
			}
			out = append(out, quoteIdentifier(to)...)
		} else {
			out = append(out, text[start:i]...)
		}
		afterDot = text[start] == '.'
	}
	return out, true
}

// wordByte is a byte of a name or keyword written without quotes.
func wordByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$' || c >= 0x80
}

// skipBlank goes past the white space or the one comment at i. ok is false
// for a comment that MariaDB runs, or that does not end.
func skipBlank(text []byte, i int) (next int, ok bool) {
	if i >= len(text) {
		return i, true
	}
	rest := text[i:]
	switch {
	case rest[0] <= ' ':
		return i + 1, true
	case bytes.HasPrefix(rest, []byte("/*!")), bytes.HasPrefix(rest, []byte("/*M!")):
		return i, false
	case bytes.HasPrefix(rest, []byte("/*")):
		end := bytes.Index(rest[2:], []byte("*/"))
		return i + end + 4, end >= 0
	case rest[0] == '#', bytes.HasPrefix(rest, []byte("--")) && (len(rest) == 2 || rest[2] <= ' '):
		if end := bytes.IndexByte(rest, '\n'); end >= 0 {
			return i + end + 1, true
		}
		return len(text), true
	}
	return i, true
}

// quotedText reads the string or quoted name at i: its text, with a doubled
// quote as one, and where it ends.
func quotedText(text []byte, i int, backslash bool) (value string, next int, ok bool) {
	quote := text[i]
	var b []byte
	for i++; i < len(text); i++ {
		switch {
		case text[i] == '\\' && backslash:
			i++
		case text[i] != quote:
			b = append(b, text[i])
		case i+1 < len(text) && text[i+1] == quote:
			b = append(b, quote)
			i++
		default:
			return string(b), i + 1, true
		}
	}
	return "", i, false
}

// unknownZonesSQL lists the time zones MariaDB does not know: all of them
// while its time zone tables are empty, as on a new server.
func unknownZonesSQL(zones []eventZone) string {
	var b strings.Builder
	for _, z := range zones {
		b.WriteString("SELECT " + sqlString(z.zone) + " FROM DUAL WHERE CONVERT_TZ('2000-01-01 00:00:00', '+00:00', " + sqlString(z.zone) + ") IS NULL;\n")
	}
	return b.String()
}

var clientErrorPattern = regexp.MustCompile(`ERROR [0-9]+ \([0-9A-Z]+\) at line ([0-9]+): [^\n]*`)

// objectsFailure is what the client said about the file: the statement it
// prints is hexadecimal, so the object's name goes in its place.
func objectsFailure(file, out []byte, secrets ...string) string {
	m := clientErrorPattern.FindSubmatch(out)
	if m == nil {
		return backupDetail(out, secrets...)
	}
	text := string(m[0])
	line, _ := strconv.Atoi(string(m[1]))
	label := ""
	for i, l := range bytes.Split(file, []byte("\n")) {
		if i >= line {
			break
		}
		if name, ok := bytes.CutPrefix(l, []byte("-- ")); ok {
			label = string(name)
		}
	}
	return backupDetail([]byte(label+": "+text), secrets...)
}

// objectPrivileges are what the user that makes objects of these kinds
// needs on the database: to drop the old one, make the new one, and run a
// routine a view calls.
func objectPrivileges(kinds []string) []string {
	needs := map[string]bool{}
	for _, kind := range kinds {
		for _, p := range map[string][]string{
			"function": {"CREATE ROUTINE", "ALTER ROUTINE", "EXECUTE"}, "procedure": {"CREATE ROUTINE", "ALTER ROUTINE", "EXECUTE"},
			"view": {"CREATE VIEW", "DROP", "SELECT"}, "trigger": {"TRIGGER"}, "event": {"EVENT"},
		}[kind] {
			needs[p] = true
		}
	}
	out := []string{}
	for p := range needs {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// objectOwners lists the account's database users that may make objects of
// these kinds in the database, one with every privilege first.
func objectOwners(users []cpsource.DatabaseUser, db string, kinds []string) []string {
	needs := objectPrivileges(kinds)
	var all, some []string
	for _, u := range users {
		held := map[string]bool{}
		for _, g := range u.Grants {
			if g.Database == db {
				for _, p := range g.Privileges {
					held[p] = true
				}
			}
		}
		switch {
		case u.Hash == "":
		case held["ALL PRIVILEGES"]:
			all = append(all, u.Name)
		case !slices.ContainsFunc(needs, func(p string) bool { return !held[p] }):
			some = append(some, u.Name)
		}
	}
	return append(all, some...)
}

// nativePasswordHash is the password as mysql_native_password stores it.
func nativePasswordHash(password string) string {
	first := sha1.Sum([]byte(password)) // #nosec G401 -- see the import
	second := sha1.Sum(first[:])        // #nosec G401
	return "*" + strings.ToUpper(hex.EncodeToString(second[:]))
}

// userSignInSQL reads how one database user signs in, as MariaDB keeps it.
func userSignInSQL(user string) string {
	return "SELECT Priv FROM mysql.global_priv WHERE Host='localhost' AND User=" + sqlString(user) + ";\n"
}

// soleNativeHash is the user's password hash when that password is its only
// way in and it has no right on the whole server and is not locked: the
// only kind of user the broker gives a second password for a moment.
func soleNativeHash(raw []byte) (string, bool) {
	var p struct {
		Access json.Number       `json:"access"`
		Plugin string            `json:"plugin"`
		Hash   string            `json:"authentication_string"`
		Or     []json.RawMessage `json:"auth_or"`
		Locked bool              `json:"account_locked"`
	}
	if json.Unmarshal(bytes.TrimSpace(raw), &p) != nil || p.Access != "" && p.Access != "0" || p.Locked ||
		p.Plugin != "mysql_native_password" || !nativeHashPattern.MatchString(p.Hash) {
		return "", false
	}
	// {} in auth_or stands for the method above; MariaDB leaves it there
	// alone after a second one was taken away.
	if len(p.Or) > 1 || len(p.Or) == 1 && string(p.Or[0]) != "{}" {
		return "", false
	}
	return p.Hash, true
}

const changedMark = "changed"

// alterSignInSQL changes how the user signs in only while its own password
// is still the one hash names, so a password the panel sets at the same
// moment is never put back. It prints "changed" when it did. The hashes are
// fixed-form (nativeHashPattern).
func alterSignInSQL(user, hash, condition, methods string) string {
	return whileSignInSQL(user, hash, condition, hash, methods)
}

// replacePasswordSQL gives the user another password, by its hash, while
// its own is still the one hash names.
func replacePasswordSQL(user, hash, password string) string {
	return whileSignInSQL(user, hash, "", password, "")
}

func whileSignInSQL(user, hash, condition, password, methods string) string {
	alter := "ALTER USER " + sqlString(user) + "@'localhost' IDENTIFIED VIA mysql_native_password USING '" + password + "'" + methods
	return "SET @sifruno=(SELECT IF(COUNT(*)=1, " + sqlString(alter) + ", 'DO 0') FROM mysql.global_priv WHERE Host='localhost' AND User=" + sqlString(user) +
		" AND JSON_VALUE(Priv, '$.authentication_string')='" + hash + "'" + condition + ");\n" +
		"EXECUTE IMMEDIATE @sifruno;\nSELECT '" + changedMark + "' FROM DUAL WHERE @sifruno<>'DO 0';\n"
}

// addSignInSQL lets the user sign in with a second, temporary password too;
// its own keeps working, so the website does not notice.
func addSignInSQL(user, hash, temporary string) string {
	return alterSignInSQL(user, hash, "", " OR mysql_native_password USING '"+temporary+"'")
}

// removeSignInSQL takes the temporary password away again.
func removeSignInSQL(user, hash, temporary string) string {
	return alterSignInSQL(user, hash, " AND INSTR(Priv, '"+temporary+"')>0", "")
}

// temporarySignInsSQL finds the users that still have the temporary
// password: the name as hexadecimal, then the user's own hash.
func temporarySignInsSQL(temporary string) string {
	return "SELECT HEX(User), JSON_VALUE(Priv, '$.authentication_string') FROM mysql.global_priv WHERE Host='localhost' AND INSTR(Priv, '" + temporary + "')>0;\n"
}

func parseTemporarySignIns(out []byte) (map[string]string, error) {
	users := map[string]string{}
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if line == "" {
			continue
		}
		encoded, hash, _ := strings.Cut(line, "\t")
		name, err := hex.DecodeString(encoded)
		if err != nil || !validDatabaseName(string(name)) || !nativeHashPattern.MatchString(hash) {
			return nil, errors.New("a database user could not be read")
		}
		users[string(name)] = hash
	}
	return users, nil
}

// functionPolicySQL reads whether MariaDB lets only an administrator make
// functions and triggers: it does while it writes a binary log, unless
// log_bin_trust_function_creators is on.
const functionPolicySQL = "SELECT IF(@@GLOBAL.log_bin=1 AND @@GLOBAL.log_bin_trust_function_creators=0, 'administrators', 'everyone');\n"
