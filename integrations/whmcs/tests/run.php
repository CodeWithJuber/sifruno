<?php
/**
 * Runs every function of the Sifruno WHMCS module against the mock panel,
 * over HTTPS, with WHMCS's own functions replaced by stubs.php:
 *   php integrations/whmcs/tests/run.php
 * Needs the php CLI with curl, json and openssl, and the openssl command. It
 * starts php -S and two TLS proxies on free loopback ports, works in a new
 * temporary folder, prints PASS or FAIL per check and exits with the number
 * of failures. The token and passwords it makes are never printed.
 */

declare(strict_types=1);

require __DIR__ . '/stubs.php';
require __DIR__ . '/../modules/servers/sifruno/sifruno.php';

$work = sys_get_temp_dir() . '/sifruno-whmcs-' . bin2hex(random_bytes(6));
mkdir($work, 0700);
$processes = [];
register_shutdown_function(static function () use (&$processes, $work): void {
    foreach ($processes as $process) {
        proc_terminate($process);
        proc_close($process);
    }
    foreach (glob($work . '/*') ?: [] as $file) {
        unlink($file);
    }
    rmdir($work);
});

$failures = 0;
function check(string $name, bool $ok, string $detail = ''): void
{
    global $failures;
    echo ($ok ? 'PASS' : 'FAIL') . '  ' . $name . (!$ok && $detail !== '' ? ' (' . $detail . ')' : '') . "\n";
    if (!$ok) {
        $failures++;
    }
}

function newToken(): string
{
    return 'sfr_' . rtrim(strtr(base64_encode(random_bytes(32)), '+/', '-_'), '=');
}

function freePort(): int
{
    $socket = stream_socket_server('tcp://127.0.0.1:0');
    $name = stream_socket_get_name($socket, false);
    fclose($socket);
    return (int) substr($name, strrpos($name, ':') + 1);
}

function start(array $command, array $env, string $log): mixed
{
    $process = proc_open($command, [0 => ['file', '/dev/null', 'r'], 1 => ['file', $log, 'a'], 2 => ['file', $log, 'a']], $pipes, null, $env);
    if (!is_resource($process)) {
        fwrite(STDERR, 'cannot start ' . $command[0] . "\n");
        exit(1);
    }
    return $process;
}

function waitFor(int $port): void
{
    for ($i = 0; $i < 100; $i++) {
        $socket = @fsockopen('127.0.0.1', $port, $errno, $error, 0.2);
        if ($socket !== false) {
            fclose($socket);
            return;
        }
        usleep(50000);
    }
    fwrite(STDERR, "nothing listens on port $port\n");
    exit(1);
}

/** Makes a self-signed certificate like the panel's own: not a CA, for the given names. */
function certificate(string $work, string $name, string $altNames): array
{
    $cert = "$work/$name-cert.pem";
    $key = "$work/$name-key.pem";
    $process = proc_open(['openssl', 'req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:prime256v1', '-nodes', '-days', '1',
        '-subj', '/CN=sifruno-test', '-addext', 'subjectAltName=' . $altNames, '-addext', 'basicConstraints=critical,CA:FALSE',
        '-addext', 'keyUsage=digitalSignature', '-addext', 'extendedKeyUsage=serverAuth', '-keyout', $key, '-out', $cert],
        [0 => ['file', '/dev/null', 'r'], 1 => ['file', '/dev/null', 'w'], 2 => ['file', '/dev/null', 'w']], $pipes);
    if (!is_resource($process) || proc_close($process) !== 0) {
        fwrite(STDERR, "openssl could not make a certificate\n");
        exit(1);
    }
    return [$cert, $key];
}

/** Reads or edits the mock panel's state under its lock. */
function mockState(?callable $edit = null): array
{
    global $work;
    $lock = fopen("$work/state.json", 'c+');
    flock($lock, LOCK_EX);
    $state = json_decode((string) stream_get_contents($lock), true) ?: [];
    $state += ['sites' => [], 'jobs' => [], 'requests' => [], 'bump' => []];
    if ($edit !== null) {
        $state = $edit($state);
        ftruncate($lock, 0);
        rewind($lock);
        fwrite($lock, json_encode($state, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES));
        fflush($lock);
    }
    flock($lock, LOCK_UN);
    fclose($lock);
    return $state;
}

/** The requests the mock received from index $from on. */
function received(int $from): array
{
    return array_slice(mockState()['requests'], $from);
}

function siteFor(string $domain): ?array
{
    foreach (mockState()['sites'] as $site) {
        if ($site['domain'] === $domain) {
            return $site;
        }
    }
    return null;
}

/** Sends one raw request straight to php -S, to check what the mock enforces. */
function raw(int $port, string $token, string $path, string $contentType, string $body): array
{
    $handle = curl_init('http://127.0.0.1:' . $port . $path);
    curl_setopt_array($handle, [CURLOPT_POST => true, CURLOPT_POSTFIELDS => $body, CURLOPT_RETURNTRANSFER => true,
        CURLOPT_HTTPHEADER => ['Authorization: Bearer ' . $token, 'Content-Type: ' . $contentType]]);
    $out = (string) curl_exec($handle);
    $status = (int) curl_getinfo($handle, CURLINFO_RESPONSE_CODE);
    curl_close($handle);
    return [$status, json_decode($out, true) ?: []];
}

$token = newToken();
$wrongToken = newToken();
[$goodCert, $goodKey] = certificate($work, 'panel', 'IP:127.0.0.1,DNS:localhost');
[$otherCert, $otherKey] = certificate($work, 'other', 'DNS:other.test');
$httpPort = freePort();
$env = ['PATH' => (string) getenv('PATH'), 'SIFRUNO_MOCK_STATE' => "$work/state.json", 'SIFRUNO_MOCK_TOKEN' => $token];
touch("$work/state.json");
$processes[] = start([PHP_BINARY, '-S', '127.0.0.1:' . $httpPort, __DIR__ . '/mock-panel.php'], $env, "$work/mock.log");
$tlsPort = freePort();
$processes[] = start([PHP_BINARY, __DIR__ . '/tls-proxy.php', (string) $tlsPort, $goodCert, $goodKey, (string) $httpPort], ['PATH' => (string) getenv('PATH')], "$work/proxy.log");
$otherPort = freePort();
$processes[] = start([PHP_BINARY, __DIR__ . '/tls-proxy.php', (string) $otherPort, $otherCert, $otherKey, (string) $httpPort], ['PATH' => (string) getenv('PATH')], "$work/proxy.log");
waitFor($httpPort);
waitFor($tlsPort);
waitFor($otherPort);

