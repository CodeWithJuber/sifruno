<?php

declare(strict_types=1);
/**
 * Sifruno server manager for FOSSBilling. Copy this file to
 * library/Server/Manager/Sifruno.php of a FOSSBilling installation; see
 * integrations/fossbilling/README.md.
 *
 * Each hosting order is one WordPress website on a Sifruno panel. The manager
 * calls the panel's API with an API token over HTTPS whose certificate is
 * always verified, with FOSSBilling's HTTP client.
 *
 * Server settings in FOSSBilling (Hosting > Servers):
 *   Hostname               a name the panel serves over HTTPS (--panel-host)
 *   API token              the token, sfr_..., from Security > API tokens
 *   Panel certificate file the full path of the panel's certificate on this
 *                          server when it is self-signed, else empty
 *   Connection port        the panel's HTTPS port; 8443 when empty
 *
 * Which website belongs to which order. FOSSBilling stores only a user name
 * and a domain for a manager, and an admin can change both without the
 * manager being asked: by editing the user name, or by changing either on an
 * order that is suspended, cancelled or past its expiry date. So neither is
 * trusted on its own. generateUsername
 * makes a random user name, and the manager keeps one record per user name in
 * FOSSBilling's data/sifruno folder with the domain, the panel's job and the
 * website's account ID. A website is changed or deleted only when the user
 * name has a record, the order's domain is the record's, and the panel's
 * website has that account ID and that domain. No website is ever picked by
 * its domain.
 *
 * Creating a website is a panel job of minutes. createAccount starts it,
 * follows it for CREATE_WAIT seconds to catch an early failure and returns,
 * because FOSSBilling creates accounts inside payment callbacks and browser
 * requests. Later actions read the job and say plainly while it runs or after
 * it failed.
 */
class Server_Manager_Sifruno extends Server_Manager
{
    public const PHP_VERSIONS = ['8.1', '8.2', '8.3', '8.4'];
    public const DEFAULT_PHP = '8.3';

    /** Seconds createAccount follows the job, and how often it asks. */
    public const CREATE_WAIT = 15;
    public const POLL_EVERY = 3;

    private const DEFAULT_PORT = 8443;
    private const CONNECT_TIMEOUT = 10;
    private const READ_TIMEOUT = 30;
    // The panel gives starting a job 60 seconds, and a website change 11
    // minutes; a delete may take 10.
    private const START_TIMEOUT = 60;
    private const CHANGE_TIMEOUT = 660;
    private const MAX_RESPONSE = 8 << 20;
    /** The exception code of a request that never reached the panel. */
    private const NOT_SENT = 1;

    private const USERNAME = '/^sfr[0-9a-f]{24}$/D';
    private const ID = '/^[0-9a-f]{32}$/D';

    public static function getForm(): array
    {
        return [
            'label' => 'Sifruno',
            'form' => [
                'credentials' => [
                    'fields' => [
                        [
                            'name' => 'accesshash',
                            'type' => 'text',
                            'label' => 'API token',
                            'placeholder' => 'sfr_... from Security > API tokens in the panel',
                            'required' => true,
                            'secret' => true,
                        ],
                        [
                            'name' => 'username',
                            'type' => 'text',
                            'label' => 'Panel certificate file',
                            'placeholder' => 'Full path, only for a self-signed panel. Enter none to clear it.',
                            'required' => false,
                        ],
                    ],
                ],
            ],
        ];
    }

    public static function getSecretFields(): array
    {
        return ['accesshash', 'password'];
    }

    /**
     * The user name FOSSBilling stores on the service: random, so it names
     * one service only, and recorded with the domain before it is handed out.
     */
    #[Override]
    public function generateUsername(string $domain): string
    {
        $key = 'sfr' . bin2hex(random_bytes(12));
        $this->locked(function () use ($key, $domain): void {
            $this->writeRecord($key, ['state' => 'issued', 'domain' => strtolower(trim($domain)), 'job_id' => null, 'account_id' => null]);
        });

        return $key;
    }

    public function testConnection(): bool
    {
        $what = 'The connection test failed';
        $this->records($what);
        $this->sites($what);

        return true;
    }

