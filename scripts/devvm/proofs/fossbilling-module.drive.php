<?php
/**
 * Runs the Sifruno server manager for FOSSBilling on the dev VM against the
 * real panel and broker. `proof.sh fossbilling-module` runs it through
 * fossbilling-module.guest.sh with the VM's lsphp CLI; FOSSBilling itself is
 * replaced by integrations/fossbilling/tests/stubs.php, whose HTTP client is
 * lsphp's curl. The tokens come from files and are not printed.
 *   php fossbilling-module.drive.php DIR PORT CA_FILE TOKEN_FILE SIGN_IN_TOKEN_FILE DOMAIN
 * DIR holds library/ and tests/stubs.php; the panel serves HTTPS on
 * 127.0.0.1:PORT. Exits with the number of failed checks.
 */

declare(strict_types=1);

[, $dir, $port, $ca, $tokenFile, $signInFile, $domain] = $argv + array_fill(0, 7, '');
define('PATH_DATA', $dir . '/data');
mkdir(PATH_DATA, 0700);
require $dir . '/tests/stubs.php';
require $dir . '/library/Server/Manager/Sifruno.php';

$fails = 0;
function check(string $name, bool $ok, string $detail = ''): void
{
    global $fails;
    echo ($ok ? 'PASS' : 'FAIL') . '  ' . $name . (!$ok && $detail !== '' ? ' (' . $detail . ')' : '') . "\n";
    if (!$ok) {
        $fails++;
    }
}

final class SifrunoProofLog
{
    /** @var list<string> */
    public static array $lines = [];

    public function write(array $event): void
    {
        self::$lines[] = $event['message'];
    }
}

/**
 * Asks OpenLiteSpeed on this VM for the site: [status, body].
 */