$server = ['host' => '127.0.0.1', 'port' => $tlsPort, 'token' => $token, 'ca' => $goodCert];
$messages = [];
$params = static fn (int $id, string $domain, array $over = []): array => array_replace(
    SifrunoTestWHMCS::params(SifrunoTestWHMCS::service($id), array_replace($server, $over), $domain, 'owner@example.com'),
    array_intersect_key($over, ['configoption1' => 1, 'configoption2' => 1, 'configoption3' => 1, 'clientsdetails' => 1, 'userid' => 1]),
);

echo "## Module description\n";
$meta = sifruno_MetaData();
check('MetaData names the module and needs a server, on the panel\'s HTTPS port', $meta['DisplayName'] === 'Sifruno' && $meta['RequiresServer'] === true && $meta['DefaultSSLPort'] === '8443');
$options = sifruno_ConfigOptions();
check('ConfigOptions offers the PHP versions the wizard takes, 8.3 by default', ($options['PHP version']['Options'] ?? '') === '8.1,8.2,8.3,8.4' && $options['PHP version']['Default'] === '8.3');
check('the disk limit follows PHP so saved products keep their PHP version', (array_keys($options)[1] ?? '') === 'Disk limit (MiB)' && $options['Disk limit (MiB)']['Type'] === 'text');

echo "## TestConnection, the token and TLS\n";
$r = sifruno_TestConnection($params(1, 'shop.example.com'));
check('TestConnection passes with the token, verifying the panel\'s self-signed certificate from the Access Hash path', $r === ['success' => true, 'error' => ''], json_encode($r));
$last = mockState()['requests'];
check('it was an authenticated GET of /api/v1/websites/sites', end($last)['method'] === 'GET' && end($last)['path'] === '/api/v1/websites/sites' && end($last)['status'] === 200);

$r = sifruno_TestConnection($params(1, 'shop.example.com', ['token' => $wrongToken]));
$messages[] = $r['error'];
check('a wrong token fails with a plain message', $r['success'] === false && str_contains($r['error'], 'The panel refused the API token') && str_contains($r['error'], 'HTTP 401 invalid_token'), $r['error']);

$before = count(mockState()['requests']);
$r = sifruno_TestConnection($params(1, 'shop.example.com', ['token' => 'not-a-token']));
$messages[] = $r['error'];
check('a value that is not a token is refused before anything is sent', $r['success'] === false && str_contains($r['error'], 'does not hold a Sifruno API token') && count(mockState()['requests']) === $before, $r['error']);

$r = sifruno_TestConnection($params(1, 'shop.example.com', ['ca' => '']));
$messages[] = $r['error'];
check('without the CA file the self-signed certificate is refused: verification is on', $r['success'] === false && str_contains($r['error'], 'certificate could not be verified') && str_contains($r['error'], 'curl error 60'), $r['error']);

$r = sifruno_TestConnection($params(1, 'shop.example.com', ['port' => $otherPort, 'ca' => $otherCert]));
$messages[] = $r['error'];
check('a trusted certificate for another name is refused: the host name is checked', $r['success'] === false && str_contains($r['error'], 'certificate could not be verified'), $r['error']);

$r = sifruno_TestConnection($params(1, 'shop.example.com', ['ca' => 'panel-cert.pem']));
$messages[] = $r['error'];
check('an Access Hash that is not a full path to a readable file is refused', $r['success'] === false && str_contains($r['error'], 'Access Hash field is not the full path'), $r['error']);

echo "## CreateAccount\n";
$mark = count(mockState()['requests']);
$service = SifrunoTestWHMCS::service(1);
$r = sifruno_CreateAccount($params(1, 'shop.example.com'));
$messages[] = $r;
check('CreateAccount starts the wizard and returns success', $r === 'success', $r);
$sent = null;
foreach (received($mark) as $request) {
    if ($request['path'] === '/api/v1/websites/wordpress') {
        $sent = $request;
    }
}
check('it POSTed exactly the wizard\'s six keys', $sent !== null && array_keys($sent['body']) === ['domain', 'title', 'admin_user', 'admin_email', 'admin_password', 'php_version'] && $sent['status'] === 202);
check('with the domain, the client\'s email and the product\'s PHP version', $sent['body']['domain'] === 'shop.example.com' && $sent['body']['admin_email'] === 'owner@example.com' && $sent['body']['php_version'] === '8.3');
check('the generated password is 32 characters and is the service\'s Password in WHMCS', strlen($sent['body']['admin_password']) === 32 && $service->password === $sent['body']['admin_password']);
check('the WordPress admin username is the service\'s Username', $service->username !== '' && $service->username === $sent['body']['admin_user']);
$site = siteFor('shop.example.com');
check('the job ID and, once the job finished, the account ID are saved on the service', SifrunoSite::validId($service->serviceProperties->get(SifrunoPanel::JOB_FIELD)) && $site !== null && $service->serviceProperties->get(SifrunoPanel::ACCOUNT_FIELD) === $site['account_id']);
$logged = array_filter(SifrunoTestWHMCS::$logs, static fn (array $l): bool => str_starts_with((string) $l['request'], 'POST /api/v1/websites/wordpress'));
$entry = end($logged);
check('the module log shows the request with the password masked and lists the token and password to replace',
    $entry !== false && str_contains($entry['request'], '"admin_password":"********"') && in_array($token, $entry['replace'], true) && in_array($service->password, $entry['replace'], true));

$fields = sifruno_AdminServicesTabFields($params(1, 'shop.example.com'));
$messages[] = implode("\n", $fields);
check('AdminServicesTabFields shows the live website and its address', ($fields['Sifruno website'] ?? '') === 'Live: shop.example.com' && str_contains($fields['Website address'] ?? '', 'href="http://shop.example.com/"'), json_encode($fields));

$mark = count(mockState()['requests']);
$r = sifruno_CreateAccount($params(1, 'shop.example.com'));
$messages[] = $r;
$again = array_filter(received($mark), static fn (array $q): bool => $q['path'] === '/api/v1/websites/wordpress');
check('a repeated CreateAccount finds the website this service made and starts nothing', $r === 'success' && count($again) === 0 && siteFor('shop.example.com') !== null, $r);

