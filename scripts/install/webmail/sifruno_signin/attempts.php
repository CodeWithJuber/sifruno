<?php
// Counts the passwords tried at webmail's sign-in page. It needs only PDO, so
// the plugin, the daily clean-up and the tests use the same code.

declare(strict_types=1);

/**
 * One row for each password tried: when, from where and for which mailbox. A
 * row is written before the password is tried and taken back when it was
 * right, so tries that run at the same time cannot pass a limit together.
 */
final class sifruno_signin_attempts
{
    /**
     * column => [seconds, most wrong passwords in that time]. One person
     * mistypes a few times. A mailbox is also counted over all visitors, so
     * that many computers together do not get more tries at it.
     */
    private const LIMITS = [
        ['visitor', 900, 10],
        ['visitor', 86400, 100],
        ['mailbox', 3600, 50],
    ];
    /** No limit looks further back, so older rows go. */
    private const KEEP = 86400;

    private PDO $db;

    /** Opens the database and makes it when it is not there; throws when it cannot be written. */
    public function __construct(string $file)
    {
        $mask = umask(0077);
        try {
            $this->db = new PDO('sqlite:' . $file, null, null, [
                PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION,
                // How long to wait while another request writes.
                PDO::ATTR_TIMEOUT => 5,
            ]);
            if ((int) $this->db->query('PRAGMA user_version')->fetchColumn() === 0) {
                $this->useLog();
                $this->write(function (): void {
                    $this->db->exec('CREATE TABLE IF NOT EXISTS attempts ('
                        . 'id INTEGER PRIMARY KEY AUTOINCREMENT, at INTEGER NOT NULL, visitor TEXT NOT NULL, mailbox TEXT NOT NULL)');
                    foreach (['visitor', 'mailbox'] as $column) {
                        $this->db->exec("CREATE INDEX IF NOT EXISTS attempts_{$column} ON attempts ({$column}, at)");
                    }
                    $this->db->exec('CREATE INDEX IF NOT EXISTS attempts_at ON attempts (at)');
                    $this->db->exec('PRAGMA user_version = 1');
                });
            }
        } finally {
            umask($mask);
        }
    }

    /**
     * Counts one try, unless a limit is reached. Answers its number, for
     * takeBack, or which limit ('visitor' or 'mailbox') and how many seconds
     * until the next try.
     *
     * @return array{id: int}|array{limit: string, wait: int}
     */
    public function take(string $visitor, string $mailbox, ?int $now = null): array
    {
        $now ??= time();
        $of = ['visitor' => $visitor, 'mailbox' => $mailbox];

        return $this->write(function () use ($now, $of): array {
            $this->old($now);
            $reached = ['limit' => '', 'wait' => 0];
            foreach (self::LIMITS as [$column, $seconds, $most]) {
                // The newest tries but $most - 1: when that one is too old to
                // count, there is room for another.
                $row = $this->db->prepare("SELECT at FROM attempts WHERE {$column} = ? AND at > ? ORDER BY at DESC LIMIT 1 OFFSET " . ($most - 1));
                $row->execute([$of[$column], $now - $seconds]);
                $at = $row->fetchColumn();
                $row->closeCursor();
                if ($at !== false && ($wait = min($seconds, (int) $at + $seconds - $now)) > $reached['wait']) {
                    $reached = ['limit' => $column, 'wait' => $wait];
                }
            }
            if ($reached['wait'] > 0) {
                return $reached;
            }
            $this->db->prepare('INSERT INTO attempts (at, visitor, mailbox) VALUES (?, ?, ?)')
                ->execute([$now, $of['visitor'], $of['mailbox']]);

            return ['id' => (int) $this->db->lastInsertId()];
        });
    }

    /** The password was right, or none was tried after all. */
    public function takeBack(int $id): void
    {
        $this->write(fn () => $this->db->prepare('DELETE FROM attempts WHERE id = ?')->execute([$id]));
    }

    /** Removes the rows no limit looks at any more. */
    public function clean(?int $now = null): void
    {
        $this->write(fn () => $this->old($now ?? time()));
    }

    /** A visitor's address as it is counted: IPv4 whole, IPv6 by its /64, which one connection has all of. */
    public static function visitor(string $address): string
    {
        $raw = @inet_pton($address);
        if ($raw === false) {
            return 'unknown';
        }
        // An IPv4 address written as an IPv6 one.
        if (strlen($raw) === 16 && str_starts_with($raw, str_repeat("\0", 10) . "\xff\xff")) {
            $raw = substr($raw, 12);
        }
        if (strlen($raw) === 4) {
            return (string) inet_ntop($raw);
        }

        return inet_ntop(substr($raw, 0, 8) . str_repeat("\0", 8)) . '/64';
    }

    /** Rows from the future are of a clock that was put right since. */
    private function old(int $now): void
    {
        $this->db->prepare('DELETE FROM attempts WHERE at <= ? OR at > ?')->execute([$now - self::KEEP, $now + self::KEEP]);
    }

    /** Lets requests read while one writes. SQLite does not wait by itself when another request is making this change. */
    private function useLog(): void
    {
        for ($tries = 50; ; $tries--) {
            try {
                $this->db->exec('PRAGMA journal_mode = WAL');

                return;
            } catch (PDOException $e) {
                if ($tries === 0) {
                    throw $e;
                }
                usleep(100_000);
            }
        }
    }

    /** Runs $work alone: BEGIN IMMEDIATE lets one writer in, before it reads. */
    private function write(callable $work): mixed
    {
        $this->db->exec('BEGIN IMMEDIATE');
        try {
            $answer = $work();
            $this->db->exec('COMMIT');

            return $answer;
        } catch (Throwable $e) {
            try {
                $this->db->exec('ROLLBACK');
            } catch (Throwable) {
                // SQLite rolled back already.
            }
            throw $e;
        }
    }
}
