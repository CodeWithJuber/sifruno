<?php
// Webmail's two databases, for the installer and the daily timer. It runs as
// webmail's user:
//
//   php database.php make       make the databases that are missing
//   php database.php schema     print the schema's number, 0 without one
//   php database.php upgrade    bring Roundcube's to this Roundcube's schema;
//                               the old one is kept in backups/
//   php database.php daily      copy the address books, keep the logs
//                               and the sign-in counts short
//
// It prints what it changed, one line each, and nothing when there was
// nothing to do.

declare(strict_types=1);

if (PHP_SAPI !== 'cli') {
    http_response_code(404);
    exit;
}
error_reporting(E_ALL);
ini_set('display_errors', 'stderr');
umask(0077);

require_once __DIR__ . '/../plugins/sifruno_signin/attempts.php';

const STATE = '/var/lib/sifruno-webmail';
const ROUNDCUBE = STATE . '/db/roundcube.db';
const SIGNIN = STATE . '/db/signin.db';
const BACKUPS = STATE . '/backups';
const COPIES = 7;
const LOG_DAYS = 30;

function fail(string $why): never
{
    fwrite(STDERR, "webmail: {$why}\n");
    exit(1);
}

function open(string $file): PDO
{
    return new PDO("sqlite:{$file}", null, null, [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION, PDO::ATTR_TIMEOUT => 20]);
}

/** Roundcube's own number for its schema: the day of its last change. */
function schema(string $file): int
{
    if (!is_file($file) || filesize($file) === 0) {
        return 0;
    }

    return (int) open($file)->query("SELECT value FROM system WHERE name = 'roundcube-version'")->fetchColumn();
}

/** The schema this Roundcube's files are for. */
function newest(): int
{
    $numbers = array_map(static fn (string $f): int => (int) basename($f, '.sql'), glob(dirname(__DIR__) . '/SQL/sqlite/*.sql') ?: []);

    return $numbers === [] ? fail('this Roundcube has no database files') : max($numbers);
}

/** A database's files: SQLite keeps the last changes in one beside it, and that one belongs to it. */
function move(string $from, string $to): void
{
    foreach (['-wal', '-shm', ''] as $part) {
        @unlink($to . $part);
    }
    foreach (['-wal', '-shm', ''] as $part) {
        if (file_exists($from . $part) && !rename($from . $part, $to . $part)) {
            fail("{$from}{$part} could not be moved to {$to}{$part}");
        }
    }
}

/** Removes a database that is not in use, with the files SQLite keeps beside it. */
function drop(string $file): void
{
    foreach (['', '-wal', '-shm', '-journal'] as $part) {
        @unlink($file . $part);
    }
}

/** Puts the last changes, which SQLite keeps in a file beside a database, into the database itself; false while someone has it open. */
function whole(string $file): bool
{
    try {
        return open($file)->query('PRAGMA journal_mode = DELETE')->fetchColumn() === 'delete';
    } catch (PDOException) {
        return false;
    }
}

/** A whole copy of a database others are using. */
function copy_of(string $from, string $to): PDO
{
    drop($to);
    open($from)->prepare('VACUUM INTO ?')->execute([$to]);
    $copy = open($to);
    if ($copy->query('PRAGMA integrity_check')->fetchColumn() !== 'ok') {
        fail("the copy of {$from} is damaged");
    }

    return $copy;
}

function make(): void
{
    if (schema(ROUNDCUBE) === 0) {
        $new = ROUNDCUBE . '.new';
        drop($new);
        $db = open($new);
        $db->exec((string) file_get_contents(dirname(__DIR__) . '/SQL/sqlite.initial.sql'));
        $db = null;
        if (schema($new) !== newest()) {
            fail('Roundcube\'s SQL/sqlite.initial.sql did not make the database it should');
        }
        move($new, ROUNDCUBE);
        echo "database made\n";
    }
    $had = is_file(SIGNIN);
    new sifruno_signin_attempts(SIGNIN);
    echo $had ? '' : "sign-in counts made\n";
}