    public function createAccount(Server_Account $account): bool
    {
        $domain = $this->domain($account);
        $what = 'Could not create the website for ' . $domain;
        if ($account->getReseller()) {
            throw $this->error($what . '. Sifruno has no reseller accounts, so nothing was sent to the panel. Turn off "reseller" on the product.');
        }
        $key = (string) $account->getUsername();
        if (preg_match(self::USERNAME, $key) !== 1) {
            throw $this->error($what . '. The order\'s user name was not made by this server manager, so the manager cannot tell its website from another order\'s. Nothing was sent to the panel. Remove "username" from the product\'s and the order\'s configuration, then activate the order again.');
        }
        $package = $account->getPackage();
        $php = $this->phpVersion($package, $what) ?? self::DEFAULT_PHP;
        $limits = $this->limits($package, $what);
        $email = trim((string) $account->getClient()?->getEmail());
        if ($email === '' || strlen($email) > 100 || filter_var($email, FILTER_VALIDATE_EMAIL) === false) {
            throw $this->error($what . '. The client\'s email address is missing or is not a plain address, and WordPress needs one for its admin, so nothing was sent to the panel. Correct it on the client\'s profile, then try again.');
        }
        $this->connection($what);

        // Only a user name this manager handed out for this domain, or one
        // whose website it deleted, may make a website: a user name that
        // already has one belongs to another order.
        $before = $this->locked(function () use ($key, $domain, $what): array {
            $record = $this->readRecord($key, $what);
            if ($record === null || $record['domain'] !== $domain) {
                throw $this->error($what . '. This order\'s user name was not made by this server manager for this domain (no matching record in FOSSBilling\'s data/sifruno folder), so nothing was sent to the panel. Remove "username" from the product\'s and the order\'s configuration and activate the order again.');
            }
            if ($record['state'] !== 'issued' && $record['state'] !== 'cancelled') {
                throw $this->error($what . '. The user name ' . $key . ' already has a website, or one was asked for and the answer never came, so nothing was sent. Look for ' . $domain . ' under Websites in the panel; the README says how to repair the record.');
            }
            $this->writeRecord($key, ['state' => 'creating', 'job_id' => null, 'account_id' => null] + $record);

            return $record;
        });

        try {
            // Nobody is told this password: FOSSBilling keeps none for the
            // client. The client sets one with WordPress's "Lost your
            // password?".
            $res = $this->call($what, 'POST', '/api/v1/websites/wordpress', [
                'domain' => $domain,
                'title' => $domain,
                'admin_user' => $this->adminUser($domain),
                'admin_email' => $email,
                'admin_password' => rtrim(strtr(base64_encode(random_bytes(24)), '+/', '-_'), '='),
                'php_version' => $php,
            ] + $limits, self::START_TIMEOUT);
            $job = $res['data']['job'] ?? null;
            if ($res['status'] !== 202 || !is_array($job) || !$this->validId($job['id'] ?? null)) {
                $error = $this->fail($what, $res);
                // A refusal started nothing. Anything else may have.
                if (($res['status'] >= 400 && $res['status'] < 500) || $res['status'] === 503) {
                    $this->restore($key, $before);
                }
                throw $error;
            }
        } catch (Server_Exception $e) {
            if ($e->getCode() === self::NOT_SENT) {
                $this->restore($key, $before);
            }
            throw $e;
        }
        $record = ['state' => 'made', 'job_id' => $job['id'], 'account_id' => null] + $before;
        $this->save($key, $record, $what . '. The website is being created on the panel, but FOSSBilling could not record it (data/sifruno is not writable), so no later action would find it. Delete it in the panel when it is ready, make the folder writable, then activate the order again.');
        $this->getLog()?->info('Sifruno: started website job ' . $job['id'] . ' for ' . $domain . '.');

        $job = $this->follow($what, $job);
        if (($job['state'] ?? '') === 'failed') {
            $this->restore($key, $before);
            throw $this->error($what . '. ' . $this->jobFailure($job));
        }
        if (($job['state'] ?? '') === 'succeeded' && $this->validId($job['result']['account_id'] ?? null)) {
            $this->save($key, ['account_id' => $job['result']['account_id']] + $record, $what . '. The website was created, but data/sifruno is not writable. Make it writable, then activate the order again.');
        }

        return true;
    }

    public function suspendAccount(Server_Account $account): bool
    {
        return $this->setState($account, 'suspended', 'Could not suspend');
    }

    public function unsuspendAccount(Server_Account $account): bool
    {
        return $this->setState($account, 'active', 'Could not unsuspend');
    }

    /**
     * Deletes the website, its database and its hosting account. The domain
     * is sent as confirm_domain, so the panel refuses a website that has
     * another one.
     */
    public function cancelAccount(Server_Account $account): bool
    {
        // FOSSBilling stores the user name only once an account was created,
        // so an order without one (a failed activation) has nothing to delete.
        if ((string) $account->getUsername() === '') {
            $this->getLog()?->info('Sifruno: the order for ' . $account->getDomain() . ' never got a user name, so it has no website; nothing was deleted.');

            return true;
        }
        $domain = $this->domain($account);
        $what = 'Could not delete the website for ' . $domain;
        $record = $this->record($account, $domain, $what);
        if ($record['state'] === 'cancelled') {
            $this->getLog()?->info('Sifruno: the website for ' . $domain . ' was deleted before; nothing to do.');

            return true;
        }
        for ($try = 1; ; $try++) {
            $found = $this->find($account, $record, $what);
            if ($found['site'] === null) {
                break;
            }
            $site = $found['site'];
            $res = $this->change($what, '/api/v1/websites/sites/' . $site['account_id'] . '/delete', ['confirm_domain' => $domain, 'expected_revision' => $site['revision']]);
            if ($res['status'] === 200) {
                break;
            }
            if ($res['status'] !== 409 || $try === 3) {
                throw $this->fail($what, $res);
            }
        }
        if ($found['site'] === null && $found['gone'] === 'failed') {
            $this->getLog()?->info('Sifruno: creating the website for ' . $domain . ' had failed (job ' . $record['job_id'] . '), so there was nothing to delete.');
        } else {
            $this->getLog()?->info('Sifruno: the website for ' . $domain . ' is deleted.');
        }
        $this->save((string) $account->getUsername(), ['state' => 'cancelled', 'job_id' => null, 'account_id' => null] + $record, $what . '. The panel has no website for it any more, but data/sifruno is not writable. Make it writable, then cancel again.');

        return true;
    }