$mark = count(mockState()['requests']);
$r = sifruno_CreateAccount($params(1, 'shop.example.com', ['configoption2' => 'invalid']));
$messages[] = $r;
check('an invalid new product limit does not block a retry for an existing website',
    $r === 'success' && array_column(received($mark), 'method') === ['GET'] && $service->password === $sent['body']['admin_password'], $r);

$r = sifruno_CreateAccount($params(1, 'bad domain', []));
$messages[] = $r;
check('a service without a plain domain is refused before anything is sent', str_contains($r, 'not a plain domain name'), $r);
$r = sifruno_CreateAccount($params(7, 'php.example.com', ['configoption1' => '7.4']));
$messages[] = $r;
check('a PHP version the wizard does not offer is refused before anything is sent', str_contains($r, 'PHP version setting is not 8.1, 8.2, 8.3 or 8.4'), $r);

echo "## Product disk limits\n";
foreach (['0', '1023', '1048577', '1e4', '2048.5', '4096 MiB', '-4096'] as $invalid) {
    $mark = count(mockState()['requests']);
    $r = sifruno_CreateAccount($params(10, 'invalid.example.com', ['configoption2' => $invalid]));
    $messages[] = $r;
    check("invalid disk limit $invalid stops before provisioning", str_contains($r, 'Disk limit') && received($mark) === [] && SifrunoTestWHMCS::service(10)->password === '');
}
foreach (['', '1024', '4096', '1048576'] as $offset => $limit) {
    $mark = count(mockState()['requests']);
    $r = sifruno_CreateAccount($params(11 + $offset, "disk$offset.example.com", ['configoption2' => $limit]));
    $messages[] = $r;
    $posts = array_values(array_filter(received($mark), static fn (array $q): bool => $q['method'] === 'POST'));
    $body = $posts[0]['body'] ?? [];
    $correct = $limit === '' || $limit === '1024' ? !array_key_exists('quota_mib', $body) : ($body['quota_mib'] ?? null) === (int) $limit;
    check("disk limit '$limit' uses one wizard POST with default omitted or an integer quota",
        $r === 'success' && count($posts) === 1 && $posts[0]['path'] === '/api/v1/websites/wordpress' && $correct, $r);
}

echo "## SuspendAccount and UnsuspendAccount\n";
$r = sifruno_SuspendAccount($params(1, 'shop.example.com'));
$messages[] = $r;
$site = siteFor('shop.example.com');
check('SuspendAccount suspends the website', $r === 'success' && $site['state'] === 'suspended' && $site['revision'] === 2, $r);

$mark = count(mockState()['requests']);
mockState(static function (array $s) use ($site): array {
    $s['bump'][$site['account_id']] = 1;
    return $s;
});
$r = sifruno_UnsuspendAccount($params(1, 'shop.example.com'));
$messages[] = $r;
$posts = array_values(array_filter(received($mark), static fn (array $q): bool => $q['method'] === 'POST'));
$site = siteFor('shop.example.com');
check('a change that lands between the read and the POST gets 409, and the retry with the new revision succeeds',
    $r === 'success' && array_column($posts, 'status') === [409, 200] && $site['state'] === 'active', $r . ' ' . json_encode(array_column($posts, 'status')));
check('the retry sent the revision the panel showed after the other change', ($posts[1]['body']['expected_revision'] ?? 0) === ($posts[0]['body']['expected_revision'] ?? 0) + 1);

$mark = count(mockState()['requests']);
mockState(static function (array $s) use ($site): array {
    $s['bump'][$site['account_id']] = 3;
    return $s;
});
$r = sifruno_SuspendAccount($params(1, 'shop.example.com'));
$messages[] = $r;
$posts = array_filter(received($mark), static fn (array $q): bool => $q['method'] === 'POST');
check('a website that keeps changing stops after three tries with the panel\'s reason', count($posts) === 3 && str_contains($r, 'This website changed after the page loaded it') && str_contains($r, 'HTTP 409') && siteFor('shop.example.com')['state'] === 'active', $r);

echo "## Another service with the same domain\n";
// Service 3 never saved an account ID: it must not change or delete the
// website service 1 made for the same domain.
$mark = count(mockState()['requests']);
$r = sifruno_TerminateAccount($params(3, 'shop.example.com'));
$messages[] = $r;
$posts = array_filter(received($mark), static fn (array $q): bool => $q['method'] === 'POST');
check('a service without a saved account ID cannot delete a website matched by domain alone', str_contains($r, 'does not record which website on the panel is its own') && count($posts) === 0 && siteFor('shop.example.com') !== null, $r);
$r = sifruno_SuspendAccount($params(3, 'shop.example.com'));
$messages[] = $r;
check('nor suspend it', str_contains($r, 'does not record which website on the panel is its own') && siteFor('shop.example.com')['state'] === 'active', $r);

echo "## ChangePackage\n";
$site = siteFor('shop.example.com');
$mark = count(mockState()['requests']);
$r = sifruno_ChangePackage($params(1, 'shop.example.com', ['configoption1' => '8.4', 'configoption2' => '2048']));
$messages[] = $r;
$posts = array_values(array_filter(received($mark), static fn (array $q): bool => $q['method'] === 'POST'));
$changed = siteFor('shop.example.com');
check('ChangePackage applies the new PHP version and disk limit', $r === 'success' && $changed['php_version'] === '8.4' && ($changed['quota_mib'] ?? 0) === 2048, $r);
check('with one php POST then one disk POST, each with the revision before it',
    array_column($posts, 'status') === [200, 200]
    && str_ends_with($posts[0]['path'], '/php') && ($posts[0]['body'] ?? []) === ['php_version' => '8.4', 'expected_revision' => $site['revision']]
    && str_ends_with($posts[1]['path'], '/disk') && ($posts[1]['body'] ?? []) === ['quota_mib' => 2048, 'expected_revision' => $site['revision'] + 1],
    json_encode($posts));
$mark = count(mockState()['requests']);
$r = sifruno_ChangePackage($params(1, 'shop.example.com', ['configoption1' => '8.4', 'configoption2' => '2048']));
$messages[] = $r;
check('the same package again changes nothing and sends no POST', $r === 'success' && array_filter(received($mark), static fn (array $q): bool => $q['method'] === 'POST') === [], $r);
$mark = count(mockState()['requests']);
$r = sifruno_ChangePackage($params(1, 'shop.example.com', ['configoption1' => '8.1', 'configoption2' => '1024']));
$messages[] = $r;
check('a smaller disk limit is refused before anything is sent, PHP included',
    str_contains($r, 'cannot shrink a quota') && array_filter(received($mark), static fn (array $q): bool => $q['method'] === 'POST') === []
    && siteFor('shop.example.com')['php_version'] === '8.4', $r);
