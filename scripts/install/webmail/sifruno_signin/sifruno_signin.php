<?php
// Sifruno's plugin for Roundcube's sign-in. Webmail tries every password from
// this server's own address, which the mail server never shuts out, so its
// limit on wrong passwords does not work here. This plugin has limits of its
// own (attempts.php), and lets nobody in when it cannot count.
//
// config.inc.php does not run without this file, since Roundcube itself would
// go on without a plugin that is missing.

declare(strict_types=1);

require_once __DIR__ . '/attempts.php';

class sifruno_signin extends rcube_plugin
{
    /** A mailbox as the panel makes one. Nothing else can sign in, so nothing else reaches the mail server. */
    private const MAILBOX = '/^[a-z0-9](?:[a-z0-9._-]{0,62}[a-z0-9])?@(?=.{4,253}$)(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/D';
    /** A log may not fill the disk between two clean-ups. */
    private const LOG_BYTES = 32 << 20;

    private ?sifruno_signin_attempts $attempts = null;
    /** The row that counts this request's try, and whose try it is. */
    private ?int $attempt = null;
    private string $mailbox = '';

    #[Override]
    public function init()
    {
        $this->add_hook('startup', [$this, 'own']);
        $this->add_hook('startup', [$this, 'labels']);
        $this->add_hook('authenticate', [$this, 'before']);
        $this->add_hook('login_after', [$this, 'right']);
        $this->add_hook('login_failed', [$this, 'wrong']);
        $this->add_hook('storage_connect', [$this, 'connect']);
        $this->add_hook('write_log', [$this, 'log']);
    }

    /**
     * Ends a session that is not of the user it names. forget.php ends the
     * sessions of a mailbox that is gone, but a request that was running then
     * saves its own again at its end.
     */
    public function own($args)
    {
        $rcmail = rcmail::get_instance();
        if (!empty($_SESSION['user_id']) && ($_SESSION['username'] ?? '') !== ($rcmail->user->data['username'] ?? null)) {
            $rcmail->kill_session();
        }

        return $args;
    }

    /** The user name is the whole address, so the field says Email, in Roundcube's own translation. */
    public function labels($args)
    {
        $rcmail = rcmail::get_instance();
        $rcmail->load_language(null, [], ['username' => $rcmail->gettext('email')]);

        return $args;
    }

    /** Before the password is tried. */
    public function before($args)
    {
        $this->add_texts('localization/');
        $this->plain_words();

        if (empty($args['valid']) || (string) $args['pass'] === '') {
            // Roundcube tries no password.
            return $args;
        }

        // The same steps as Roundcube's login(), so what is counted is what
        // the mail server is asked about.
        $mailbox = (string) rcube_utils::idn_to_ascii(mb_strtolower((string) $args['user']));
        if (!preg_match(self::MAILBOX, $mailbox)) {
            return $this->refuse($args, $this->gettext('wholeaddress'));
        }
        if (!rcmail::get_instance()->config->get('sifruno_mail_server_known')) {
            return $this->refuse($args, $this->gettext('unreachable'));
        }

        try {
            $this->attempts = new sifruno_signin_attempts((string) rcmail::get_instance()->config->get('sifruno_signin_db'));
            $answer = $this->attempts->take(sifruno_signin_attempts::visitor(self::address()), $mailbox);
        } catch (Throwable $e) {
            rcube::raise_error(['code' => 500, 'message' => 'sifruno_signin cannot count sign-ins, so nobody can sign in: ' . $e->getMessage()], true, false);

            return $this->refuse($args, $this->gettext('cannotcount'));
        }
        if (!isset($answer['id'])) {
            return $this->refuse($args, $this->gettext(['name' => 'toomany' . $answer['limit'], 'vars' => ['wait' => $this->wait($answer['wait'])]]));
        }

        $this->attempt = $answer['id'];
        $this->mailbox = $args['user'] = $mailbox;

        return $args;
    }

    /** After a right password. */
    public function right($args)
    {
        $this->take_back();

        return $args;
    }

    /** After every sign-in that did not work, also one refused above. */
    public function wrong($args)
    {
        if ($this->attempt !== null && $this->no_connection()) {
            $this->take_back();
        }

        return $args;
    }

    /** Without the mail server's certificate there is no server to trust: connect to none. */
    public function connect($args)
    {
        if (!rcmail::get_instance()->config->get('sifruno_mail_server_known')) {
            $args['host'] = '';
        }

        return $args;
    }

    /** The sign-in log has only what was tried, in Sifruno's words: Roundcube's own line repeats headers the visitor wrote. */
    public function log($args)
    {
        $file = rcmail::get_instance()->config->get('log_dir') . "/{$args['name']}.log";
        if (@filesize($file) > self::LOG_BYTES) {
            $args['abort'] = true;
        } elseif ($args['name'] === 'userlogins') {
            if ($this->attempt === null) {
                $args['abort'] = true;
            } else {
                $words = str_starts_with($args['line'], 'Successful') ? 'Signed in'
                    : ($this->no_connection() ? 'Mail server not reached' : 'Wrong password');
                $args['line'] = "{$words}: {$this->mailbox} from " . (self::address() ?: 'unknown');
            }
        }

        return $args;
    }

    /**
     * The address that connected. In REMOTE_ADDR OpenLiteSpeed writes what a
     * header says (X-Forwarded-For and others) when the connection comes from
     * this server itself, so any website here could choose it, or from
     * Cloudflare; the real one is then in PROXY_REMOTE_ADDR.
     */
    private static function address(): string
    {
        return (string) ($_SERVER['PROXY_REMOTE_ADDR'] ?? $_SERVER['REMOTE_ADDR'] ?? '');
    }

    private function refuse(array $args, string $text): array
    {
        return ['abort' => true, 'error' => $text] + $args;
    }

    private function take_back(): void
    {
        try {
            if ($this->attempt !== null) {
                $this->attempts->takeBack($this->attempt);
            }
        } catch (Throwable $e) {
            // It stays counted for a while, which lets nobody in.
            rcube::raise_error(['code' => 500, 'message' => 'sifruno_signin cannot take a try back: ' . $e->getMessage()], true, false);
        }
        $this->attempt = null;
    }

    /** Whether the mail server was not reached, so that no password was sent. */
    private function no_connection(): bool
    {
        return str_starts_with((string) rcmail::get_instance()->get_storage()->get_error_str(), 'Could not connect to');
    }

    private function wait(int $seconds): string
    {
        $minutes = max(1, (int) ceil($seconds / 60));
        if ($minutes <= 90) {
            return $this->gettext(['name' => $minutes === 1 ? 'minute' : 'minutes', 'vars' => ['n' => $minutes]]);
        }

        return $this->gettext(['name' => 'hours', 'vars' => ['n' => (int) ceil($minutes / 60)]]);
    }

    /** Roundcube's own words for a failed sign-in are short ("Login failed."). In English they say more. */
    private function plain_words(): void
    {
        if (str_starts_with((string) ($_SESSION['language'] ?? ''), 'en')) {
            rcmail::get_instance()->load_language(null, [], [
                'loginfailed' => $this->gettext('wrong'),
                'storageerror' => $this->gettext('unreachable'),
                'invalidrequest' => $this->gettext('stale'),
            ]);
        }
    }
}