    /**
     * Applies the new hosting plan: its panel plan, or else its disk quota,
     * and its PHP version if it names one. Only what differs is sent. The
     * panel cannot shrink a disk, so a smaller quota is refused before
     * anything is sent, and FOSSBilling then keeps the old hosting plan.
     * FOSSBilling does not call this for a suspended or expired order.
     */
    public function changeAccountPackage(Server_Account $account, Server_Package $package): bool
    {
        $domain = $this->domain($account);
        $what = 'Could not change the package of the website for ' . $domain;
        $php = $this->phpVersion($package, $what);
        $limits = $this->limits($package, $what);
        $plan = $limits['plan'] ?? '';
        $disk = $limits['quota_mib'] ?? null;

        $site = $this->site($account, $what);
        $quota = is_int($site['quota_mib'] ?? null) ? $site['quota_mib'] : 0;
        if ($disk !== null && $quota > 0 && $disk < $quota) {
            throw $this->error($what . '. The new hosting plan\'s disk quota is ' . $disk . ' MB, but the website\'s on the panel is ' . $quota . ' MB and the panel cannot shrink it, so nothing was changed. Keep a disk quota of at least ' . $quota . ' MB on the hosting plan, or move the website to a new order by hand.');
        }
        // The plan first: one the panel does not have, or too small for the
        // website, then changes nothing. A website already on it is sent
        // again only when it has the plan's old limits; limits an admin
        // changed by hand are kept.
        if ($plan !== '') {
            $now = is_array($site['plan'] ?? null) ? $site['plan'] : [];
            if (!$this->isOnPlan($now, $plan) || ($now['standing'] ?? '') === 'earlier') {
                $this->retry($account, $what, 'plan', ['plan' => $plan]);
            }
        }
        if ($php !== null && ($site['php_version'] ?? '') !== $php) {
            $this->retry($account, $what, 'php', ['php_version' => $php]);
        }
        if ($disk !== null && $disk !== $quota) {
            $this->retry($account, $what, 'disk', ['quota_mib' => $disk]);
        }

        return true;
    }

    /**
     * Reads the website, so the admin sees what is wrong with it (still being
     * built, failed, gone). Nothing is changed on either side.
     */
    public function synchronizeAccount(Server_Account $account): Server_Account
    {
        $this->site($account, 'Could not synchronize the website for ' . $this->domain($account));

        return clone $account;
    }

    public function changeAccountPassword(Server_Account $account, string $newPassword): never
    {
        throw $this->error('A hosting password cannot be changed here, so nothing was changed. Use "Login to Control Panel" for the panel, or "Lost your password?" on your website\'s /wp-admin page for WordPress.');
    }

    public function changeAccountUsername(Server_Account $account, string $newUsername): never
    {
        throw $this->error('The user name of this hosting account cannot be changed, so nothing was changed. It is how the billing system knows which website belongs to the order.');
    }

    public function changeAccountDomain(Server_Account $account, string $newDomain): never
    {
        throw $this->error('The domain of this website cannot be changed here, so nothing was changed. Contact support.');
    }

    public function changeAccountIp(Server_Account $account, string $newIp): never
    {
        throw $this->error('Sifruno does not give a website its own IP address, so nothing was changed.');
    }

    /**
     * Without an account, the panel's address. With one (the client area's
     * "Login to Control Panel"), a one-time link, good for a minute, that
     * signs the client in to a customer login of this website alone; the
     * panel's setup page until the client has set that login up.
     */
    public function getLoginUrl(?Server_Account $account = null): string
    {
        if ($account === null) {
            [$host, $port] = $this->address();

            return $host === '' ? '' : 'https://' . $host . ':' . $port . '/';
        }
        // The client reads these words, so the reason goes to the log.
        try {
            return $this->signInLink($account);
        } catch (Server_Exception $e) {
            $this->getLog()?->err('Sifruno: sign-in refused. ' . $e->getMessage());
            throw $this->error('Could not open the panel. This order cannot open it right now. Contact support.');
        }
    }

    public function getResellerLoginUrl(?Server_Account $account = null): string
    {
        return $this->getLoginUrl();
    }