$mark = count(mockState()['requests']);
$r = sifruno_ChangePackage($params(1, 'shop.example.com', ['configoption1' => '9.9', 'configoption2' => '4096']));
$messages[] = $r;
check('a PHP version the product cannot offer is refused before anything is sent',
    str_contains($r, 'PHP version setting is not 8.1, 8.2, 8.3 or 8.4') && received($mark) === [], $r);
$mark = count(mockState()['requests']);
$r = sifruno_ChangePackage($params(1, 'shop.example.com', ['configoption1' => '8.2', 'configoption2' => '']));
$messages[] = $r;
$posts = array_values(array_filter(received($mark), static fn (array $q): bool => $q['method'] === 'POST'));
check('a blank disk limit changes PHP only and leaves the raised quota alone',
    $r === 'success' && count($posts) === 1 && str_ends_with($posts[0]['path'], '/php')
    && siteFor('shop.example.com')['php_version'] === '8.2' && (siteFor('shop.example.com')['quota_mib'] ?? 0) === 2048, $r);
$fields = sifruno_AdminServicesTabFields($params(1, 'shop.example.com'));
$messages[] = implode("\n", $fields);
check('the admin tab shows the disk quota', ($fields['Disk quota'] ?? '') === '2048 MiB', json_encode($fields));

echo "## Plans\n";
$mark = count(mockState()['requests']);
$r = sifruno_ChangePackage($params(1, 'shop.example.com', ['configoption1' => '8.2', 'configoption2' => '1024', 'configoption3' => 'Gold']));
$messages[] = $r;
check('an unknown plan is refused with the panel\'s reason and changes nothing', str_contains($r, 'There is no plan "Gold"') && !isset(siteFor('shop.example.com')['plan']) && siteFor('shop.example.com')['php_version'] === '8.2', $r);
$mark = count(mockState()['requests']);
$r = sifruno_ChangePackage($params(1, 'shop.example.com', ['configoption1' => '8.2', 'configoption2' => '1024', 'configoption3' => 'Starter']));
$messages[] = $r;
$posts = array_values(array_filter(received($mark), static fn (array $q): bool => $q['method'] === 'POST'));
check('a product with a plan puts the website on it, and the disk limit setting is not used',
    $r === 'success' && count($posts) === 1 && str_ends_with($posts[0]['path'], '/plan') && array_keys($posts[0]['body']) === ['plan', 'expected_revision']
    && siteFor('shop.example.com')['plan']['name'] === 'Starter' && siteFor('shop.example.com')['quota_mib'] === 5120, $r);
$mark = count(mockState()['requests']);
$r = sifruno_ChangePackage($params(1, 'shop.example.com', ['configoption1' => '8.2', 'configoption3' => 'Starter']));
$messages[] = $r;
check('the same plan again sends no POST', $r === 'success' && array_filter(received($mark), static fn (array $q): bool => $q['method'] === 'POST') === [], $r);
// The plan is renamed on the panel, and an admin changes this website's
// limits by hand: the product with the old name must not undo that.
$plan = static fn (string $standing) => mockState(static function (array $state) use ($standing): array {
    foreach ($state['sites'] as &$site) {
        if ($site['domain'] === 'shop.example.com') {
            $site['plan'] = ['id' => str_repeat('a', 32), 'name' => 'Basic', 'standing' => $standing, 'former_names' => ['Früh', 'Starter']];
        }
    }
    return $state;
});
$plan('own');
foreach (['Starter', 'starter', 'FRÜH', 'basic', str_repeat('a', 32)] as $name) {
    $mark = count(mockState()['requests']);
    $r = sifruno_ChangePackage($params(1, 'shop.example.com', ['configoption1' => '8.2', 'configoption3' => $name]));
    $messages[] = $r;
    check('a website on the plan "' . $name . '" now names, or named before, keeps its own limits', $r === 'success' && array_filter(received($mark), static fn (array $q): bool => $q['method'] === 'POST') === [], $r);
}
$plan('earlier');
$mark = count(mockState()['requests']);
$r = sifruno_ChangePackage($params(1, 'shop.example.com', ['configoption1' => '8.2', 'configoption3' => 'Starter']));
$messages[] = $r;
check('a renamed plan\'s website with its old limits is sent the plan again', $r === 'success' && count(array_filter(received($mark), static fn (array $q): bool => $q['method'] === 'POST')) === 1, $r);
$mark = count(mockState()['requests']);
$r = sifruno_CreateAccount($params(30, 'gold.example.com', ['configoption3' => 'Gold']));
$messages[] = $r;
check('CreateAccount with an unknown plan creates nothing and saves no password', str_contains($r, 'There is no plan "Gold"') && siteFor('gold.example.com') === null && SifrunoTestWHMCS::service(30)->password === '', $r);
$mark = count(mockState()['requests']);
$r = sifruno_CreateAccount($params(31, 'planned.example.com', ['configoption2' => 'not a number', 'configoption3' => 'Business']));
$messages[] = $r;
$body = array_values(array_filter(received($mark), static fn (array $q): bool => $q['method'] === 'POST'))[0]['body'] ?? [];
check('CreateAccount sends the plan and no disk limit', $r === 'success' && ($body['plan'] ?? '') === 'Business' && !array_key_exists('quota_mib', $body)
    && siteFor('planned.example.com')['quota_mib'] === 20480, $r . json_encode(array_keys($body)));

echo "## TerminateAccount\n";
$mark = count(mockState()['requests']);
$site = siteFor('shop.example.com');
$r = sifruno_TerminateAccount($params(1, 'shop.example.com'));
$messages[] = $r;
$delete = array_values(array_filter(received($mark), static fn (array $q): bool => str_ends_with($q['path'], '/delete')));
check('TerminateAccount deletes the website', $r === 'success' && siteFor('shop.example.com') === null, $r);
check('with confirm_domain and the current expected_revision', ($delete[0]['body'] ?? []) === ['confirm_domain' => 'shop.example.com', 'expected_revision' => $site['revision']]);
$r = sifruno_TerminateAccount($params(1, 'shop.example.com'));
$messages[] = $r;
check('a second terminate says the service has no website on the panel and changes nothing', str_contains($r, 'Could not delete the website for shop.example.com') && str_contains($r, 'nothing changed'), $r);

