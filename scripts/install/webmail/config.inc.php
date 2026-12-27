<?php
// Roundcube's configuration, written by Sifruno's installer (install.sh); a
// new run puts this file back. Webmail is for the mailboxes of this server
// only: it opens at the mail server's own name and talks to no other server.
//
// The mail host's name and the secret are in /etc/sifruno/webmail, which only
// root and webmail's user can read. The broker keeps the mail server's public
// certificate there too.

declare(strict_types=1);

$sifrunoSettings = '/etc/sifruno/webmail';
$sifrunoState = '/var/lib/sifruno-webmail';

/** Ends the request with a page that says what happened, why and what to do next. */
$sifrunoStop = static function (string $text): never {
    if (PHP_SAPI === 'cli') {
        fwrite(STDERR, $text . "\n");
        exit(1);
    }
    http_response_code(503);
    header('Content-Type: text/plain; charset=utf-8');
    header('Cache-Control: no-store');
    header('Retry-After: 60');
    exit($text . "\n");
};

$sifrunoRead = static function (string $file) use ($sifrunoSettings): string {
    return trim((string) @file_get_contents("{$sifrunoSettings}/{$file}", false, null, 0, 65536));
};

// The installer is replacing Roundcube's files and its database.
if (PHP_SAPI !== 'cli' && file_exists("{$sifrunoSettings}/paused")) {
    $sifrunoStop('Webmail is being updated, so it is closed for a moment. Your mail is not touched. Try again in a minute.');
}

// Roundcube only logs a plugin that is missing. Without this one nothing
// limits how many passwords a visitor tries, so then nobody signs in.
if (!is_readable(__DIR__ . '/../plugins/sifruno_signin/sifruno_signin.php')
    || !is_readable(__DIR__ . '/../plugins/sifruno_signin/attempts.php')) {
    $sifrunoStop('Webmail is closed: the part that guards its sign-in is missing on this server. Tell your hosting provider to run the Sifruno installer again.');
}

$sifrunoHost = $sifrunoRead('mail_host');
$sifrunoKey = $sifrunoRead('des_key');
if (!preg_match('/^[a-z0-9-]+(\.[a-z0-9-]+)+$/D', $sifrunoHost) || !preg_match('/^[0-9a-f]{64}$/D', $sifrunoKey)) {
    $sifrunoStop('Webmail is closed: its settings on this server cannot be read. Tell your hosting provider to run the Sifruno installer again.');
}

// The certificate the mail server shows now, leaf first. The broker writes it
// each time the certificate changes, so it is read at every request.
$sifrunoPin = '';
if ($sifrunoLeaf = @openssl_x509_read($sifrunoRead('mail-cert.pem'))) {
    $sifrunoPin = (string) openssl_x509_fingerprint($sifrunoLeaf, 'sha256');
}

$config = [];

// Sifruno's sign-in plugin refuses a sign-in while this is false.
$config['sifruno_mail_server_known'] = $sifrunoPin !== '';
$config['sifruno_signin_db'] = "{$sifrunoState}/db/signin.db";

// The mail server is on this computer. A connection counts as the mail
// server's only when it shows exactly the certificate above. That is stricter
// than checking who signed it and for which name, and it also works with the
// server's own self-signed certificate, so those two checks are off. Without
// a certificate to compare with, no server can match a sum of zeros.
$sifrunoTls = ['ssl' => [
    'peer_fingerprint' => ['sha256' => $sifrunoPin !== '' ? $sifrunoPin : str_repeat('0', 64)],
    'verify_peer' => false,
    'verify_peer_name' => false,
]];
$config['imap_host'] = 'ssl://127.0.0.1:993';
$config['imap_conn_options'] = $sifrunoTls;
$config['imap_timeout'] = 30;
$config['smtp_host'] = 'ssl://127.0.0.1:465';
$config['smtp_conn_options'] = $sifrunoTls;
$config['smtp_timeout'] = 30;
$config['smtp_helo_host'] = $sifrunoHost;
// Mail leaves with the mailbox's own address and password.
$config['smtp_user'] = '%u';
$config['smtp_pass'] = '%p';

