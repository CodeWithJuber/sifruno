<?php
/**
 * Runs the Sifruno WHMCS module's functions on the dev VM against the real
 * panel and broker. `proof.sh whmcs-module` runs it through
 * whmcs-module.guest.sh with the VM's lsphp CLI; WHMCS itself is replaced by
 * integrations/whmcs/tests/stubs.php. The tokens come from files; the
 * WordPress password, the client's panel password, its authenticator secret
 * and the sign-in links live only in this process. None is printed.
 *   php whmcs-module.drive.php DIR PORT CA_FILE TOKEN_FILE SIGN_IN_TOKEN_FILE
 *     DOMAIN OTHER_DOMAIN PLAN
 * DIR holds modules/, tests/stubs.php and tests/stubs-db.php, beside the
 * panel's state/ and panel.log; the panel serves HTTPS on 127.0.0.1:PORT.
 * OTHER_DOMAIN is a website no client has, and PLAN a plan of 3072 MiB, 77
 * processes, 1536 MiB of memory and 200% CPU. Runs as root: what the server
 * enforces is read from XFS and systemd. Exits with the number of failed
 * checks.
 */

declare(strict_types=1);

[, $dir, $port, $ca, $tokenFile, $signInFile, $domain, $otherDomain, $plan] = $argv + array_fill(0, 9, '');
require $dir . '/tests/stubs.php';
require $dir . '/modules/servers/sifruno/sifruno.php';

$fails = 0;
function check(string $name, bool $ok, string $detail = ''): void
{
    global $fails;
    echo ($ok ? 'PASS' : 'FAIL') . '  ' . $name . (!$ok && $detail !== '' ? ' (' . $detail . ')' : '') . "\n";
    if (!$ok) {
        $fails++;
    }
}

/**
 * Asks OpenLiteSpeed on this VM for the site: [status, headers, body].
 */
function site(string $domain, string $path = '/', ?array $form = null): array
{
    $handle = curl_init('http://127.0.0.1' . $path);
    $options = [CURLOPT_HTTPHEADER => ['Host: ' . $domain], CURLOPT_RETURNTRANSFER => true, CURLOPT_HEADER => true, CURLOPT_TIMEOUT => 60];
    if ($form !== null) {
        $options[CURLOPT_POSTFIELDS] = http_build_query($form);
        $options[CURLOPT_COOKIE] = 'wordpress_test_cookie=WP%20Cookie%20check';
    }
    curl_setopt_array($handle, $options);
    $out = (string) curl_exec($handle);
    $status = (int) curl_getinfo($handle, CURLINFO_RESPONSE_CODE);
    $split = (int) curl_getinfo($handle, CURLINFO_HEADER_SIZE);
    curl_close($handle);
    return [$status, substr($out, 0, $split), substr($out, $split)];
}

/** The site's answer settles after a web server reload; ask a few times. */
function siteAnswers(string $domain, callable $expected): bool
{
    for ($i = 0; $i < 30; $i++) {
        if ($expected(site($domain))) {
            return true;
        }
        sleep(2);
    }
    return false;
}

/**
 * One request to the panel as a browser on the HTTPS listener makes it, with
 * a cookie jar of its own: [status, decoded body].
 */
function panel(string $method, string $path, ?array $body, ?string $jar, array $headers = []): array
{
    global $port, $ca;
    $handle = curl_init('https://127.0.0.1:' . $port . $path);
    $headers[] = 'Origin: https://127.0.0.1:' . $port;
    $options = [CURLOPT_CUSTOMREQUEST => $method, CURLOPT_RETURNTRANSFER => true, CURLOPT_CAINFO => $ca, CURLOPT_TIMEOUT => 120];
    if ($body !== null) {
        $options[CURLOPT_POSTFIELDS] = json_encode((object) $body);
        $headers[] = 'Content-Type: application/json';
    }
    if ($jar !== null) {
        $options[CURLOPT_COOKIEJAR] = $jar;
        $options[CURLOPT_COOKIEFILE] = $jar;
    }
    curl_setopt_array($handle, $options + [CURLOPT_HTTPHEADER => $headers]);
    $out = (string) curl_exec($handle);
    $status = (int) curl_getinfo($handle, CURLINFO_RESPONSE_CODE);
    curl_close($handle);
    $data = json_decode($out, true);
    return [$status, is_array($data) ? $data : []];
}

/**
 * What the server itself enforces for a website's Linux user: its XFS hard
 * block limit in MiB, and its systemd slice. Null when either cannot be read,
 * so that no check passes on an empty answer.
 */