echo "## A domain the panel does not have\n";
$r = sifruno_SuspendAccount($params(9, 'missing.example.com'));
$messages[] = $r;
check('Suspend for an unknown domain says so and changes nothing', str_contains($r, 'Could not suspend the website for missing.example.com') && str_contains($r, 'nothing changed'), $r);

echo "## A job that fails\n";
$r = sifruno_CreateAccount($params(2, 'fail-blog.example.com'));
$messages[] = $r;
check('CreateAccount reports a job that failed early, with what, why and what next', str_contains($r, 'Creating the website failed on the panel. The hosting account was not created.') && str_contains($r, 'Remove hosting accounts you no longer use') && str_contains($r, 'Technical details: job '), $r);
$r = sifruno_SuspendAccount($params(2, 'fail-blog.example.com'));
$messages[] = $r;
check('a later Suspend explains the failed job', str_contains($r, 'Creating the website failed on the panel'), $r);
$fields = sifruno_AdminServicesTabFields($params(2, 'fail-blog.example.com'));
$messages[] = implode("\n", $fields);
check('so does the admin tab', str_contains($fields['Sifruno website'], 'The hosting account was not created.'), json_encode($fields));

echo "## A job that outlasts CreateAccount's wait\n";
$started = microtime(true);
$r = sifruno_CreateAccount($params(3, 'slow-news.example.com'));
$messages[] = $r;
$took = microtime(true) - $started;
check('CreateAccount returns success while the job still runs, after at most its wait', $r === 'success' && $took >= SifrunoPanel::CREATE_WAIT && $took < SifrunoPanel::CREATE_WAIT + SifrunoPanel::POLL_EVERY + 5, $r . ' after ' . round($took, 1) . ' s');
check('the job ID is saved, the account ID not yet', SifrunoSite::validId(SifrunoTestWHMCS::service(3)->serviceProperties->get(SifrunoPanel::JOB_FIELD)) && SifrunoTestWHMCS::service(3)->serviceProperties->get(SifrunoPanel::ACCOUNT_FIELD) === null);
$mark = count(mockState()['requests']);
$r = sifruno_CreateAccount($params(3, 'slow-news.example.com', ['configoption2' => 'invalid']));
$messages[] = $r;
check('an invalid new product limit does not block a retry for a running job',
    $r === 'success' && array_column(received($mark), 'method') === ['GET'], $r);
$fields = sifruno_AdminServicesTabFields($params(3, 'slow-news.example.com'));
$messages[] = implode("\n", $fields);
check('the admin tab shows the step it is on', ($fields['Sifruno website'] ?? '') === 'Being created (now: Create the hosting account)', json_encode($fields));
$r = sifruno_SuspendAccount($params(3, 'slow-news.example.com'));
$messages[] = $r;
check('Suspend meanwhile says the website is still being created', str_contains($r, 'The website is still being created on the panel'), $r);
$r = sifruno_CreateAccount($params(4, 'second.example.com'));
$messages[] = $r;
check('a second order meanwhile gets the panel\'s one-job-at-a-time answer', str_contains($r, 'Another website is being created right now') && str_contains($r, 'HTTP 409') && SifrunoTestWHMCS::service(4)->password === '', $r);
// As on a real server, the job finishes and its website is listed before the
// module looks again (the wizard lists the account long before the job ends).
mockState(static function (array $s): array {
    foreach ($s['jobs'] as $id => $job) {
        if ($job['domain'] === 'slow-news.example.com') {
            $account = bin2hex(random_bytes(16));
            $s['jobs'][$id]['state'] = 'succeeded';
            $s['jobs'][$id]['username'] = 'slownews';
            foreach ($job['steps'] as $i => $step) {
                $s['jobs'][$id]['steps'][$i]['state'] = $step['name'] === 'ssl' ? 'skipped' : 'done';
            }
            $s['jobs'][$id]['result'] = ['url' => 'http://slow-news.example.com/', 'admin_url' => 'http://slow-news.example.com/wp-admin/', 'wordpress_version' => '6.8.3', 'account_id' => $account];
            unset($s['jobs'][$id]['release']);
            $s['sites'][$account] = [
                'account_id' => $account, 'username' => 'slownews', 'domain' => 'slow-news.example.com', 'state' => 'active',
                'php_version' => $job['php_version'], 'created_at' => $job['created_at'], 'revision' => 1,
            ];
        }
    }
    return $s;
});
// The admin tab finds the website on the panel by its domain too, but the
// service's own job is what ties the website to this service: once the job
// has finished, the tab saves its account ID (found on a real server, where
// the create outlasted CreateAccount's wait).
$fields = sifruno_AdminServicesTabFields($params(3, 'slow-news.example.com'));
$messages[] = implode("\n", $fields);
$site = siteFor('slow-news.example.com');
check('once the job is done, the admin tab shows the website live and saves its account ID from the job', str_starts_with($fields['Sifruno website'] ?? '', 'Live: ') && $site !== null && SifrunoTestWHMCS::service(3)->serviceProperties->get(SifrunoPanel::ACCOUNT_FIELD) === $site['account_id'], json_encode($fields));
$r = sifruno_SuspendAccount($params(3, 'slow-news.example.com'));
$messages[] = $r;
$site = siteFor('slow-news.example.com');
check('Suspend then finds the website by its saved account ID', $r === 'success' && $site !== null && $site['state'] === 'suspended' && SifrunoTestWHMCS::service(3)->serviceProperties->get(SifrunoPanel::ACCOUNT_FIELD) === $site['account_id'], $r);

echo "## Panel refusals and WHMCS failures\n";
$r = sifruno_CreateAccount($params(5, 'slow-news.example.com'));
$messages[] = $r;
check('a domain that already has a website gets the panel\'s reason, and the service keeps no new password', str_contains($r, 'slow-news.example.com already belongs to the hosting account') && SifrunoTestWHMCS::service(5)->password === '', $r);
SifrunoTestWHMCS::$apiFails = true;
$r = sifruno_CreateAccount($params(6, 'saved.example.com'));
SifrunoTestWHMCS::$apiFails = false;
$messages[] = $r;
check('when WHMCS cannot save the login, the message says the website exists and what to do', str_contains($r, 'is being created, but WHMCS did not save its WordPress login') && str_contains($r, 'Do not run Create again'), $r);

