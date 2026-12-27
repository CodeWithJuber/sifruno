<?php
// Removes everything webmail keeps of a mailbox that is gone, so the next
// owner of the address does not find the last one's contacts. The host broker
// runs it as webmail's user, before it makes a mailbox and after it deletes
// one or a whole domain:
//
//   php forget.php < addresses
//
// One address a line: name@example.com, or @example.com for every address of
// exactly that domain. Exit 0: nothing of them is left in webmail, also when
// nothing was there. Otherwise one line on standard error says what failed,
// and a database that could not be changed is as it was.
//
// It does not touch the daily copies in backups/ (seven days) and the sign-in
// log (30 days): nobody sees them through webmail.

declare(strict_types=1);

if (PHP_SAPI !== 'cli') {
    http_response_code(404);
    exit;
}
error_reporting(E_ALL);
ini_set('display_errors', '0');

const STATE = '/var/lib/sifruno-webmail';
const PAUSED = '/etc/sifruno/webmail/paused';

/** One plain line for the broker's log. */
function fail(string $why): never
{
    fwrite(STDERR, 'webmail: ' . preg_replace('/[^\x20-\x7e]+/', ' ', $why) . "\n");
    exit(1);
}

/** Opens a database that must be there already: PDO would make an empty one. */
function open(string $file): ?PDO
{
    clearstatcache();
    if (!is_dir(dirname($file)) || !is_writable(dirname($file))) {
        fail('the folder ' . dirname($file) . ' cannot be written');
    }
    if (!file_exists($file)) {
        return null;
    }
    $db = new PDO("sqlite:{$file}", null, null, [
        PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION,
        PDO::ATTR_TIMEOUT => 6,
        PDO::SQLITE_ATTR_OPEN_FLAGS => PDO::SQLITE_OPEN_READWRITE,
    ]);
    // Deleted rows are overwritten, not only marked as free.
    $db->exec('PRAGMA secure_delete = ON');

    return $db;
}

/** What was removed also stands in the file beside the database that holds its last changes. Empties that, unless someone is reading. */
function flush_changes(PDO $db): void
{
    $db->exec('PRAGMA busy_timeout = 0');
    $db->query('PRAGMA wal_checkpoint(TRUNCATE)')->fetchAll();
}

/** SQL that picks the addresses from a column. Every address has one "@", so "@example.com" at the end is that domain alone. */
function of(string $column, array $addresses): array
{
    $where = $values = [];
    foreach ($addresses as $address) {
        if ($address[0] === '@') {
            $where[] = "substr(lower({$column}), ?) = ?";
            $values[] = -strlen($address);
        } else {
            $where[] = "lower({$column}) = ?";
        }
        $values[] = $address;
    }

    return ['(' . implode(' OR ', $where) . ')', $values];
}

function matches(string $name, array $addresses): bool
{
    $name = strtolower($name);
    foreach ($addresses as $address) {
        if ($address[0] === '@' ? str_ends_with($name, $address) : $name === $address) {
            return true;
        }
    }

    return false;
}

/**
 * The open sessions of these users. Roundcube keeps a session as PHP's own
 * session text in base64, with no column that says whose it is. In that text
 * stand user_id|i:7; and username|s:16:"name@example.com";. A session that
 * only quotes such words is of someone else and ends too; that costs one
 * sign-in, and nobody's session is missed.
 */
function sessions(PDO $db, array $ids, array $addresses): array
{
    $found = [];
    foreach ($db->query('SELECT sess_id, vars FROM session') as $row) {
        $text = (string) base64_decode((string) $row['vars'], true);
        $hit = false;
        if (preg_match_all('/user_id\|i:(\d+);/', $text, $m)) {
            $hit = array_intersect($m[1], $ids) !== [];
        }
        if (!$hit && preg_match_all('/username\|s:\d+:"([^"]*)";/', $text, $m)) {
            foreach ($m[1] as $name) {
                $hit = $hit || matches($name, $addresses);
            }
        }
        if ($hit) {
            $found[] = (string) $row['sess_id'];
        }
    }

    return $found;
}