/** The change is made on a copy, and the copy takes the old one's place in one step, only when all of it worked. Webmail is closed meanwhile. */
function upgrade(): void
{
    [$old, $new] = [schema(ROUNDCUBE), newest()];
    if ($old === $new) {
        return;
    }
    if ($old === 0 || $old > $new) {
        fail("the database's schema is {$old} and this Roundcube's is {$new}");
    }
    $copy = ROUNDCUBE . '.new';
    copy_of(ROUNDCUBE, $copy);
    $run = proc_open(
        [PHP_BINARY, dirname(__DIR__) . '/bin/updatedb.sh', '--package=roundcube', '--dir=' . dirname(__DIR__) . '/SQL'],
        [['file', '/dev/null', 'r'], STDERR, STDERR],
        $pipes,
        '/',
        // Roundcube takes any setting from the environment.
        ['PATH' => '/usr/bin:/bin', 'ROUNDCUBE_DB_DSNW' => "sqlite:///{$copy}"],
    );
    if ($run === false || proc_close($run) !== 0 || schema($copy) !== $new) {
        drop($copy);
        fail("Roundcube's bin/updatedb.sh could not change the database from schema {$old} to {$new}; the database is as it was");
    }
    $kept = BACKUPS . "/before-schema-{$new}-" . date('Ymd-His') . '.db';
    // The old one gets a second name, which the rename leaves it: there is a
    // database at every moment, also when the server stops in between.
    if (!whole($copy) || !whole(ROUNDCUBE) || !link(ROUNDCUBE, $kept) || !rename($copy, ROUNDCUBE)) {
        drop($copy);
        fail('the changed database could not take the place of the old one, which is as it was; is a page of webmail still open?');
    }
    echo "database changed from schema {$old} to {$new}; the old one is {$kept}\n";
}

/** Removes the oldest of these files but $keep. The names sort by day. */
function keep(string $pattern, int $keep): void
{
    $files = glob($pattern) ?: [];
    sort($files, SORT_STRING);
    foreach (array_slice($files, 0, max(0, count($files) - $keep)) as $file) {
        unlink($file);
    }
}

function daily(): void
{
    // Address books, identities and settings exist nowhere else. Open
    // sessions hold encrypted passwords, so they are not in the copy, and
    // caches only cost room.
    $part = BACKUPS . '/roundcube.part';
    $copy = copy_of(ROUNDCUBE, $part);
    foreach (['session', 'uploads', 'cache', 'cache_shared', 'cache_index', 'cache_thread', 'cache_messages'] as $table) {
        $copy->exec("DELETE FROM {$table}");
    }
    $copy->exec('VACUUM');
    $copy = null;
    move($part, BACKUPS . '/roundcube-' . date('Ymd') . '.db');
    keep(BACKUPS . '/roundcube-*.db', COPIES);
    foreach (glob(BACKUPS . '/before-schema-*') ?: [] as $file) {
        if (filemtime($file) < time() - LOG_DAYS * 86400) {
            unlink($file);
        }
    }

    // One file a day for each log.
    foreach (glob(STATE . '/logs/*.log') ?: [] as $log) {
        if (filesize($log) > 0 && !file_exists($log . '.' . date('Ymd'))) {
            rename($log, $log . '.' . date('Ymd'));
        }
    }
    foreach (glob(STATE . '/logs/*.log.*') ?: [] as $log) {
        if (!preg_match('/\.log\.\d{8}$/', $log) || substr($log, -8) <= date('Ymd', time() - LOG_DAYS * 86400)) {
            unlink($log);
        }
    }

    (new sifruno_signin_attempts(SIGNIN))->clean();
}

try {
    match ($argv[1] ?? '') {
        'make' => make(),
        'schema' => print schema(ROUNDCUBE) . "\n",
        'upgrade' => upgrade(),
        'daily' => daily(),
        default => fail('use make, schema, upgrade or daily'),
    };
} catch (Throwable $e) {
    fail($e->getMessage());
}
