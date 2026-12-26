<?php
/**
 * Runs the Sifruno server manager for FOSSBilling against the stand-in panel
 * the WHMCS module's tests use, over HTTPS:
 *   php integrations/fossbilling/tests/run.php
 * With FOSSBILLING_DIR set to an unpacked FOSSBilling release it uses that
 * release's Server_Manager, account objects and HTTP client instead of
 * stubs.php. Needs the php CLI with curl, json and openssl, and the openssl
 * command. It starts php -S and two TLS proxies on free loopback ports,
 * works in a new temporary folder, prints PASS or FAIL per check and exits
 * with the number of failures. No token or password is printed.
 */

declare(strict_types=1);

$work = sys_get_temp_dir() . '/sifruno-fossbilling-' . bin2hex(random_bytes(6));
mkdir($work, 0700);
$processes = [];
register_shutdown_function(static function () use (&$processes, $work): void {
    foreach ($processes as $process) {
        proc_terminate($process);
        proc_close($process);
    }
    $files = new RecursiveIteratorIterator(new RecursiveDirectoryIterator($work, FilesystemIterator::SKIP_DOTS), RecursiveIteratorIterator::CHILD_FIRST);
    foreach ($files as $file) {
        $file->isDir() ? rmdir($file->getPathname()) : unlink($file->getPathname());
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

define('PATH_DATA', $work . '/data');
mkdir(PATH_DATA, 0700);
$real = (string) getenv('FOSSBILLING_DIR');
if ($real === '') {
    require __DIR__ . '/stubs.php';
} else {
    require $real . '/vendor/autoload.php';
    define('PATH_ROOT', $real);
    define('PATH_LIBRARY', $real . '/library');
    define('PATH_CONFIG', $work . '/config.php');
    define('DEBUG', false);
    define('BIND_TO', '0');
    copy($real . '/config-sample.php', PATH_CONFIG);
    spl_autoload_register(static function (string $class) use ($real): void {
        $file = $real . '/library/' . str_replace(['_', '\\'], '/', $class) . '.php';
        if (is_file($file)) {
            require $file;
        }
    });
    echo "Using FOSSBilling's own classes from FOSSBILLING_DIR\n";
}
require __DIR__ . '/../library/Server/Manager/Sifruno.php';

/** Keeps what the manager logs. */
final class SifrunoTestLog
{
    /** @var list<string> */
    public static array $lines = [];

    public function write(array $event, string $channel = 'application'): void
    {
        self::$lines[] = $event['priorityName'] . ' ' . $event['message'];
    }
}

$token = newToken();
[$goodCert, $goodKey] = certificate($work, 'panel', 'IP:127.0.0.1,DNS:localhost');
[$otherCert, $otherKey] = certificate($work, 'other', 'DNS:other.test');
$httpPort = freePort();
$env = ['PATH' => (string) getenv('PATH'), 'SIFRUNO_MOCK_STATE' => "$work/state.json", 'SIFRUNO_MOCK_TOKEN' => $token];
touch("$work/state.json");
$mock = dirname(__DIR__, 2) . '/whmcs/tests';
$processes[] = start([PHP_BINARY, '-S', '127.0.0.1:' . $httpPort, $mock . '/mock-panel.php'], $env, "$work/mock.log");
$tlsPort = freePort();
$processes[] = start([PHP_BINARY, $mock . '/tls-proxy.php', (string) $tlsPort, $goodCert, $goodKey, (string) $httpPort], ['PATH' => (string) getenv('PATH')], "$work/proxy.log");
$otherPort = freePort();
$processes[] = start([PHP_BINARY, $mock . '/tls-proxy.php', (string) $otherPort, $otherCert, $otherKey, (string) $httpPort], ['PATH' => (string) getenv('PATH')], "$work/proxy.log");
waitFor($httpPort);
waitFor($tlsPort);
waitFor($otherPort);

/** A new manager object, as FOSSBilling makes one for every action. */
function manager(array $over = []): Server_Manager_Sifruno
{
    global $tlsPort, $token, $goodCert;
    $manager = new Server_Manager_Sifruno($over + ['host' => '127.0.0.1', 'ip' => '127.0.0.1', 'port' => $tlsPort, 'accesshash' => $token, 'username' => $goodCert]);
    $log = new Box_Log();
    $log->addWriter(new SifrunoTestLog());

    return $manager->setLog($log);
}

/** The account FOSSBilling builds from a service, its client and hosting plan. */
function account(string $username, string $domain, array $plan = [], array $client = []): Server_Account
{
    $package = new Server_Package();
    $package->setName('Hosting')->setQuota($plan['quota'] ?? '2048');
    foreach (['sifruno_plan', 'php_version'] as $key) {
        if (isset($plan[$key])) {
            $package->setCustomValue($key, $plan[$key]);
        }
    }
    $person = new Server_Client();
    $person->setEmail($client['email'] ?? 'owner@example.com')->setFullName('Test Client')->setCompany('');
    $account = new Server_Account();
    $account->setUsername($username)->setDomain($domain)->setPassword('********')->setPackage($package)->setClient($person)->setReseller($plan['reseller'] ?? false);

    return $account;
}

/** What an order's activation does: a user name, then the account. */
function order(string $domain, array $plan = []): string
{
    $username = manager()->generateUsername($domain);
    manager()->createAccount(account($username, $domain, $plan));

    return $username;
}

/** The message of the Server_Exception the work throws, or '' when it succeeds. */
function refused(Closure $work): string
{
    global $messages;
    try {
        $work();
    } catch (Server_Exception $e) {
        $messages[] = $e->getMessage();

        return $e->getMessage();
    }

    return '';
}

function record(string $username): ?array
{
    $file = PATH_DATA . '/sifruno/' . $username . '.json';

    return is_file($file) ? json_decode((string) file_get_contents($file), true) : null;
}

/** How many requests of the kind the panel got since $from. */
function sent(int $from, string $suffix = ''): int
{
    return count(array_filter(received($from), static fn (array $r): bool => $r['method'] === 'POST' && ($suffix === '' || str_ends_with($r['path'], $suffix))));
}

function mark(): int
{
    return count(mockState()['requests']);
}

$messages = [];

echo "## The form, the token and TLS\n";
$form = Server_Manager_Sifruno::getForm();
$fields = array_column($form['form']['credentials']['fields'], null, 'name');
check('the server form has the token, kept secret, and the certificate file', $form['label'] === 'Sifruno' && ($fields['accesshash']['secret'] ?? false) === true && isset($fields['username']) && in_array('accesshash', Server_Manager_Sifruno::getSecretFields(), true));
check('testConnection passes, verifying the self-signed certificate from the certificate file', manager()->testConnection() === true);
$error = refused(static fn () => manager(['accesshash' => newToken()])->testConnection());
check('a wrong token says so', str_contains($error, 'The panel refused the API token') && str_contains($error, 'HTTP 401 invalid_token'), $error);
$before = mark();
$error = refused(static fn () => manager(['accesshash' => 'not-a-token'])->testConnection());
check('a value that is not a token sends nothing', str_contains($error, 'does not hold a Sifruno API token') && mark() === $before, $error);
$error = refused(static fn () => manager(['username' => null])->testConnection());
check('without the certificate file the self-signed certificate is refused', str_contains($error, 'certificate could not be verified'), $error);
$error = refused(static fn () => manager(['port' => $otherPort, 'username' => $otherCert])->testConnection());
check('a trusted certificate for another name is refused', str_contains($error, 'certificate could not be verified'), $error);
$error = refused(static fn () => manager(['username' => 'panel-cert.pem'])->testConnection());
check('a certificate file that is not a full path is refused', str_contains($error, 'Panel certificate file is not the full path'), $error);
$closed = freePort();
$error = refused(static fn () => manager(['port' => $closed])->testConnection());
check('a closed port says nothing answered', str_contains($error, 'Nothing answered at 127.0.0.1'), $error);
check('the address without an account is the panel\'s, and asks the panel nothing', manager()->getLoginUrl(null) === 'https://127.0.0.1:' . $tlsPort . '/' && manager(['host' => 'bad host', 'ip' => null])->getLoginUrl() === '');

echo "## Creating\n";
$before = mark();
$shop = order('shop.example.com', ['php_version' => '8.2']);
$site = siteFor('shop.example.com');
check('an order makes a website with the hosting plan\'s disk quota and PHP', $site !== null && $site['quota_mib'] === 2048 && $site['php_version'] === '8.2');
check('the user name is random and FOSSBilling-safe', preg_match('/^sfr[0-9a-f]{24}$/', $shop) === 1 && manager()->generateUsername('shop.example.com') !== manager()->generateUsername('shop.example.com'));
check('its record names the domain, the job and the website', (record($shop)['state'] ?? '') === 'made' && record($shop)['domain'] === 'shop.example.com' && record($shop)['account_id'] === $site['account_id'] && record($shop)['job_id'] !== null);
$create = array_values(array_filter(received($before), static fn (array $r): bool => $r['path'] === '/api/v1/websites/wordpress'))[0]['body'] ?? [];
$password = (string) ($create['admin_password'] ?? '');
check('WordPress gets the client\'s email and a 32-character password of its own', ($create['admin_email'] ?? '') === 'owner@example.com' && strlen($password) === 32);
check('the record holds no password or token', !str_contains((string) file_get_contents(PATH_DATA . '/sifruno/' . $shop . '.json'), $password) && !str_contains((string) file_get_contents(PATH_DATA . '/sifruno/' . $shop . '.json'), $token));

$before = mark();
$error = refused(static fn () => manager()->createAccount(account($shop, 'shop.example.com')));
check('a second order with the same user name is refused: it may not adopt the website', str_contains($error, 'already has a website') && sent($before) === 0, $error);
$error = refused(static fn () => manager()->createAccount(account('sfr' . str_repeat('a', 24), 'new.example.com')));
check('a user name the manager did not hand out is refused', str_contains($error, 'no matching record') && sent($before) === 0, $error);
$error = refused(static fn () => manager()->createAccount(account('shopexa3', 'new.example.com')));
check('a user name from the order\'s configuration is refused', str_contains($error, 'was not made by this server manager') && sent($before) === 0, $error);
$key = manager()->generateUsername('a.example.com');
$error = refused(static fn () => manager()->createAccount(account($key, 'b.example.com')));
check('a user name handed out for another domain is refused', str_contains($error, 'no matching record') && sent($before) === 0, $error);
$error = refused(static fn () => manager()->createAccount(account($key, 'a.example.com', ['reseller' => true])));
check('a reseller is refused', str_contains($error, 'no reseller accounts') && sent($before) === 0, $error);
$error = refused(static fn () => manager()->createAccount(account($key, 'a.example.com', [], ['email' => 'no'])));
check('a client without a plain email sends nothing', str_contains($error, 'email') && sent($before) === 0, $error);
$error = refused(static fn () => manager()->createAccount(account($key, 'a.example.com', ['quota' => '500'])));
check('a disk quota below 1024 MB sends nothing', str_contains($error, 'disk quota') && sent($before) === 0, $error);
$error = refused(static fn () => manager()->createAccount(account($key, 'a.example.com', ['php_version' => '7.4'])));
check('a PHP version the wizard does not take sends nothing', str_contains($error, 'php_version') && sent($before) === 0, $error);
$error = refused(static fn () => manager()->createAccount(account($key, '127.0.0.1')));
check('an address is not a domain', str_contains($error, 'plain domain name') && sent($before) === 0, $error);
$error = refused(static fn () => manager(['port' => $closed])->createAccount(account($key, 'a.example.com')));
check('a panel that cannot be reached leaves the order able to try again', str_contains($error, 'Nothing answered') && record($key)['state'] === 'issued', $error);
$error = refused(static fn () => manager()->createAccount(account($key, 'a.example.com', ['sifruno_plan' => 'Nope'])));
check('a plan the panel does not have creates nothing and says so', str_contains($error, 'There is no plan "Nope"') && siteFor('a.example.com') === null && record($key)['state'] === 'issued', $error);
$key = order('plan.example.com', ['sifruno_plan' => 'Starter', 'quota' => '2048']);
check('a hosting plan with sifruno_plan uses the panel\'s plan, not the quota', (siteFor('plan.example.com')['quota_mib'] ?? 0) === 5120 && (siteFor('plan.example.com')['plan']['name'] ?? '') === 'Starter');
$free = order('free.example.com', ['quota' => 'unlimited']);
check('an unlimited quota leaves the panel\'s default', (siteFor('free.example.com')['quota_mib'] ?? 0) === 1024 && (siteFor('free.example.com')['php_version'] ?? '') === '8.3');
$dup = manager()->generateUsername('shop.example.com');
$error = refused(static fn () => manager()->createAccount(account($dup, 'shop.example.com')));
check('a domain that already has a website is refused by the panel and nothing is recorded for it', str_contains($error, 'already belongs') && record($dup)['state'] === 'issued', $error);
$key = manager()->generateUsername('fail-now.example.com');
$error = refused(static fn () => manager()->createAccount(account($key, 'fail-now.example.com')));
check('a job that fails at once fails the activation with the panel\'s words', str_contains($error, 'no free user IDs') && record($key)['state'] === 'issued', $error);

echo "## Suspend, unsuspend and revisions\n";
manager()->suspendAccount(account($shop, 'shop.example.com'));
check('suspend suspends', siteFor('shop.example.com')['state'] === 'suspended');
manager()->unsuspendAccount(account($shop, 'SHOP.example.com'));
check('unsuspend resumes', siteFor('shop.example.com')['state'] === 'active');
$id = siteFor('shop.example.com')['account_id'];
mockState(static function (array $s) use ($id): array { $s['bump'][$id] = 1; return $s; });
$before = mark();
manager()->suspendAccount(account($shop, 'shop.example.com'));
check('a change in between is read again and retried', sent($before, '/state') === 2 && siteFor('shop.example.com')['state'] === 'suspended');
mockState(static function (array $s) use ($id): array { $s['bump'][$id] = 5; return $s; });
$before = mark();
$error = refused(static fn () => manager()->unsuspendAccount(account($shop, 'shop.example.com')));
check('after three tries it gives up', sent($before, '/state') === 3 && str_contains($error, 'changed after the page loaded'), $error);
mockState(static function (array $s): array { $s['bump'] = []; return $s; });
manager()->unsuspendAccount(account($shop, 'shop.example.com'));

echo "## Changing the hosting plan\n";
$change = static function (string $username, string $domain, array $plan): void {
    $account = account($username, $domain, $plan);
    manager()->changeAccountPackage($account, $account->getPackage());
};
$before = mark();
$change($shop, 'shop.example.com', ['quota' => '4096', 'php_version' => '8.4']);
check('a larger hosting plan sets PHP and the disk quota', siteFor('shop.example.com')['quota_mib'] === 4096 && siteFor('shop.example.com')['php_version'] === '8.4' && sent($before) === 2);
$before = mark();
$change($shop, 'shop.example.com', ['quota' => '4096', 'php_version' => '8.4']);
check('the same plan again sends nothing', sent($before) === 0);
$change($shop, 'shop.example.com', ['quota' => '4096']);
check('a plan without php_version leaves PHP alone', siteFor('shop.example.com')['php_version'] === '8.4' && sent($before) === 0);
$error = refused(static fn () => $change($shop, 'shop.example.com', ['quota' => '2048', 'php_version' => '8.1']));
check('a smaller quota is refused before anything is sent', str_contains($error, 'cannot shrink') && sent($before) === 0, $error);
$change($shop, 'shop.example.com', ['sifruno_plan' => 'Business']);
check('a plan with sifruno_plan puts the website on it', (siteFor('shop.example.com')['plan']['name'] ?? '') === 'Business' && siteFor('shop.example.com')['quota_mib'] === 20480);

echo "## Never another website\n";
$other = order('other.example.com');
$before = mark();
$attempts = [
    'the domain changed in FOSSBilling to another order\'s' => account($shop, 'other.example.com'),
    'the user name changed to another order\'s' => account($other, 'shop.example.com'),
    'a user name with no record' => account('sfr' . str_repeat('b', 24), 'shop.example.com'),
    'a user name the manager never made' => account('shopexa3', 'shop.example.com'),
    'a path in the user name' => account('../' . $shop, 'shop.example.com'),
];
$imported = manager()->generateUsername('other.example.com');
$attempts['an imported service (a user name, no creation)'] = account($imported, 'other.example.com');
foreach ($attempts as $name => $wrong) {
    $errors = [
        refused(static fn () => manager()->cancelAccount($wrong)),
        refused(static fn () => manager()->suspendAccount($wrong)),
        refused(static fn () => manager()->unsuspendAccount($wrong)),
        refused(static fn () => manager()->changeAccountPackage($wrong, $wrong->getPackage())),
        refused(static fn () => manager()->synchronizeAccount($wrong)),
    ];
    check('cancel, suspend, unsuspend, change and sync refuse ' . $name, !in_array('', $errors, true) && sent($before) === 0, implode(' | ', $errors));
}
check('both websites are untouched', siteFor('shop.example.com')['state'] === 'active' && siteFor('other.example.com')['state'] === 'active');
check('an order that never got a user name cancels and deletes nothing', manager()->cancelAccount(account('', 'shop.example.com')) === true && sent($before) === 0 && siteFor('shop.example.com') !== null);

$saved = mockState();
$otherID = siteFor('other.example.com')['account_id'];
mockState(static function (array $s) use ($otherID): array { $s['sites'][$otherID]['domain'] = 'renamed.example.com'; return $s; });
$error = refused(static fn () => manager()->cancelAccount(account($other, 'other.example.com')));
check('a website whose domain changed in the panel is not deleted', str_contains($error, 'now has the domain renamed.example.com') && sent($before) === 0, $error);
mockState(static function (array $s): array { $s['sites'] = []; $s['jobs'] = []; return $s; });
$error = refused(static fn () => manager()->cancelAccount(account($other, 'other.example.com')));
check('a panel that knows neither website nor job (another panel) is not taken as deleted', str_contains($error, 'does not know the website') && sent($before) === 0 && record($other)['state'] === 'made', $error);
mockState(static fn (): array => $saved);
mockState(static function (array $s) use ($otherID): array { unset($s['sites'][$otherID]); return $s; });
$error = refused(static fn () => manager()->cancelAccount(account($other, 'other.example.com')));
check('a website the panel stopped showing, with no word of a delete, is refused', str_contains($error, 'does not show the website') && record($other)['state'] === 'made', $error);
mockState(static function (array $s) use ($other, $otherID): array { $s['jobs'][record($other)['job_id']]['removed_at'] = '2026-01-01T00:00:00Z'; return $s; });
$error = refused(static fn () => manager()->suspendAccount(account($other, 'other.example.com')));
check('suspending a website deleted in the panel says so', str_contains($error, 'was deleted in the panel'), $error);
check('cancelling it succeeds, as the panel records the delete', manager()->cancelAccount(account($other, 'other.example.com')) === true && record($other)['state'] === 'cancelled' && sent($before) === 0);

file_put_contents(PATH_DATA . '/sifruno/' . $free . '.json', '{"state":"made"');
$error = refused(static fn () => manager()->cancelAccount(account($free, 'free.example.com')));
check('a damaged record is refused, not treated as none', str_contains($error, 'damaged') && sent($before) === 0 && siteFor('free.example.com') !== null, $error);

echo "## Cancel and activate again\n";
$before = mark();
check('cancel deletes the website with its domain confirmed', manager()->cancelAccount(account($shop, 'shop.example.com')) === true && siteFor('shop.example.com') === null && sent($before, '/delete') === 1 && record($shop)['state'] === 'cancelled');
check('cancelling again does nothing', manager()->cancelAccount(account($shop, 'shop.example.com')) === true && sent($before, '/delete') === 1);
$error = refused(static fn () => manager()->suspendAccount(account($shop, 'shop.example.com')));
check('suspending a cancelled order says the website is gone', str_contains($error, 'was deleted when the order was cancelled'), $error);
$error = refused(static fn () => manager()->createAccount(account($shop, 'else.example.com')));
check('activating it again for another domain is refused', str_contains($error, 'no matching record'), $error);
manager()->createAccount(account($shop, 'shop.example.com'));
check('activating it again makes a new website', siteFor('shop.example.com') !== null && record($shop)['account_id'] === siteFor('shop.example.com')['account_id']);

echo "## A job that takes longer\n";
$before = mark();
$slow = order('slow-one.example.com');
check('activation returns while the job runs, and records the job', record($slow)['state'] === 'made' && record($slow)['account_id'] === null && siteFor('slow-one.example.com') === null);
$error = refused(static fn () => manager()->cancelAccount(account($slow, 'slow-one.example.com')));
check('cancel waits for it', str_contains($error, 'still being created') && record($slow)['state'] === 'made', $error);
mockState(static function (array $s) use ($slow): array { $s['jobs'][record($slow)['job_id']]['release'] = true; return $s; });
manager()->suspendAccount(account($slow, 'slow-one.example.com'));
check('once it finished, the website is found by the job and recorded', siteFor('slow-one.example.com')['state'] === 'suspended' && record($slow)['account_id'] === siteFor('slow-one.example.com')['account_id']);

$late = order('slow-fail.example.com');
mockState(static function (array $s) use ($late): array {
    $job = record($late)['job_id'];
    $s['jobs'][$job]['state'] = 'failed';
    $s['jobs'][$job]['error'] = ['step' => 'account', 'what' => 'The hosting account was not created.', 'why' => 'No space.', 'next' => 'Free some space.', 'technical' => ''];
    return $s;
});
$error = refused(static fn () => manager()->synchronizeAccount(account($late, 'slow-fail.example.com')));
check('sync shows why a later failure happened', str_contains($error, 'No space.') && str_contains($error, 'cancel the order'), $error);
check('and cancel then succeeds, with nothing to delete', manager()->cancelAccount(account($late, 'slow-fail.example.com')) === true && record($late)['state'] === 'cancelled');

echo "## What Sifruno cannot do\n";
$before = mark();
$mine = account($shop, 'shop.example.com');
check('a new password, user name, domain or IP is refused and nothing is sent',
    str_contains(refused(static fn () => manager()->changeAccountPassword($mine, 'whatever-new-one')), 'cannot be changed')
    && str_contains(refused(static fn () => manager()->changeAccountUsername($mine, 'other')), 'cannot be changed')
    && str_contains(refused(static fn () => manager()->changeAccountDomain($mine, 'x.example.com')), 'cannot be changed')
    && str_contains(refused(static fn () => manager()->changeAccountIp($mine, '192.0.2.9')), 'IP address') && sent($before) === 0);

echo "## Login to Control Panel\n";
$url = manager()->getLoginUrl(account($shop, 'shop.example.com'));
$login = 'fb-' . substr($shop, 3);
check('the client gets a one-time link, from a login of this order alone', str_starts_with($url, 'https://panel.example.test/sign-in#') && (mockState()['logins'][$login]['websites'] ?? []) === [siteFor('shop.example.com')['account_id']]);
$logged = implode("\n", SifrunoTestLog::$lines);
check('the link is not logged', !str_contains($logged, substr($url, strpos($url, '#') + 1)));
mockState(static function (array $s): array { $s['sign_in'] = 'scope'; return $s; });
$error = refused(static fn () => manager()->getLoginUrl(account($shop, 'shop.example.com')));
$logged = implode("\n", SifrunoTestLog::$lines);
check('a websites-only token: the client is sent to support and the log says which access to choose', $error === 'Could not open the panel. This order cannot open it right now. Contact support.' && str_contains($logged, 'Websites and client sign-in'), $error);
mockState(static function (array $s): array { $s['sign_in'] = 'ok'; return $s; });
$before = mark();
$error = refused(static fn () => manager()->getLoginUrl(account($shop, 'slow-one.example.com')));
check('a client cannot open another order\'s website', $error !== '' && sent($before) === 0, $error);
$error = refused(static fn () => manager()->getLoginUrl(account($slow, 'slow-one.example.com')));
check('a suspended website cannot be opened', $error !== '' && sent($before) === 0, $error);

echo "## Secrets\n";
$all = implode("\n", [...SifrunoTestLog::$lines, ...$messages]);
$passwords = array_filter(array_map(static fn (array $r): string => (string) ($r['body']['admin_password'] ?? ''), mockState()['requests']));
check('no token or password is in a log line or message', count(SifrunoTestLog::$lines) > 5 && count($passwords) > 3 && !str_contains($all, $token)
    && array_filter($passwords, static fn (string $p): bool => str_contains($all, $p)) === []);

echo $failures === 0 ? "All checks passed.\n" : "$failures checks failed.\n";
exit(min($failures, 255));