// The installer changes a copy of the database and puts it in the old one's
// place, so what is removed from the old one now would come back.
if (file_exists(PAUSED)) {
    fail('closed for an update, so nothing was removed; try again in a minute, or run the Sifruno installer again if it stays so');
}

$input = (string) stream_get_contents(STDIN, 1 << 20);
$addresses = [];
foreach (explode("\n", strtolower($input)) as $line) {
    $line = trim($line);
    if ($line === '') {
        continue;
    }
    if (!preg_match('/^[a-z0-9.!#$%&\'*+\/=?^_`{|}~-]{0,64}@(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/D', $line)) {
        fail('a line is no address (name@example.com or @example.com); nothing was removed');
    }
    $addresses[] = $line;
}
if ($addresses === [] || strlen($input) >= 1 << 20) {
    fail('give one address a line on standard input, less than 1 MB; nothing was removed');
}

try {
    $files = [];
    if ($db = open(STATE . '/db/roundcube.db')) {
        // Contacts, groups, identities, replies, searches, stored files and
        // caches go with their user.
        $db->exec('PRAGMA foreign_keys = ON');
        // One writer at a time, and nobody signs in between.
        $db->exec('BEGIN IMMEDIATE');
        [$where, $values] = of('username', $addresses);
        $users = $db->prepare("SELECT user_id FROM users WHERE {$where}");
        $users->execute($values);
        $ids = array_map('strval', $users->fetchAll(PDO::FETCH_COLUMN));
        $users->closeCursor();

        foreach (sessions($db, $ids, $addresses) as $session) {
            $db->prepare('DELETE FROM session WHERE sess_id = ?')->execute([$session]);
        }
        // Attachments of messages that were never sent: of these sessions, and
        // of those that ended before, which nothing says any more whose they were.
        $ended = 'FROM uploads WHERE session_id NOT IN (SELECT sess_id FROM session)';
        foreach ($db->query("SELECT metadata {$ended}")->fetchAll(PDO::FETCH_COLUMN) as $metadata) {
            $path = json_decode((string) $metadata, true)['path'] ?? null;
            if (is_string($path) && $path !== '') {
                $files[] = basename($path);
            }
        }
        $db->exec("DELETE {$ended}");
        $last = (int) $db->query('SELECT max(user_id) FROM users')->fetchColumn();
        foreach ($ids as $id) {
            $db->prepare('DELETE FROM users WHERE user_id = ?')->execute([$id]);
        }
        // SQLite gives the highest number again once its row is gone. A request
        // that is running now still has it, and may save its session with it, so
        // a row that is nobody's takes the next number: the "@" of an address
        // is missing in its name, so nobody signs in to it.
        if ((int) $db->query('SELECT max(user_id) FROM users')->fetchColumn() < $last) {
            $db->exec("DELETE FROM users WHERE username = '-'");
            $db->prepare("INSERT INTO users (user_id, username) VALUES (?, '-')")->execute([$last + 1]);
        }
        $db->exec('COMMIT');
        flush_changes($db);
        $db = null;
    }
    // Attachments of a message that was being written. They are in tmp/, and
    // nowhere else.
    foreach ($files as $file) {
        @unlink(STATE . "/tmp/{$file}");
        if (file_exists(STATE . "/tmp/{$file}")) {
            fail('an attachment in ' . STATE . '/tmp could not be removed');
        }
    }
    if ($db = open(STATE . '/db/signin.db')) {
        if ($db->query("SELECT 1 FROM sqlite_master WHERE name = 'attempts'")->fetchColumn()) {
            [$where, $values] = of('mailbox', $addresses);
            $db->prepare("DELETE FROM attempts WHERE {$where}")->execute($values);
            flush_changes($db);
        }
    }
} catch (Throwable $e) {
    // A transaction that did not end is undone.
    fail('the data of an address could not be removed: ' . $e->getMessage());
}