    private function signInLink(Server_Account $account): string
    {
        $domain = $this->domain($account);
        $what = 'Could not open the panel for ' . $domain;
        $site = $this->site($account, $what);
        if (($site['state'] ?? '') !== 'active') {
            throw $this->error($what . '. The website is not active on the panel.');
        }
        // One login per order: FOSSBilling gives a manager no client ID, and
        // a login shared by email address could hand a website to whoever
        // has that address next.
        $body = ['username' => 'fb-' . substr((string) $account->getUsername(), 3)];
        $client = $account->getClient();
        $name = trim((string) ($client?->getCompany() ?: $client?->getFullName()));
        $email = trim((string) $client?->getEmail());
        if ($name !== '' && preg_match('/^[^\p{Cc}]{1,100}$/u', $name) === 1) {
            $body['name'] = $name;
        }
        if ($email !== '' && strlen($email) <= 254 && filter_var($email, FILTER_VALIDATE_EMAIL) !== false) {
            $body['email'] = $email;
        }
        $scope = $what . '. The server\'s API token may not sign clients in to the panel. In the panel, open Security > API tokens, create a token with the access "Websites and client sign-in", and put it in the server\'s API token field.';
        $path = '/api/v1/websites/sites/' . $site['account_id'];
        $res = $this->call($what, 'POST', $path . '/customer-login', $body, self::READ_TIMEOUT);
        if ($res['status'] === 200) {
            $res = $this->call($what, 'POST', $path . '/sign-in-link', [], self::READ_TIMEOUT);
        }
        if ($res['status'] === 403 && ($res['data']['error'] ?? '') === 'token_scope') {
            throw $this->error($scope);
        }
        $link = $res['data']['url'] ?? null;
        if ($res['status'] !== 201 || !is_string($link) || preg_match('~^https://[^\s#]+/(sign-in|setup)#[A-Za-z0-9_-]{43}$~D', $link) !== 1) {
            throw $this->fail($what, $res);
        }

        return $link;
    }

    private function setState(Server_Account $account, string $state, string $verb): bool
    {
        $what = $verb . ' the website for ' . $this->domain($account);
        $this->retry($account, $what, 'state', ['state' => $state]);

        return true;
    }

    /**
     * Sends one change with the revision the panel last showed. When someone
     * else changed the website in between, the panel answers 409 and nothing
     * changed; the website is read again, three tries in all.
     */
    private function retry(Server_Account $account, string $what, string $action, array $body): void
    {
        for ($try = 1; ; $try++) {
            $site = $this->site($account, $what);
            $res = $this->change($what, '/api/v1/websites/sites/' . $site['account_id'] . '/' . $action, $body + ['expected_revision' => $site['revision']]);
            if ($res['status'] === 200) {
                return;
            }
            if ($res['status'] !== 409 || $try === 3) {
                throw $this->fail($what, $res);
            }
        }
    }

    private function change(string $what, string $path, array $body): array
    {
        $res = $this->call($what, 'POST', $path, $body, self::CHANGE_TIMEOUT);
        $this->getLog()?->info('Sifruno: POST ' . $path . ' answered HTTP ' . $res['status'] . '.');

        return $res;
    }

    /**
     * The website this order's record names, or why there is none.
     */
    private function site(Server_Account $account, string $what): array
    {
        $domain = $this->domain($account);
        $record = $this->record($account, $domain, $what);
        if ($record['state'] === 'cancelled') {
            throw $this->error($what . '. The website of this order was deleted when the order was cancelled, so nothing changed. Activate the order again to make a new one.');
        }
        $found = $this->find($account, $record, $what);
        if ($found['site'] !== null) {
            return $found['site'];
        }
        if ($found['gone'] === 'failed') {
            throw $this->error($what . '. ' . $this->jobFailure($found['job']) . ' Nothing was made: cancel the order, then activate it again.');
        }
        throw $this->error($what . '. The website was deleted in the panel, so nothing changed. Cancel the order in FOSSBilling.');
    }

    /**
     * The order's record. It must be the record of this user name and agree
     * with the order's domain.
     */
    private function record(Server_Account $account, string $domain, string $what): array
    {
        $key = (string) $account->getUsername();
        $record = preg_match(self::USERNAME, $key) === 1 ? $this->readRecord($key, $what) : null;
        if ($record === null) {
            throw $this->error($what . '. FOSSBilling\'s data/sifruno folder has no record for the user name of this order, so the manager cannot tell which website on the panel is its own. It does not guess by domain, and nothing changed. Manage the website in the panel; to remove the order, delete it in FOSSBilling with "force delete". The README says how to restore a lost record.');
        }
        if ($record['domain'] !== $domain) {
            throw $this->error($what . '. The order\'s domain is ' . $domain . ', but this user name\'s website was made for ' . $record['domain'] . '. The domain or user name was changed in FOSSBilling only, so nothing changed on the panel. Set them back as they were, or manage the website in the panel.');
        }
        if ($record['state'] === 'issued') {
            throw $this->error($what . '. This server manager made no website for this order (it was imported, or its creation never started), so nothing changed. Manage it in the panel.');
        }
        if ($record['state'] === 'creating') {
            throw $this->error($what . '. A website was asked for and the answer never came, so it is not known whether the panel built it. Nothing changed. Look for ' . $domain . ' under Websites in the panel; the README says how to repair the record.');
        }

        return $record;
    }