function site(string $domain): array
{
    $handle = curl_init('http://127.0.0.1/');
    curl_setopt_array($handle, [CURLOPT_HTTPHEADER => ['Host: ' . $domain], CURLOPT_RETURNTRANSFER => true, CURLOPT_TIMEOUT => 60]);
    $body = (string) curl_exec($handle);
    $status = (int) curl_getinfo($handle, CURLINFO_RESPONSE_CODE);
    curl_close($handle);

    return [$status, $body];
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

$token = trim((string) file_get_contents($tokenFile));
$signIn = trim((string) file_get_contents($signInFile));
$server = ['host' => '127.0.0.1', 'port' => (int) $port, 'accesshash' => $token, 'username' => $ca];
$messages = [];

function manager(array $over = []): Server_Manager_Sifruno
{
    global $server;
    $log = new Box_Log();
    $log->addWriter(new SifrunoProofLog());

    return (new Server_Manager_Sifruno($over + $server))->setLog($log);
}

function account(string $username, string $domain, string $quota = '1024'): Server_Account
{
    $package = new Server_Package();
    $package->setName('Proof')->setQuota($quota)->setCustomValue('php_version', '8.3');
    $client = new Server_Client();
    $client->setEmail('owner@proof.test')->setFullName('Proof Client')->setCompany('');
    $account = new Server_Account();
    $account->setUsername($username)->setDomain($domain)->setPassword('********')->setPackage($package)->setClient($client)->setReseller(false);

    return $account;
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

/** The panel's websites with this domain, asked past the manager. */
function websites(string $domain): array
{
    global $port, $ca, $token;
    $handle = curl_init('https://127.0.0.1:' . $port . '/api/v1/websites/sites');
    curl_setopt_array($handle, [CURLOPT_HTTPHEADER => ['Authorization: Bearer ' . $token], CURLOPT_CAINFO => $ca, CURLOPT_RETURNTRANSFER => true, CURLOPT_TIMEOUT => 60]);
    $data = json_decode((string) curl_exec($handle), true);
    curl_close($handle);
    if (!is_array($data['sites'] ?? null)) {
        return [['state' => 'the list could not be read']];
    }

    return array_values(array_filter($data['sites'], static fn (array $s): bool => $s['domain'] === $domain));
}

function record(string $username): array
{
    return (array) json_decode((string) @file_get_contents(PATH_DATA . '/sifruno/' . $username . '.json'), true);
}

/** Creates the website and waits until sync, which reads the job, is content. */
function create(string $username, string $domain): string
{
    $error = refused(static fn () => manager()->createAccount(account($username, $domain)));
    $until = time() + 20 * 60;
    while ($error === '') {
        $sync = refused(static fn () => manager()->synchronizeAccount(account($username, $domain)));
        if ($sync === '') {
            break;
        }
        if (!str_contains($sync, 'still being created') || time() > $until) {
            return $sync;
        }
        sleep(10);
    }

    return $error;
}

echo "## The connection over HTTPS\n";
check('testConnection passes, verifying the panel\'s self-signed certificate', refused(static fn () => manager()->testConnection()) === '');
$error = refused(static fn () => manager(['username' => null])->testConnection());
check('without the certificate file the certificate is refused', str_contains($error, 'certificate could not be verified'), $error);

echo "## createAccount\n";
$username = manager()->generateUsername($domain);
$error = create($username, $domain);
check('an order for ' . $domain . ' makes its website', $error === '', $error);
check('the panel lists exactly that website, and the record names it', count(websites($domain)) === 1 && (websites($domain)[0]['account_id'] ?? '') === (record($username)['account_id'] ?? null));
$wordpress = static fn (array $answer): bool => $answer[0] === 200 && str_contains($answer[1], 'wp-content');
check('the site serves WordPress', siteAnswers($domain, $wordpress));

echo "## Never another website\n";
$other = manager()->generateUsername($domain);
$error = refused(static fn () => manager()->cancelAccount(account($other, $domain)));
check('another order of the same domain cannot delete it', str_contains($error, 'made no website') && count(websites($domain)) === 1, $error);
$error = refused(static fn () => manager()->cancelAccount(account($username, 'else.proof.test')));
check('the order with another domain cannot delete it', str_contains($error, 'was made for ' . $domain) && count(websites($domain)) === 1, $error);
$error = refused(static fn () => manager()->createAccount(account($username, $domain)));
check('a second creation with its user name is refused', str_contains($error, 'already has a website'), $error);

echo "## Suspend, unsuspend and the hosting plan\n";
check('suspendAccount succeeds', refused(static fn () => manager()->suspendAccount(account($username, $domain))) === '');
check('the suspended site answers 403', siteAnswers($domain, static fn (array $a): bool => $a[0] === 403));
check('unsuspendAccount succeeds', refused(static fn () => manager()->unsuspendAccount(account($username, $domain))) === '');
check('the site serves WordPress again', siteAnswers($domain, $wordpress));
$bigger = account($username, $domain, '2048');
$error = refused(static fn () => manager()->changeAccountPackage($bigger, $bigger->getPackage()));
check('a larger hosting plan is applied', $error === '', $error);
$smaller = account($username, $domain, '1024');
$error = refused(static fn () => manager()->changeAccountPackage($smaller, $smaller->getPackage()));
check('the quota is now 2048 MB and a smaller one is refused', str_contains($error, '2048 MB') && str_contains($error, 'cannot shrink'), $error);

echo "## Login to Control Panel\n";
$error = refused(static fn () => manager()->getLoginUrl(account($username, $domain)));
check('a Websites only token cannot sign a client in', str_contains($error, 'Contact support') && str_contains(implode("\n", SifrunoProofLog::$lines), 'Websites and client sign-in'), $error);
$url = '';
$error = refused(static function () use (&$url, $username, $domain, $signIn): void {
    $url = manager(['accesshash' => $signIn])->getLoginUrl(account($username, $domain));
});
check('with the sign-in token the client gets the panel\'s setup link', preg_match('~^https://127\.0\.0\.1(:\d+)?/setup#[A-Za-z0-9_-]{43}$~', $url) === 1, $error);

echo "## Deleted in the panel, then cancelled\n";
$site = websites($domain)[0] ?? [];
$handle = curl_init('https://127.0.0.1:' . $port . '/api/v1/websites/sites/' . ($site['account_id'] ?? '') . '/delete');
curl_setopt_array($handle, [CURLOPT_POST => true, CURLOPT_POSTFIELDS => json_encode(['confirm_domain' => $domain, 'expected_revision' => $site['revision'] ?? 0]),
    CURLOPT_HTTPHEADER => ['Authorization: Bearer ' . $token, 'Content-Type: application/json'], CURLOPT_CAINFO => $ca, CURLOPT_RETURNTRANSFER => true, CURLOPT_TIMEOUT => 660]);
curl_exec($handle);
check('the website is deleted past the manager', (int) curl_getinfo($handle, CURLINFO_RESPONSE_CODE) === 200 && websites($domain) === []);
curl_close($handle);
$error = refused(static fn () => manager()->suspendAccount(account($username, $domain)));
check('suspending it says it was deleted', str_contains($error, 'was deleted in the panel'), $error);
check('cancelling it succeeds', refused(static fn () => manager()->cancelAccount(account($username, $domain))) === '' && (record($username)['state'] ?? '') === 'cancelled');

echo "## Activate again, then cancelAccount\n";
$error = create($username, $domain);
check('activating the cancelled order makes a new website', $error === '' && count(websites($domain)) === 1, $error);
$error = refused(static fn () => manager()->cancelAccount(account($username, $domain)));
check('cancelAccount deletes it', $error === '' && websites($domain) === [], $error);
check('the domain no longer serves WordPress', siteAnswers($domain, static fn (array $a): bool => !str_contains($a[1], 'wp-content')));

echo "## Secrets\n";
$captured = implode("\n", [...SifrunoProofLog::$lines, ...$messages]) . implode("\n", array_map('file_get_contents', glob(PATH_DATA . '/sifruno/*.json') ?: []));
check('no token is in a log line, a message or a record (' . count(SifrunoProofLog::$lines) . ' log lines, ' . count($messages) . ' messages)',
    count(SifrunoProofLog::$lines) > 3 && count($messages) > 3 && $token !== '' && $signIn !== '' && !str_contains($captured, $token) && !str_contains($captured, $signIn));
exit($fails);