echo "## UsageUpdate\n";
// WHMCS's cron passes only the server's settings, once per server.
$usageParams = static fn (int $serverId = 1): array => [
    'serverid' => $serverId, 'serverip' => '', 'serverhostname' => $server['host'], 'serverusername' => '',
    'serverpassword' => $server['token'], 'serveraccesshash' => $server['ca'], 'serversecure' => true, 'serverport' => (string) $server['port'],
];
$mib = 1 << 20;
$slow = siteFor('slow-news.example.com');
$otherAccount = bin2hex(random_bytes(16));
$oddAccount = bin2hex(random_bytes(16));
mockState(static function (array $s) use ($slow, $otherAccount, $oddAccount, $mib): array {
    $s['sites'][$slow['account_id']]['usage'] = ['disk_used_bytes' => 300 * $mib + 400000, 'disk_limit_bytes' => 1024 * $mib, 'traffic_month' => '2026-12', 'traffic_bytes' => 1536 * $mib, 'traffic_complete' => true];
    $s['sites'][$otherAccount] = ['account_id' => $otherAccount, 'username' => 'other', 'domain' => 'other.example.com', 'state' => 'active', 'php_version' => '8.3', 'created_at' => '2026-12-01T00:00:00Z', 'revision' => 1,
        'usage' => ['disk_used_bytes' => 0, 'disk_limit_bytes' => 0, 'traffic_month' => '2026-12', 'traffic_bytes' => 5 * $mib, 'traffic_complete' => false]];
    $s['sites'][$oddAccount] = ['account_id' => $oddAccount, 'username' => 'odd', 'domain' => 'odd.example.com', 'state' => 'active', 'php_version' => '8.3', 'created_at' => '2026-12-01T00:00:00Z', 'revision' => 1,
        'usage' => ['disk_used_bytes' => '5', 'disk_limit_bytes' => -1, 'traffic_month' => '2026-12', 'traffic_bytes' => 0, 'traffic_complete' => true]];
    return $s;
});
$owned = static function (int $id, string $account, int $serverId = 1, string $status = 'Active'): void {
    $service = SifrunoTestWHMCS::service($id);
    $service->serviceProperties->save([SifrunoPanel::ACCOUNT_FIELD => $account]);
    $service->server = $serverId;
    $service->domainstatus = $status;
};
$owned(8, $otherAccount);
$owned(9, $otherAccount, 2);              // the same account ID on another server
$owned(10, $otherAccount, 1, 'Terminated');
$owned(11, bin2hex(random_bytes(16)));    // a website the panel no longer lists
$owned(12, $oddAccount);
SifrunoTestWHMCS::$hosting = [];
$mark = count(mockState()['requests']);
$r = sifruno_UsageUpdate($usageParams());
$messages[] = $r;
$requests = received($mark);
check('UsageUpdate reads the panel once: one GET of the websites list', $r === 'success' && count($requests) === 1 && $requests[0]['method'] === 'GET' && $requests[0]['path'] === '/api/v1/websites/sites', $r . ' ' . json_encode($requests));
$row = SifrunoTestWHMCS::$hosting[3] ?? [];
check('a suspended service gets its own website\'s disk use, disk limit and traffic in MB, and the time',
    ($row['diskusage'] ?? null) === 300 && ($row['disklimit'] ?? null) === 1024 && ($row['bwusage'] ?? null) === 1536
    && preg_match('/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/', (string) ($row['lastupdate'] ?? '')) === 1, json_encode($row));
check('the bandwidth limit is left alone: the panel sets none', !array_key_exists('bwlimit', $row), json_encode($row));
check('a website without a disk quota reports a limit of 0 (unlimited), and traffic still counting is written',
    (SifrunoTestWHMCS::$hosting[8] ?? null) !== null && SifrunoTestWHMCS::$hosting[8]['disklimit'] === 0 && SifrunoTestWHMCS::$hosting[8]['bwusage'] === 5, json_encode(SifrunoTestWHMCS::$hosting[8] ?? null));
check('only services on this server that are active or suspended and saved the account ID are written: not by domain, not another server\'s, not a terminated one',
    array_keys(SifrunoTestWHMCS::$hosting) === [3, 8], json_encode(array_keys(SifrunoTestWHMCS::$hosting)));
check('a website whose usage numbers are not whole numbers of 0 or more is skipped', !isset(SifrunoTestWHMCS::$hosting[12]));

SifrunoTestWHMCS::$hosting = [];
SifrunoTestWHMCS::$hostingFails = [3];
$r = sifruno_UsageUpdate($usageParams());
SifrunoTestWHMCS::$hostingFails = [];
$messages[] = $r;
check('a service WHMCS cannot update does not stop the others, and the message names it',
    isset(SifrunoTestWHMCS::$hosting[8]) && !isset(SifrunoTestWHMCS::$hosting[3])
    && str_contains($r, 'Could not import disk and traffic usage') && str_contains($r, 'service 3') && str_contains($r, 'the stand-in refused the update'), $r);

SifrunoTestWHMCS::$hosting = [];
$owned(13, bin2hex(random_bytes(16)));
SifrunoTestWHMCS::$services[13]->serviceProperties->readFails = true;
$r = sifruno_UsageUpdate($usageParams());
unset(SifrunoTestWHMCS::$services[13]);
$messages[] = $r;
check('a service whose account ID cannot be read is skipped, the others are written, and the message names it',
    isset(SifrunoTestWHMCS::$hosting[3], SifrunoTestWHMCS::$hosting[8]) && !isset(SifrunoTestWHMCS::$hosting[13])
    && str_contains($r, 'Could not import disk and traffic usage') && str_contains($r, 'service 13') && str_contains($r, 'the stand-in refused the read'), $r);

SifrunoTestWHMCS::$hosting = [];
$owned(14, $otherAccount);
$r = sifruno_UsageUpdate($usageParams());
unset(SifrunoTestWHMCS::$services[14]);
$messages[] = $r;
check('two services with one account ID are both left unwritten, the clash is named, and the others are written',
    isset(SifrunoTestWHMCS::$hosting[3]) && !isset(SifrunoTestWHMCS::$hosting[8]) && !isset(SifrunoTestWHMCS::$hosting[14])
    && str_contains($r, $otherAccount) && str_contains($r, 'service 8') && str_contains($r, 'service 14'), $r);