function enforced(string $username): ?array
{
    $user = function_exists('posix_getpwnam') ? posix_getpwnam($username) : false;
    $uid = $user !== false ? (int) $user['uid'] : (int) trim((string) shell_exec('id -u ' . escapeshellarg($username)));
    if ($uid < 1000) {
        return null;
    }
    $report = preg_split('/\s+/', trim((string) shell_exec('xfs_quota -x -c ' . escapeshellarg("report -u -b -n -N -L $uid -U $uid") . ' /home')));
    $slice = trim((string) shell_exec("systemctl show -p TasksMax -p MemoryMax -p CPUQuotaPerSecUSec user-$uid.slice"));
    if (count($report) < 4 || $report[0] !== "#$uid" || !ctype_digit($report[3]) || !str_contains($slice, 'TasksMax=')) {
        return null;
    }
    $lines = explode("\n", $slice);
    sort($lines);
    return ['disk_mib' => intdiv((int) $report[3], 1024), 'slice' => implode(' ', $lines)];
}

/** RFC 6238 with the panel's parameters, as the client's authenticator app. */
function totp(string $secret): string
{
    $bits = '';
    foreach (str_split($secret) as $c) {
        $bits .= str_pad(decbin((int) strpos('ABCDEFGHIJKLMNOPQRSTUVWXYZ234567', $c)), 5, '0', STR_PAD_LEFT);
    }
    $key = '';
    foreach (str_split($bits, 8) as $byte) {
        if (strlen($byte) === 8) {
            $key .= chr((int) bindec($byte));
        }
    }
    $hash = hash_hmac('sha1', pack('J', intdiv(time(), 30)), $key, true);
    $offset = ord($hash[19]) & 15;
    return str_pad((string) ((unpack('N', substr($hash, $offset, 4))[1] & 0x7fffffff) % 1000000), 6, '0', STR_PAD_LEFT);
}

$token = trim((string) file_get_contents($tokenFile));
$signInToken = trim((string) file_get_contents($signInFile));
$server = ['host' => '127.0.0.1', 'port' => (int) $port, 'token' => $token, 'ca' => $ca];
$service = SifrunoTestWHMCS::service(1);
$params = static fn (array $over = []): array => SifrunoTestWHMCS::params($service, array_replace($server, $over), $domain, 'owner@proof.test');
$wrongToken = 'sfr_' . rtrim(strtr(base64_encode(random_bytes(32)), '+/', '-_'), '=');
$messages = [];
$wordpress = static fn (array $answer): bool => $answer[0] === 200 && str_contains($answer[2], $domain) && str_contains($answer[2], 'wp-content');

echo "## TestConnection over HTTPS\n";
$r = sifruno_TestConnection($params());
$messages[] = $r['error'];
check('TestConnection passes with the API token, verifying the panel\'s self-signed certificate', $r['success'] === true, $r['error']);
$r = sifruno_TestConnection($params(['token' => $wrongToken]));
$messages[] = $r['error'];
check('a wrong token gets the panel\'s 401 invalid_token, explained', $r['success'] === false && str_contains($r['error'], 'HTTP 401 invalid_token'), $r['error']);
$r = sifruno_TestConnection($params(['ca' => '']));
$messages[] = $r['error'];
check('without the certificate file the panel\'s self-signed certificate is refused', $r['success'] === false && str_contains($r['error'], 'certificate could not be verified'), $r['error']);

echo "## CreateAccount\n";
$r = sifruno_CreateAccount($params());
$messages[] = $r;
check('CreateAccount starts the New website wizard for ' . $domain, $r === 'success', $r);
$shown = '';
$until = time() + 20 * 60;
do {
    $fields = sifruno_AdminServicesTabFields($params());
    $messages[] = implode("\n", $fields);
    $status = html_entity_decode($fields['Sifruno website'] ?? '', ENT_QUOTES, 'UTF-8');
    if ($status !== $shown) {
        echo '  admin tab: ' . $status . "\n";
        $shown = $status;
    }
    if (!str_starts_with($status, 'Being created')) {
        break;
    }
    sleep(10);
} while (time() < $until);
check('the job finished and the admin tab shows the website live', $status === 'Live: ' . $domain, $status);
check('the account ID is saved on the service', SifrunoSite::validId($service->serviceProperties->get(SifrunoPanel::ACCOUNT_FIELD)));
check('the service holds the WordPress username and a 32-character password', $service->username !== '' && strlen($service->password) === 32);
check('the site serves WordPress', siteAnswers($domain, $wordpress));
[$code, $headers] = site($domain, '/wp-login.php', ['log' => $service->username, 'pwd' => $service->password, 'wp-submit' => 'Log In', 'testcookie' => '1', 'redirect_to' => 'http://' . $domain . '/wp-admin/']);
check('the service\'s username and password sign in to WordPress', $code === 302 && preg_match('/^Set-Cookie: wordpress_logged_in_/mi', $headers) === 1, 'HTTP ' . $code);

