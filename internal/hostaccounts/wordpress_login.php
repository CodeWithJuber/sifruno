<?php
// A one-time sign-in to this WordPress. The hosting panel put it here when
// someone pressed "WordPress admin", and removes it a few minutes later. It
// signs in once, within a minute, and is safe to delete.
//
// After __halt_compiler() comes one line of JSON: the SHA-256 of the sign-in's
// secret, when it ends, and the ID of the WordPress user it is for. The secret
// is only in the link, after its #. A browser sends that part to no server, so
// it is in no log: the page below takes it from there and posts it back here.

// Nothing the website's own code prints is sent: this buffer, which that code
// cannot empty or close, answers with $sifruno_answer alone.
$sifruno_answer = '';
ob_start(static function () use (&$sifruno_answer) {
    return $sifruno_answer;
}, 0, 0);
header('Content-Type: text/html; charset=utf-8');
header('Cache-Control: no-store, private');
header('X-LiteSpeed-Cache-Control: no-cache');
header('X-Robots-Tag: noindex');
header('Referrer-Policy: no-referrer');

/** Answers with one plain page, $more being HTML of this file's own, and stops. */
function sifruno_page(int $status, string $what, string $why, string $more = ''): void
{
    global $sifruno_answer, $sifruno_nonce;
    http_response_code($status);
    header("Content-Security-Policy: default-src 'none'; script-src 'nonce-$sifruno_nonce'; style-src 'nonce-$sifruno_nonce'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'");
    $sifruno_answer = "<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">"
        . "<title>$what</title><style nonce=\"$sifruno_nonce\">body{font-family:system-ui,sans-serif;line-height:1.5;max-inline-size:36rem;margin-block:4rem;margin-inline:auto;padding-inline:1rem}</style></head>\n"
        . "<body><main><h1>$what</h1><p>$why</p>$more</main></body></html>\n";
    exit;
}
$sifruno_nonce = bin2hex(random_bytes(16));
const SIFRUNO_AGAIN = '<p><strong>Next step:</strong> go back to the hosting panel and press "WordPress admin" again. You can close this tab.</p>';
const SIFRUNO_OVER = 'This sign-in link no longer works';
const SIFRUNO_OVER_WHY = 'Each link signs in once, and only within a minute of the press. This one was used, has ended, or is not complete.';

if (($_SERVER['REQUEST_METHOD'] ?? '') !== 'POST') {
    if (filesize(__FILE__) <= __COMPILER_HALT_OFFSET__) {
        sifruno_page(403, SIFRUNO_OVER, SIFRUNO_OVER_WHY, SIFRUNO_AGAIN);
    }
    // The secret leaves the address bar and the tab's history before it is sent.
    // data-cfasync: Cloudflare's Rocket Loader leaves this script as it is.
    sifruno_page(200, 'Opening WordPress', 'You are being signed in.', '<form method="post"><input type="hidden" name="secret"></form>'
        . '<noscript><p>This page needs JavaScript, and your browser has it turned off. Turn it on for this website, then go back to the hosting panel and press "WordPress admin" again.</p></noscript>'
        . "<script data-cfasync=\"false\" nonce=\"$sifruno_nonce\">const form = document.forms[0]; form.secret.value = location.hash.slice(1); history.replaceState(null, '', location.pathname); form.submit();</script>");
}

// What waits here is taken away before anything is checked. The lock lets one
// request at a time do that, so of two at once the second finds nothing.
$sifruno_waiting = null;
$sifruno_file = @fopen(__FILE__, 'r+');
if ($sifruno_file && flock($sifruno_file, LOCK_EX)) {
    $sifruno_waiting = json_decode((string) stream_get_contents($sifruno_file, 1024, __COMPILER_HALT_OFFSET__), true);
    if (!ftruncate($sifruno_file, __COMPILER_HALT_OFFSET__)) {
        $sifruno_waiting = null;
    }
    fclose($sifruno_file);
}
$sifruno_secret = $_POST['secret'] ?? '';
$_POST = $_REQUEST = []; // not for the website's own code
if (!is_array($sifruno_waiting) || !is_string($sifruno_secret)
    || !hash_equals((string) ($sifruno_waiting['secret_sha256'] ?? ''), hash('sha256', $sifruno_secret))
    || time() >= (int) ($sifruno_waiting['ends'] ?? 0)) {
    sifruno_page(403, SIFRUNO_OVER, SIFRUNO_OVER_WHY, SIFRUNO_AGAIN);
}
unset($sifruno_file, $sifruno_secret);

// WordPress may be broken. Whatever ends it before the sign-in is done ends
// here, as the first shutdown function: this page, and none of its own.
$sifruno_started = false;
register_shutdown_function(static function () use (&$sifruno_started) {
    if (!$sifruno_started) {
        header_remove('Location');
        header_remove('Set-Cookie');
        sifruno_page(500, 'WordPress could not start', 'You were not signed in: WordPress, or something added to it, stopped with an error. The website\'s error log says which.',
            '<p><strong>Next step:</strong> open the website\'s Logs in the hosting panel and look at the newest errors.</p>');
    }
});
// As during an install, WordPress then loads no plugin and no theme. Those in
// wp-content/mu-plugins, and the cache drop-ins, still load.
define('WP_INSTALLING', true);
require __DIR__ . '/wp-load.php';

$sifruno_user = get_userdata((int) ($sifruno_waiting['user'] ?? 0));
if (!$sifruno_user || !in_array('administrator', (array) $sifruno_user->roles, true)) {
    $sifruno_started = true;
    sifruno_page(403, 'WordPress has no such administrator', 'You were not signed in: the person this link was for is not an administrator of this WordPress any more.', SIFRUNO_AGAIN);
}
if (headers_sent()) {
    exit; // the cookies could not be sent: the page above
}
// As wp-admin decides which cookie it reads. Where https ends at a proxy, the
// plugin that says so is not loaded here, and is_ssl() alone answers no.
wp_set_auth_cookie($sifruno_user->ID, false, is_ssl() || force_ssl_admin());
header('Location: ' . admin_url(), true, 303);
$sifruno_started = true;
exit;
__halt_compiler();