SifrunoTestWHMCS::$hosting = [];
mockState(static function (array $s): array {
    $s['no_usage'] = true;
    return $s;
});
$r = sifruno_UsageUpdate($usageParams());
mockState(static function (array $s): array {
    unset($s['no_usage']);
    return $s;
});
$messages[] = $r;
check('a list without usage changes nothing in WHMCS and says the next daily run tries again',
    SifrunoTestWHMCS::$hosting === [] && str_contains($r, 'without their usage') && str_contains($r, 'next daily run'), $r);

$r = sifruno_UsageUpdate(['serverid' => 0] + $usageParams());
$messages[] = $r;
check('without a server ID nothing is read or written', SifrunoTestWHMCS::$hosting === [] && str_contains($r, 'did not say which server'), $r);
foreach ([8, 9, 10, 11, 12] as $id) {
    unset(SifrunoTestWHMCS::$services[$id]);
}

echo "## ServiceSingleSignOn\n";
$owned(20, $otherAccount);
$setMode = static function (string $mode): void {
    mockState(static function (array $s) use ($mode): array {
        $s['sign_in'] = $mode;
        return $s;
    });
};
$mark = count(mockState()['requests']);
$r = sifruno_ServiceSingleSignOn($params(20, 'other.example.com'));
$sent = array_values(array_filter(received($mark), static fn (array $q): bool => str_ends_with($q['path'], '/sign-in-link')));
check('it asks the panel for the link of the website this service saved, with an empty JSON object', count($sent) === 1 && $sent[0]['method'] === 'POST' && $sent[0]['path'] === "/api/v1/websites/sites/$otherAccount/sign-in-link" && $sent[0]['status'] === 201 && $sent[0]['body'] === [] );
$links = mockState()['links'] ?? [];
$minted = $links === [] ? '' : end($links);
check('it returns success with the panel\'s link as redirectTo', ($r['success'] ?? false) === true && ($r['redirectTo'] ?? '') === 'https://panel.example.test/sign-in#' . $minted && $minted !== '', json_encode(array_keys($r)));
$signInLogs = array_filter(SifrunoTestWHMCS::$logs, static fn (array $l): bool => str_contains((string) $l['request'], '/sign-in-link'));
$logged = json_encode(array_map(static function (array $l): array {
    return ['request' => $l['request'], 'response' => $l['response'], 'processed' => $l['processed']];
}, $signInLogs), JSON_UNESCAPED_SLASHES);
check('the link\'s secret is on the log\'s replace list and is not in what is logged', $signInLogs !== [] && $minted !== '' && !str_contains($logged, $minted)
    && array_filter($signInLogs, static fn (array $l): bool => in_array($minted, $l['replace'], true)) !== [], $logged);
$login = array_values(array_filter(received($mark), static fn (array $q): bool => str_ends_with($q['path'], '/customer-login')));
$order = array_map(static fn (array $q): string => basename($q['path']), array_values(array_filter(received($mark), static fn (array $q): bool => $q['method'] === 'POST')));
check('before the link it gives the website to the client\'s own login, whmcs-<client ID>, with the client\'s name and email', count($login) === 1 && $login[0]['path'] === "/api/v1/websites/sites/$otherAccount/customer-login"
    && $login[0]['body'] === ['username' => 'whmcs-1', 'name' => 'Test Client', 'email' => 'owner@example.com'] && $order === ['customer-login', 'sign-in-link'], json_encode([$login, $order]));
sifruno_ServiceSingleSignOn($params(20, 'other.example.com'));
check('a second click finds the same login with the website once', (mockState()['logins']['whmcs-1']['websites'] ?? []) === [$otherAccount], json_encode(mockState()['logins'] ?? []));
$mark = count(mockState()['requests']);
sifruno_ServiceSingleSignOn($params(20, 'other.example.com', ['clientsdetails' => ['companyname' => 'Baker & Sons', 'firstname' => 'Test', 'lastname' => 'Client', 'email' => 'not an address']]));
$login = array_values(array_filter(received($mark), static fn (array $q): bool => str_ends_with($q['path'], '/customer-login')));
check('a company name is the login\'s name, and an email the panel would refuse is left out', ($login[0]['body'] ?? null) === ['username' => 'whmcs-1', 'name' => 'Baker & Sons'], json_encode($login));
$mark = count(mockState()['requests']);
sifruno_ServiceSingleSignOn($params(20, 'other.example.com', ['clientsdetails' => ['firstname' => "Tab\tbed", 'lastname' => str_repeat('x', 120), 'email' => 'owner@example.com']]));
$login = array_values(array_filter(received($mark), static fn (array $q): bool => str_ends_with($q['path'], '/customer-login')));
check('a name with a control character or over 100 characters is left out', ($login[0]['body'] ?? null) === ['username' => 'whmcs-1', 'email' => 'owner@example.com'], json_encode($login));
$setMode('setup');
$r = sifruno_ServiceSingleSignOn($params(20, 'other.example.com'));
$links = mockState()['links'] ?? [];
check('a login not set up yet: the client is sent to the panel\'s setup link', ($r['success'] ?? false) === true && ($r['redirectTo'] ?? '') === 'https://panel.example.test/setup#' . end($links), json_encode(array_keys($r)));
$setMode('taken');
$linksBefore = count(mockState()['links'] ?? []);
$r = sifruno_ServiceSingleSignOn($params(20, 'other.example.com'));
$messages[] = $r['errorMsg'] ?? '';
$note = array_filter(SifrunoTestWHMCS::$logs, static fn (array $l): bool => str_contains((string) $l['processed'], 'did not give the website'));
check('a login the panel will not use: the client is sent to support, the module log has the panel\'s words, and no link is made', ($r['success'] ?? true) === false && str_contains($r['errorMsg'] ?? '', 'Contact support')
    && !str_contains($r['errorMsg'] ?? '', 'whmcs-1') && $note !== [] && count(mockState()['links'] ?? []) === $linksBefore, json_encode($r));
$setMode('ok');
$mark = count(mockState()['requests']);
$r = sifruno_ServiceSingleSignOn($params(20, 'other.example.com', ['userid' => 0]));
check('a service with no client sends no login and makes no link', ($r['success'] ?? true) === false && str_contains($r['errorMsg'] ?? '', 'no client')
    && array_filter(received($mark), static fn (array $q): bool => $q['method'] === 'POST') === [], json_encode($r));