echo "## SuspendAccount and UnsuspendAccount\n";
$r = sifruno_SuspendAccount($params());
$messages[] = $r;
check('SuspendAccount succeeds', $r === 'success', $r);
check('the suspended site answers 403', siteAnswers($domain, static fn (array $answer): bool => $answer[0] === 403));
$r = sifruno_UnsuspendAccount($params());
$messages[] = $r;
check('UnsuspendAccount succeeds', $r === 'success', $r);
check('the site serves WordPress again', siteAnswers($domain, $wordpress));

echo "## UsageUpdate\n";
// The cron passes only the server's settings. The list leaves usage out when
// the account service is slow, so ask a few times.
$usageParams = ['serverid' => 1, 'serverip' => '', 'serverhostname' => $server['host'], 'serverusername' => '', 'serverpassword' => $token,
    'serveraccesshash' => $ca, 'serversecure' => true, 'serverport' => (string) $port];
for ($i = 0; $i < 5; $i++) {
    $r = sifruno_UsageUpdate($usageParams);
    $messages[] = $r;
    if (!str_contains($r, 'without their usage')) {
        break;
    }
    sleep(5);
}
$row = SifrunoTestWHMCS::$hosting[1] ?? [];
echo '  tblhosting: ' . json_encode($row) . "\n";
check('UsageUpdate imports the website\'s disk use and limit from the real panel', $r === 'success' && ($row['diskusage'] ?? 0) > 0 && ($row['disklimit'] ?? 0) === 1024 && is_int($row['bwusage'] ?? null), $r);

echo "## ChangePackage\n";
$account = (string) $service->serviceProperties->get(SifrunoPanel::ACCOUNT_FIELD);
$read = static function () use ($account, $token): array {
    [$code, $site] = panel('GET', '/api/v1/websites/sites/' . $account, null, null, ['Authorization: Bearer ' . $token]);
    return $code === 200 ? $site : [];
};
$username = (string) ($read()['username'] ?? '');
$before = enforced($username);
echo '  on the server before: ' . json_encode($before) . "\n";
check('the server enforces the new website\'s 1024 MiB quota and a slice', ($before['disk_mib'] ?? 0) === 1024);
// The product the service moves to: its disk limit and plan are Module
// Settings (configoption2 and configoption3), not server fields.
$product = static fn (array $settings): array => array_replace($params(), $settings);
$r = sifruno_ChangePackage($product(['configoption2' => '2048']));
$messages[] = $r;
check('ChangePackage with a larger disk limit succeeds', $r === 'success', $r);
$larger = enforced($username);
echo '  on the server after: ' . json_encode($larger) . "\n";
check('the XFS quota is now 2048 MiB and the slice is as before', ($larger['disk_mib'] ?? 0) === 2048 && ($larger['slice'] ?? null) === ($before['slice'] ?? ''));
check('the panel says 2048 MiB too', ($read()['quota_mib'] ?? 0) === 2048);

$r = sifruno_ChangePackage($product(['configoption2' => '2048', 'configoption3' => $plan]));
$messages[] = $r;
check('ChangePackage to the product with the plan "' . $plan . '" succeeds', $r === 'success', $r);
$planned = enforced($username);
echo '  on the server after: ' . json_encode($planned) . "\n";
check('the XFS quota is the plan\'s 3072 MiB, not the disk setting\'s 2048', ($planned['disk_mib'] ?? 0) === 3072);
$slice = ' ' . ($planned['slice'] ?? '') . ' ';
check('the systemd slice holds the plan\'s 77 processes, 1536 MiB of memory and 200% CPU',
    str_contains($slice, ' TasksMax=77 ') && str_contains($slice, ' MemoryMax=' . (1536 << 20) . ' ') && str_contains($slice, ' CPUQuotaPerSecUSec=2s '), $slice);
check('the panel shows the website on the plan', ($read()['plan']['name'] ?? '') === $plan);
check('the site still serves WordPress on the plan', siteAnswers($domain, $wordpress));