    /**
     * The website a "made" record names. Without one, gone says why:
     * "failed" (its creation failed and left nothing) or "removed" (it was
     * deleted in the panel, which the job records). Anything else is refused,
     * such as a panel that no longer knows the website or the job.
     *
     * @return array{site: ?array, gone: ?string, job: ?array}
     */
    private function find(Server_Account $account, array $record, string $what): array
    {
        $id = $record['account_id'];
        if ($id !== null) {
            $site = $this->read($what, $id, $record['domain']);
            if ($site !== null) {
                return ['site' => $site, 'gone' => null, 'job' => null];
            }
        }
        $res = $this->call($what, 'GET', '/api/v1/websites/jobs/' . $record['job_id'], null, self::READ_TIMEOUT);
        $job = $res['data']['job'] ?? null;
        if ($res['status'] === 404 || ($res['status'] === 200 && is_array($job) && ($job['domain'] ?? null) !== $record['domain'])) {
            throw $this->error($what . '. The panel does not know the website this order made (account ' . ($id ?? 'not yet known') . ', job ' . $record['job_id'] . '), so the manager cannot tell what became of it, and nothing changed. Check that the server\'s Hostname is the panel that made it and look under Websites there. If it was deleted, delete the order in FOSSBilling with "force delete".');
        }
        if ($res['status'] !== 200 || !is_array($job)) {
            throw $this->fail($what, $res);
        }
        $state = $job['state'] ?? '';
        if ($state === 'running') {
            throw $this->error($what . '. The website is still being created on the panel (' . $this->currentStep($job) . '). Wait until it is finished, then try again; creating a website can take up to 15 minutes.');
        }
        if ($state === 'failed') {
            return ['site' => null, 'gone' => 'failed', 'job' => $job];
        }
        $made = $job['result']['account_id'] ?? null;
        if ($state !== 'succeeded' || !$this->validId($made) || ($id !== null && $made !== $id)) {
            throw $this->error($what . '. The panel\'s creation job does not match this order\'s record, so nothing changed. Manage the website in the panel. Technical details: job ' . $record['job_id'] . '.');
        }
        if (($job['removed_at'] ?? '') !== '') {
            return ['site' => null, 'gone' => 'removed', 'job' => $job];
        }
        if ($id === null) {
            $this->save((string) $account->getUsername(), ['account_id' => $made] + $record, $what . '. data/sifruno is not writable, so nothing changed. Make it writable, then try again.');
            $site = $this->read($what, $made, $record['domain']);
            if ($site !== null) {
                return ['site' => $site, 'gone' => null, 'job' => null];
            }
        }
        throw $this->error($what . '. The panel does not show the website this order made (account ' . $made . '), so nothing changed. Check Websites in the panel. If it was deleted there, delete the order in FOSSBilling with "force delete".');
    }

    /**
     * The website with this account ID, or null when the panel has none. One
     * with another domain is refused.
     */
    private function read(string $what, string $id, string $domain): ?array
    {
        $res = $this->call($what, 'GET', '/api/v1/websites/sites/' . $id, null, self::READ_TIMEOUT);
        if ($res['status'] === 404) {
            return null;
        }
        $site = $res['data'];
        if ($res['status'] !== 200 || !is_array($site) || ($site['account_id'] ?? null) !== $id || !is_string($site['domain'] ?? null)
            || !is_string($site['state'] ?? null) || !is_int($site['revision'] ?? null)) {
            throw $this->fail($what, $res);
        }
        if ($site['domain'] !== $domain) {
            throw $this->error($what . '. The website this order made now has the domain ' . $this->text($site['domain']) . ', not ' . $domain . ', so nothing changed. Manage it in the panel.');
        }

        return $site;
    }

    private function sites(string $what): array
    {
        $res = $this->call($what, 'GET', '/api/v1/websites/sites', null, self::READ_TIMEOUT);
        if ($res['status'] !== 200 || !is_array($res['data']['sites'] ?? null)) {
            throw $this->fail($what, $res);
        }

        return $res['data']['sites'];
    }

    /**
     * The order's domain as the panel wants it.
     */
    private function domain(Server_Account $account): string
    {
        $domain = strtolower(trim((string) $account->getDomain()));
        if (strlen($domain) > 253 || filter_var($domain, FILTER_VALIDATE_IP) !== false
            || preg_match('/^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/D', $domain) !== 1) {
            throw $this->error('This order has no domain, or it is not a plain domain name such as example.com (international names go in their xn-- form), so nothing was sent to the panel.');
        }

        return $domain;
    }

    /**
     * The hosting plan's PHP version ("php_version"), or null when it has none.
     */
    private function phpVersion(Server_Package $package, string $what): ?string
    {
        $php = trim((string) $package->getCustomValue('php_version'));
        if ($php === '') {
            return null;
        }
        if (!in_array($php, self::PHP_VERSIONS, true)) {
            throw $this->error($what . '. The hosting plan\'s php_version is not 8.1, 8.2, 8.3 or 8.4, so nothing was sent to the panel. Correct it on the hosting plan.');
        }

        return $php;
    }