$messages[] = $r['errorMsg'] ?? '';
$setMode('none');
$r = sifruno_ServiceSingleSignOn($params(20, 'other.example.com'));
check('no customer login: success is false and the panel\'s words say what to do', ($r['success'] ?? true) === false && str_contains($r['errorMsg'] ?? '', 'Create a customer login for this website under Customers, then try again.'), json_encode($r));
$setMode('several');
$r = sifruno_ServiceSingleSignOn($params(20, 'other.example.com'));
check('several customer logins: success is false and the panel\'s words say what to do', ($r['success'] ?? true) === false && str_contains($r['errorMsg'] ?? '', 'More than one customer login'), json_encode($r));
$setMode('scope');
$r = sifruno_ServiceSingleSignOn($params(20, 'other.example.com'));
check('a token without sign-in access: errorMsg says to make a "Websites and client sign-in" token under Security > API tokens', ($r['success'] ?? true) === false && str_contains($r['errorMsg'] ?? '', 'Websites and client sign-in') && str_contains($r['errorMsg'] ?? '', 'Security > API tokens') && !isset($r['redirectTo']), json_encode($r));
$setMode('ok');
$r = sifruno_ServiceSingleSignOn($params(21, 'nowhere.example.com'));
check('a service with no saved website sends nothing to the panel', ($r['success'] ?? true) === false && str_contains($r['errorMsg'] ?? '', 'no website saved yet'), json_encode($r));
foreach ([$r['errorMsg'] ?? ''] as $text) {
    $messages[] = $text;
}

// Refusals: nothing may reach the panel's sign-in link route.
$refused = static function (string $name, array $r, string $needle) use (&$messages): void {
    $messages[] = $r['errorMsg'] ?? '';
    check($name, ($r['success'] ?? true) === false && !isset($r['redirectTo']) && str_contains($r['errorMsg'] ?? '', $needle), json_encode($r));
};
$linksBefore = count(mockState()['links'] ?? []);
SifrunoTestWHMCS::service(20)->domainstatus = 'Suspended';
$refused('a suspended service is refused and told to contact support', sifruno_ServiceSingleSignOn($params(20, 'other.example.com')), 'is not active');
SifrunoTestWHMCS::service(20)->domainstatus = 'Active';
$owned(22, $otherAccount);
$r = sifruno_ServiceSingleSignOn($params(20, 'other.example.com'));
$refused('an account ID saved on two services is refused, and the client is not told which', $r, 'Contact support');
$note = array_filter(SifrunoTestWHMCS::$logs, static fn (array $l): bool => str_contains((string) $l['processed'], 'is saved on service'));
check('the module log names the clash for the admin', $note !== [] && !str_contains($r['errorMsg'] ?? '', 'service 22'));
SifrunoTestWHMCS::service(22)->domainstatus = 'Terminated';
$refused('a domain that is not the panel\'s website domain is refused', sifruno_ServiceSingleSignOn($params(20, 'different.example.com')), 'Contact support');
check('none of the refusals made a link', count(mockState()['links'] ?? []) === $linksBefore);
$r = sifruno_ServiceSingleSignOn($params(20, 'other.example.com'));
check('an active service with a unique account ID and the matching domain still gets a link', ($r['success'] ?? false) === true && str_starts_with($r['redirectTo'] ?? '', 'https://panel.example.test/sign-in#'), json_encode(array_keys($r)));
unset(SifrunoTestWHMCS::$services[20], SifrunoTestWHMCS::$services[21], SifrunoTestWHMCS::$services[22]);

echo "## The mock enforces the panel's strict JSON\n";
$account = siteFor('slow-news.example.com')['account_id'];
[$status, $problem] = raw($httpPort, $token, "/api/v1/websites/sites/$account/state", 'application/json', '{"state":"active","expected_revision":1,"extra":"x"}');
check('an unknown key is refused (422)', $status === 422 && str_contains($problem['detail'] ?? '', 'Send only state and expected_revision'));
[$status, $problem] = raw($httpPort, $token, "/api/v1/websites/sites/$account/state", 'application/json', '{"state":"active","state":"active","expected_revision":1}');
check('a repeated key is refused (422)', $status === 422 && str_contains($problem['detail'] ?? '', 'more than once'));
[$status, $problem] = raw($httpPort, $token, "/api/v1/websites/sites/$account/state", 'application/json', '{"state":"active","expected_revision":"1"}');
check('a revision sent as text is refused (422)', $status === 422 && ($problem['detail'] ?? '') === 'expected_revision must be a whole number.');
[$status, $problem] = raw($httpPort, $token, "/api/v1/websites/sites/$account/state", 'text/plain', '{"state":"active","expected_revision":1}');
check('a body that is not JSON by its content type is refused (415)', $status === 415 && ($problem['error'] ?? '') === 'invalid_request');
[$status, $problem] = raw($httpPort, $wrongToken, "/api/v1/websites/sites/$account/state", 'application/json', '{"state":"active","expected_revision":1}');
check('a wrong token is refused (401 invalid_token)', $status === 401 && ($problem['error'] ?? '') === 'invalid_token');

echo "## Secrets\n";
$secrets = ['the API token' => $token, 'the wrong token' => $wrongToken];
foreach (SifrunoTestWHMCS::$services as $id => $s) {
    if ($s->password !== '') {
        $secrets["service $id's password"] = $s->password;
    }
}
foreach (mockState()['links'] ?? [] as $i => $link) {
    $secrets['sign-in link secret ' . $i] = $link;
}
foreach (mockState()['requests'] as $request) {
    if (isset($request['body']['admin_password'])) {
        $secrets['a WordPress password the panel received'] = $request['body']['admin_password'];
    }
}
$captured = json_encode(['logs' => array_map(static function (array $l): array {
    unset($l['replace']);
    return $l;
}, SifrunoTestWHMCS::$logs), 'messages' => $messages], JSON_UNESCAPED_SLASHES);
$leaks = array_keys(array_filter($secrets, static fn (string $secret): bool => str_contains($captured, $secret)));
check('no token or password is in anything logModuleCall received (' . count(SifrunoTestWHMCS::$logs) . ' entries) or in any message (' . count($messages) . ')', $leaks === [], implode(', ', $leaks));
check('every log entry of a panel call lists the token to replace', array_filter(SifrunoTestWHMCS::$logs, static fn (array $l): bool => $l['request'] !== '' && !in_array($token, $l['replace'], true) && !in_array($wrongToken, $l['replace'], true)) === []);

echo $failures === 0 ? "All checks passed.\n" : "$failures check(s) failed.\n";
exit($failures);