foreach ([
    'a smaller disk limit' => [['configoption2' => '1024'], 'cannot shrink'],
    'a plan the panel does not have' => [['configoption3' => 'No ' . $plan], 'There is no plan'],
] as $what => [$over, $needle]) {
    $r = sifruno_ChangePackage($product($over));
    $messages[] = $r;
    echo '  ' . $r . "\n";
    check('ChangePackage with ' . $what . ' is refused, saying why', $r !== 'success' && str_contains($r, $needle), $r);
    $now = enforced($username);
    check('after that refusal the quota and the slice on the server are unchanged', $planned !== null && $now === $planned, json_encode($now));
}

echo "## ServiceSingleSignOn\n";
$links = [];
[$code, $all] = panel('GET', '/api/v1/websites/sites', null, null, ['Authorization: Bearer ' . $token]);
$other = '';
foreach (is_array($all['sites'] ?? null) ? $all['sites'] : [] as $site) {
    if (($site['domain'] ?? '') === $otherDomain) {
        $other = (string) $site['account_id'];
    }
}
check('the panel has a second website, ' . $otherDomain . ', which no client has', SifrunoSite::validId($other) && $other !== $account);

$r = sifruno_ServiceSingleSignOn($params());
$messages[] = $r['errorMsg'] ?? '';
check('a token without the sign-in right makes no link, and the module says which access to choose',
    $r['success'] === false && !isset($r['redirectTo']) && str_contains($r['errorMsg'] ?? '', 'Websites and client sign-in'), $r['errorMsg'] ?? 'it succeeded');
[$code, $problem] = panel('POST', '/api/v1/websites/sites/' . $account . '/sign-in-link', [], null, ['Authorization: Bearer ' . $token]);
check('the panel itself refuses that token a sign-in link: 403 token_scope', $code === 403 && ($problem['error'] ?? '') === 'token_scope' && !isset($problem['url']), 'HTTP ' . $code);

// Asks the module for a link and returns its secret, or '' unless it is a
// link of this kind on the panel's own address.
$open = static function (string $kind) use ($params, $signInToken, $port, &$messages, &$links): string {
    $r = sifruno_ServiceSingleSignOn($params(['token' => $signInToken]));
    $messages[] = $r['errorMsg'] ?? '';
    $url = (string) ($r['redirectTo'] ?? '');
    $ok = preg_match('~^https://127\.0\.0\.1:' . $port . '/' . $kind . '#([A-Za-z0-9_-]{43})$~D', $url, $m) === 1;
    check('ServiceSingleSignOn answers a ' . $kind . ' link on the panel\'s address', $ok, $r['errorMsg'] ?? 'not such a link');
    if (!$ok) {
        return '';
    }
    $links[] = $m[1];
    return $m[1];
};
$jar = static fn (): string => (string) tempnam(sys_get_temp_dir(), 'sso');
// What the signed-in browser of this jar sees.
$seesOnlyItsOwn = static function (string $when, string $cookies) use ($account, $other, $domain): void {
    [$code, $session] = panel('GET', '/api/v1/session', null, $cookies);
    check($when . ' the browser is signed in as whmcs-1', $code === 200 && ($session['username'] ?? '') === 'whmcs-1', 'HTTP ' . $code);
    [$code, $list] = panel('GET', '/api/v1/websites/sites', null, $cookies);
    $domains = array_column(is_array($list['sites'] ?? null) ? $list['sites'] : [], 'domain');
    check($when . ' it lists the client\'s website and no other', $code === 200 && $domains === [$domain], 'HTTP ' . $code . ' ' . implode(' ', $domains));
    [$code] = panel('GET', '/api/v1/websites/sites/' . $account, null, $cookies);
    check($when . ' it opens that website', $code === 200, 'HTTP ' . $code);
    [$code] = panel('GET', '/api/v1/websites/sites/' . $other, null, $cookies);
    check($when . ' the other website answers 404', $code === 404, 'HTTP ' . $code);
};