    /**
     * The hosting plan's panel plan ("sifruno_plan"), or else its disk quota
     * in MB as quota_mib. Nothing when the quota is blank or "unlimited":
     * the panel then gives a new website its default and leaves a disk alone.
     *
     * @return array{plan?: string, quota_mib?: int}
     */
    private function limits(Server_Package $package, string $what): array
    {
        $plan = trim((string) $package->getCustomValue('sifruno_plan'));
        if ($plan !== '') {
            if (strlen($plan) > 64 || preg_match('/[\x00-\x1f\x7f]/', $plan) === 1) {
                throw $this->error($what . '. The hosting plan\'s sifruno_plan is not a plan\'s name, so nothing was sent to the panel. Enter a name as the panel shows it under Customers, Plans.');
            }

            return ['plan' => $plan];
        }
        $quota = trim((string) $package->getQuota());
        if ($quota === '' || strtolower($quota) === 'unlimited') {
            return [];
        }
        if (preg_match('/^[1-9][0-9]{3,6}$/D', $quota) !== 1 || (int) $quota < 1024 || (int) $quota > 1048576) {
            throw $this->error($what . '. The hosting plan\'s disk quota is not a whole number from 1024 to 1048576 MB, so nothing was sent to the panel. Correct it on the hosting plan, leave it empty, or set sifruno_plan.');
        }

        return ['quota_mib' => (int) $quota];
    }

    /**
     * Whether the plan a website shows is the hosting plan's: by ID, name or
     * a former name, whatever the case, as the panel finds a plan.
     */
    private function isOnPlan(array $now, string $plan): bool
    {
        if (($now['id'] ?? null) === $plan) {
            return true;
        }
        $former = is_array($now['former_names'] ?? null) ? $now['former_names'] : [];
        foreach ([$now['name'] ?? '', ...$former] as $name) {
            if (is_string($name) && preg_match('/^' . preg_quote($name, '/') . '$/Diu', $plan) === 1) {
                return true;
            }
        }

        return false;
    }

    private function adminUser(string $domain): string
    {
        $label = substr((string) preg_replace('/[^a-z0-9]/', '', explode('.', $domain)[0]), 0, 20);

        return $label !== '' ? $label : 'wpadmin';
    }

    private function validId(mixed $id): bool
    {
        return is_string($id) && preg_match(self::ID, $id) === 1;
    }

    /**
     * Follows a job until it ends or the time is up. A failed read ends the
     * wait: the job was accepted and runs on.
     */
    private function follow(string $what, array $job): array
    {
        $until = microtime(true) + self::CREATE_WAIT;
        while (($job['state'] ?? '') === 'running' && microtime(true) < $until) {
            sleep(self::POLL_EVERY);
            try {
                $res = $this->call($what, 'GET', '/api/v1/websites/jobs/' . $job['id'], null, self::READ_TIMEOUT);
            } catch (Server_Exception) {
                break;
            }
            if ($res['status'] !== 200 || !is_array($res['data']['job'] ?? null) || ($res['data']['job']['id'] ?? '') !== $job['id']) {
                break;
            }
            $job = $res['data']['job'];
        }

        return $job;
    }

    private function jobFailure(array $job): string
    {
        $error = is_array($job['error'] ?? null) ? $job['error'] : [];
        $parts = array_filter([$this->text($error['what'] ?? ''), $this->text($error['why'] ?? ''), $this->text($error['next'] ?? '')], static fn (string $s): bool => $s !== '');
        $technical = 'job ' . $this->text($job['id'] ?? '');
        foreach (['step' => ', step ', 'technical' => '; '] as $field => $before) {
            $value = $this->text($error[$field] ?? '');
            if ($value !== '') {
                $technical .= $before . $value;
            }
        }

        return 'Creating the website failed on the panel.' . ($parts === [] ? '' : ' ' . implode(' ', $parts)) . ' Technical details: ' . $technical . '.';
    }

    private function currentStep(array $job): string
    {
        foreach (is_array($job['steps'] ?? null) ? $job['steps'] : [] as $step) {
            if (is_array($step) && ($step['state'] ?? '') === 'running' && $this->text($step['title'] ?? '') !== '') {
                return 'now: ' . $this->text($step['title']);
            }
        }

        return 'starting';
    }

    /**
     * Server text made safe to show: one line, no control characters, at
     * most 600 characters.
     */
    private function text(mixed $value): string
    {
        if (!is_string($value)) {
            return '';
        }
        // preg_replace with /u returns null for text that is not UTF-8.
        $value = trim((string) preg_replace('/[\x00-\x1f\x7f]+/u', ' ', $value));

        return preg_match('/^.{600}(?=.)/su', $value, $cut) === 1 ? $cut[0] . '...' : $value;
    }

    /**
     * An error for FOSSBilling, without the token.
     */
    private function error(string $message, int $code = 0): Server_Exception
    {
        $token = trim((string) $this->_config['accesshash']);
        if ($token !== '') {
            $message = str_replace($token, '********', $message);
        }

        return new Server_Exception($message, null, $code);
    }