$config['db_dsnw'] = "sqlite:///{$sifrunoState}/db/roundcube.db?mode=0600";
$config['temp_dir'] = "{$sifrunoState}/tmp";
$config['log_dir'] = "{$sifrunoState}/logs";
$config['log_driver'] = 'file';
// Who signed in from where, for 30 days. Never a password: the logs that
// could hold one (imap_debug, smtp_debug) stay off.
$config['log_logins'] = true;
$config['imap_debug'] = false;
$config['smtp_debug'] = false;
$config['sql_debug'] = false;

// The mailbox's password is in the session, encrypted with this key.
$config['des_key'] = hex2bin($sifrunoKey);
$config['cipher_method'] = 'AES-256-GCM';
$config['session_storage'] = 'db';
$config['session_lifetime'] = 60;
// The website at example.com may set cookies for mail.example.com too, and
// could so put a visitor into a mailbox of its own choice. A browser takes a
// cookie whose name begins with __Host- only from this very host: it must be
// secure, for the path / and without a domain, or it is thrown away.
$config['session_name'] = '__Host-roundcube_sessid';
$config['session_auth_name'] = '__Host-roundcube_sessauth';
$config['session_path'] = '/';
$config['session_domain'] = '';
// Roundcube leaves PHP's own setting alone when its own is empty.
ini_set('session.cookie_domain', '');
// Lax, not Strict: with Strict a link to webmail would always show the
// sign-in page, also to someone who is signed in.
$config['session_samesite'] = 'Lax';
// The web server sends plain http on to https, so cookies are always secure.
$config['use_https'] = true;
$config['x_frame_options'] = 'sameorigin';
$config['trusted_host_patterns'] = [$sifrunoHost];
$config['proxy_whitelist'] = [];
$config['enable_installer'] = false;

// A password manager may fill in the address and the password.
$config['login_autocomplete'] = 2;
$config['login_username_filter'] = 'email';
$config['login_username_maxlen'] = 254;
$config['username_domain'] = '';
// Roundcube's own limit counts only for addresses that signed in here before.
// It would tell which those are, and let anybody shut their owners out.
// sifruno_signin counts for every address alike.
$config['login_rate_limit'] = 0;

$config['product_name'] = 'Webmail';
$config['display_product_info'] = 0;
$config['useragent'] = 'Webmail';
$config['support_url'] = '';

// Nothing about the reader or the mail goes to an outside server: no spelling
// or key service, and pictures in a message only when the reader asks.
$config['enable_spellcheck'] = false;
$config['spellcheck_engine'] = 'pspell';
$config['keyservers'] = [];
$config['show_images'] = 0;
$config['email_dns_check'] = false;
$config['http_received_header'] = false;
// Roundcube would fetch a style sheet a message links to from this server,
// which can reach what the reader's browser cannot. It fetches nothing.
$config['http_client'] = ['handler' => static function (): never {
    throw new RuntimeException('Webmail does not fetch anything from other servers.');
}];

// The folders Stalwart makes in a new mailbox.
$config['drafts_mbox'] = 'Drafts';
$config['sent_mbox'] = 'Sent Items';
$config['junk_mbox'] = 'Junk Mail';
$config['trash_mbox'] = 'Deleted Items';
$config['create_default_folders'] = false;

// Stalwart takes mail only from the mailbox's own address.
$config['identities_level'] = 1;
// 25 MB of attachments grow by a third in a message. Stalwart takes 50 MB
// over IMAP, which keeps the copy in Sent Items, and more over SMTP.
$config['max_message_size'] = '35M';

$config['plugins'] = ['sifruno_signin', 'archive', 'zipdownload', 'markasjunk'];

unset($sifrunoSettings, $sifrunoState, $sifrunoStop, $sifrunoRead, $sifrunoHost, $sifrunoKey, $sifrunoPin, $sifrunoLeaf, $sifrunoTls);