// The first click: the client's login is new, so the link sets it up.
$password = 'proof ' . bin2hex(random_bytes(12));
$authenticator = '';
$secret = $open('setup');
$cookies = $jar();
[$code, $begun] = panel('POST', '/api/v1/session/customer-setup/begin', ['token' => $secret], $cookies);
$authenticator = (string) ($begun['secret'] ?? '');
check('the setup link opens the setup of the login whmcs-1', $code === 200 && ($begun['username'] ?? '') === 'whmcs-1' && $authenticator !== '', 'HTTP ' . $code);
[$code] = panel('POST', '/api/v1/session/customer-setup/finish', ['token' => $secret, 'password' => $password, 'totp_code' => totp($authenticator)], $cookies);
check('the client chooses a password, enters a code and is signed in', $code === 200, 'HTTP ' . $code);
$seesOnlyItsOwn('after setup', $cookies);
[$code] = panel('POST', '/api/v1/session/customer-setup/begin', ['token' => $secret], $jar());
check('the setup link is refused a second time', $secret !== '' && $code >= 400 && $code < 500, 'HTTP ' . $code);

// Every later click: a sign-in link.
$secret = $open('sign-in');
$cookies = $jar();
[$code] = panel('POST', '/api/v1/session/sign-in-link/finish', ['token' => $secret], $cookies);
check('the sign-in link signs the client in', $code === 200, 'HTTP ' . $code);
$seesOnlyItsOwn('from the sign-in link', $cookies);
$again = $jar();
[$code, $problem] = panel('POST', '/api/v1/session/sign-in-link/finish', ['token' => $secret], $again);
check('the sign-in link is refused a second time', $secret !== '' && $code === 404 && ($problem['error'] ?? '') === 'sign_in_link_invalid', 'HTTP ' . $code);
[$code] = panel('GET', '/api/v1/websites/sites', null, $again);
check('and the refused browser is not signed in', $code === 401 || $code === 403, 'HTTP ' . $code);
foreach (glob(sys_get_temp_dir() . '/sso*') ?: [] as $file) {
    unlink($file);
}

echo "## TerminateAccount\n";
$r = sifruno_TerminateAccount($params());
$messages[] = $r;
check('TerminateAccount deletes the website', $r === 'success', $r);
check('the domain no longer serves WordPress', siteAnswers($domain, static fn (array $answer): bool => !str_contains($answer[2], 'wp-content')));
$fields = sifruno_AdminServicesTabFields($params());
$messages[] = implode("\n", $fields);
check('the admin tab says the panel has no website for it', ($fields['Sifruno website'] ?? '') === SifrunoSite::html('The panel has no website for ' . $domain . '.'), $fields['Sifruno website'] ?? '');

echo "## Secrets\n";
$captured = json_encode(['logs' => array_map(static function (array $l): array {
    unset($l['replace']);
    return $l;
}, SifrunoTestWHMCS::$logs), 'messages' => $messages], JSON_UNESCAPED_SLASHES);
$secrets = ['the API token' => $token, 'the sign-in token' => $signInToken, 'the wrong token' => $wrongToken, 'the WordPress password' => $service->password,
    'the client\'s panel password' => $password, 'the setup link' => $links[0] ?? '', 'the sign-in link' => $links[1] ?? '', 'the authenticator secret' => $authenticator];
check('there are eight secrets to look for', count(array_filter($secrets, static fn (string $s): bool => strlen($s) >= 16)) === 8);
$found = static fn (string $text, array $among): array => array_keys(array_filter($among, static fn (string $s): bool => $s !== '' && str_contains($text, $s)));
$leaks = $found($captured, $secrets);
check('no token, password or link is in what logModuleCall received (' . count(SifrunoTestWHMCS::$logs) . ' entries) or in any message', $leaks === [], implode(', ', $leaks));

// The server's own records. The panel keeps the authenticator secret, to
// check codes with, so it is looked for in the logs only.
$logs = (string) file_get_contents(dirname($dir) . '/panel.log') . (string) shell_exec('journalctl -u sifruno-broker-proof --no-pager 2>/dev/null');
$leaks = $found($logs, $secrets);
check('none is in the panel\'s log or the account service\'s journal', strlen($logs) > 100 && $leaks === [], implode(', ', $leaks));
$state = '';
$files = 0;
foreach (new RecursiveIteratorIterator(new RecursiveDirectoryIterator(dirname($dir) . '/state', FilesystemIterator::SKIP_DOTS)) as $file) {
    if ($file->isFile()) {
        $state .= (string) file_get_contents($file->getPathname()) . "\n";
        $files++;
    }
}
$leaks = $found($state, array_diff_key($secrets, ['the authenticator secret' => 1]));
check('no token, password or link is in the panel\'s state (' . $files . ' files)', $files > 3 && str_contains($state, 'whmcs-1') && $leaks === [], implode(', ', $leaks));
exit($fails);