    /**
     * Explains an answer the manager did not expect, from the panel's problem
     * JSON.
     *
     * @param array{status: int, data: ?array} $res
     */
    private function fail(string $what, array $res): Server_Exception
    {
        $status = $res['status'];
        $data = $res['data'] ?? [];
        $detail = $this->text($data['detail'] ?? '');
        $code = $this->text($data['error'] ?? '');
        $first = is_array($data['errors'][0] ?? null) ? $this->text($data['errors'][0]['message'] ?? '') : '';
        $why = match (true) {
            $status === 401 => 'The panel refused the API token: it is wrong, expired or revoked. Create a new token in the panel under Security > API tokens and put it in the server\'s API token field.',
            $status === 421 => 'The panel does not answer for this host name. Put a name the panel serves (its --panel-host) in the server\'s Hostname field.',
            $status === 429 => 'The panel is refusing API tokens for a while because too many wrong ones were sent. Wait a minute, check the token, then try again.',
            $detail !== '' => $detail,
            $res['data'] === null => 'The panel answered with something that is not the Sifruno API. Check that the server\'s Hostname and port point at the Sifruno panel.',
            $status >= 200 && $status < 300 => 'The panel answered in a form this server manager does not expect. Check that the panel and the manager are both up to date.',
            default => 'The panel refused the request without saying why.',
        };
        $technical = 'HTTP ' . $status . ($code !== '' ? ' ' . $code : '') . ($first !== '' ? '; ' . $first : '');

        return $this->error($what . '. ' . $why . ' Technical details: ' . $technical . '.');
    }

    /** @return array{0: string, 1: int} the host, bracketed if IPv6, or '' */
    private function address(): array
    {
        $host = strtolower(trim((string) ($this->_config['host'] ?? '')));
        if ($host === '') {
            $host = strtolower(trim((string) ($this->_config['ip'] ?? '')));
        }
        if (filter_var($host, FILTER_VALIDATE_IP, FILTER_FLAG_IPV6) !== false) {
            $host = '[' . $host . ']';
        } elseif (preg_match('/^(?=.{1,253}$)[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*$/D', $host) !== 1) {
            $host = '';
        }

        return [$host, FOSSBilling\Tools::normalizePort($this->_config['port'] ?? null, self::DEFAULT_PORT)];
    }

    /**
     * The server's settings, checked. Nothing is sent when they are wrong.
     *
     * @return array{base: string, host: string, token: string, ca: ?string}
     */
    private function connection(string $what): array
    {
        $token = trim((string) ($this->_config['accesshash'] ?? ''));
        if (preg_match('/^sfr_[A-Za-z0-9_-]{43}$/D', $token) !== 1) {
            throw $this->error($what . '. The server\'s API token field does not hold a Sifruno API token, so nothing was sent to the panel. Create one in the panel under Security > API tokens and put it there.');
        }
        [$host, $port] = $this->address();
        if ($host === '') {
            throw $this->error($what . '. The server\'s Hostname is empty or is not a host name, so nothing was sent to the panel. Put the name from the panel\'s https address there.');
        }
        $ca = trim((string) ($this->_config['username'] ?? ''));
        if ($ca === 'none') {
            $ca = '';
        }
        if ($ca !== '' && (!str_starts_with($ca, '/') || !is_file($ca) || !is_readable($ca))) {
            throw $this->error($what . '. The server\'s Panel certificate file is not the full path of a file this PHP can read, so nothing was sent to the panel. Enter none for a certificate from a public authority, or the path of the panel\'s certificate on this server.');
        }

        return ['base' => 'https://' . $host . ':' . $port, 'host' => $host, 'token' => $token, 'ca' => $ca === '' ? null : $ca];
    }

    /**
     * Sends one request with FOSSBilling's HTTP client. Returns the status
     * and the decoded JSON body (null when it is not a JSON object or list).
     * A request that got no answer throws, with the code NOT_SENT when it
     * never reached the panel.
     *
     * @return array{status: int, data: ?array}
     */
    private function call(string $what, string $method, string $path, ?array $body, int $timeout): array
    {
        $server = $this->connection($what);
        $options = [
            'headers' => ['Authorization' => 'Bearer ' . $server['token'], 'Accept' => 'application/json'],
            'verify_peer' => true,
            'verify_host' => true,
            'max_redirects' => 0,
            'timeout' => $timeout,
            'max_duration' => $timeout,
            'max_connect_duration' => self::CONNECT_TIMEOUT,
            'on_progress' => static function (int $now): void {
                if ($now > self::MAX_RESPONSE) {
                    throw new RuntimeException('the answer is larger than 8 MiB');
                }
            },
        ];
        if ($server['ca'] !== null) {
            $options['cafile'] = $server['ca'];
        }
        if ($body !== null) {
            // An empty body is an object for the panel, not json_encode's [].
            $options['body'] = $body === [] ? '{}' : json_encode($body, JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR);
            $options['headers']['Content-Type'] = 'application/json';
        }
        try {
            $response = $this->getHttpClient()->request($method, $server['base'] . $path, $options);
            $status = $response->getStatusCode();
            $raw = $response->getContent(false);
        } catch (Exception $e) {
            throw $this->unanswered($what, $server['host'], $method !== 'GET', $timeout, $e->getMessage());
        }
        $data = json_decode($raw, true);

        return ['status' => $status, 'data' => is_array($data) ? $data : null];
    }

    private function unanswered(string $what, string $host, bool $change, int $timeout, string $error): Server_Exception
    {
        $technical = ' Technical details: ' . $this->text($error) . '.';
        $notSent = match (true) {
            preg_match('/certificate|SSL peer|subjectAltName/i', $error) === 1 => 'The panel\'s HTTPS certificate could not be verified, so nothing was sent. If the panel uses its own self-signed certificate, copy panel-cert.pem from the tls folder of the panel\'s state directory to this server and put its full path in the server\'s Panel certificate file. The Hostname must be a name the certificate is for.',
            preg_match('/SSL connect|SSL routines|TLS connect|wrong version number/i', $error) === 1 => 'HTTPS could not be set up with ' . $host . ', so nothing was sent. Check that the port is the panel\'s HTTPS port (8443 unless it was changed) and that the panel runs with --https-listen.',
            preg_match('/resolve host|name or service not known|getaddrinfo/i', $error) === 1 => 'The host name ' . $host . ' could not be found, so nothing was sent. Check the server\'s Hostname.',
            preg_match('/failed to connect|couldn\'t connect|connection refused|connection timed out|no route to host/i', $error) === 1 => 'Nothing answered at ' . $host . ', so nothing was sent. Check that the panel runs with --https-listen, that the port is right, and that the panel\'s firewall lets this server in.',
            default => null,
        };
        if ($notSent !== null) {
            return $this->error($what . '. ' . $notSent . $technical, self::NOT_SENT);
        }

        return $this->error($what . '. The panel did not answer within ' . $timeout . ' seconds, or the connection broke.' . ($change ? ' The change may still finish on the panel, so check the website there before trying again.' : ' Try again in a few minutes.') . $technical);
    }

    /**
     * The records' folder, made if needed. Only the user PHP runs as, and its
     * group, can read it.
     */
    private function records(string $what): string
    {
        $dir = PATH_DATA . '/sifruno';
        if (!is_dir($dir) && !@mkdir($dir, 0750) && !is_dir($dir)) {
            throw $this->error($what . '. The folder data/sifruno of FOSSBilling could not be made, so the manager could not remember which website is whose. Make data/ writable for the user FOSSBilling\'s PHP and cron run as.');
        }
        if (!is_readable($dir) || !is_writable($dir)) {
            throw $this->error($what . '. FOSSBilling\'s data/sifruno folder is not readable and writable for this user. Run FOSSBilling\'s cron as the same user as its web server.');
        }

        return $dir;
    }

    private function locked(Closure $work): mixed
    {
        $dir = $this->records('The order could not be recorded');
        $lock = @fopen($dir . '/lock', 'c');
        if ($lock === false || !flock($lock, LOCK_EX)) {
            throw $this->error('The manager could not lock FOSSBilling\'s data/sifruno folder, so nothing was done. Check its permissions.');
        }
        try {
            return $work();
        } finally {
            fclose($lock);
        }
    }

    /**
     * The record of a user name, or null when there is none. One that cannot
     * be read or is not whole is refused rather than treated as none.
     */
    private function readRecord(string $key, string $what): ?array
    {
        $file = $this->records($what) . '/' . $key . '.json';
        if (!is_file($file)) {
            return null;
        }
        $record = json_decode((string) @file_get_contents($file), true);
        $valid = is_array($record)
            && in_array($record['state'] ?? null, ['issued', 'creating', 'made', 'cancelled'], true)
            && is_string($record['domain'] ?? null)
            && array_key_exists('job_id', $record) && array_key_exists('account_id', $record)
            && ($record['job_id'] === null || $this->validId($record['job_id']))
            && ($record['account_id'] === null || $this->validId($record['account_id']))
            && ($record['state'] !== 'made' || $record['job_id'] !== null);
        if (!$valid) {
            throw $this->error($what . '. The record data/sifruno/' . $key . '.json cannot be read or is damaged, so nothing changed. Repair it as the README says, or manage the website in the panel.');
        }

        return $record;
    }

    private function writeRecord(string $key, array $record): void
    {
        $dir = $this->records('The order could not be recorded');
        $record['updated_at'] = date('c');
        $temp = $dir . '/.' . $key . '.' . bin2hex(random_bytes(6));
        if (@file_put_contents($temp, json_encode($record, JSON_PRETTY_PRINT | JSON_THROW_ON_ERROR) . "\n") === false
            || !@chmod($temp, 0640) || !@rename($temp, $dir . '/' . $key . '.json')) {
            @unlink($temp);
            throw $this->error('The order could not be recorded in FOSSBilling\'s data/sifruno folder. Check its permissions and the disk.');
        }
    }

    private function save(string $key, array $record, string $whenNot): void
    {
        try {
            $this->locked(function () use ($key, $record): void {
                $this->writeRecord($key, $record);
            });
        } catch (Server_Exception) {
            throw $this->error($whenNot);
        }
    }

    /**
     * Puts a record back after a creation that made nothing.
     */
    private function restore(string $key, array $record): void
    {
        $this->save($key, $record, 'The panel made nothing, but data/sifruno could not be written. Check its permissions.');
    }
}
