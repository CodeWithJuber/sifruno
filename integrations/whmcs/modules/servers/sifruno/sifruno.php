<?php
/**
 * Sifruno server module for WHMCS.
 *
 * Each WHMCS service is one WordPress website on a Sifruno panel. The module
 * creates it with the panel's New website wizard, and suspends, unsuspends,
 * changes its package (PHP version and disk limit) and terminates it. Once a
 * day it imports every website's disk use and traffic (UsageUpdate). The
 * client area's "Login to Panel" signs the client in to the panel with a
 * one-time link (ServiceSingleSignOn). It
 * calls the panel's own API over HTTPS with an admin API
 * token, using PHP's curl and json extensions only.
 *
 * Server settings in WHMCS (System Settings > Servers):
 *   Hostname     a name the panel serves over HTTPS (its --panel-host)
 *   Password     the API token, sfr_..., from Security > API tokens
 *   Access Hash  empty, or the full path of the panel's certificate file on
 *                this WHMCS server when the panel uses a self-signed one
 *   Port         the panel's HTTPS port; 8443 when not overridden
 *
 * Certificates are always verified. The token and the WordPress password are
 * never put into what logModuleCall receives, and are also on its replace
 * list. So is a sign-in link's secret, the part after the # of its address.
 *
 * Creating a website is a panel job that takes minutes: the account, the web
 * server, the database and the WordPress install. CreateAccount does not wait
 * for it. WHMCS runs CreateAccount inside a payment gateway's callback, an
 * admin's browser request or the cron, and the first two give up long before
 * the job ends; a gateway that times out sends its callback again. So
 * CreateAccount starts the job, saves the login and the job ID, follows the
 * job for at most CREATE_WAIT seconds to catch an early failure, and returns.
 * The later functions find the website by its account ID, or by the domain
 * once the job has finished, and say so plainly while the job still runs or
 * after it failed.
 */

declare(strict_types=1);

if (!defined('WHMCS')) {
    die('This file cannot be accessed directly');
}

/**
 * A message for the WHMCS admin: what happened, why, and what to do next.
 */
final class SifrunoError extends RuntimeException
{
}

/**
 * One panel as a WHMCS server's settings describe it, and the calls the module
 * makes to its API.
 */
final class SifrunoPanel
{
    /** Service custom fields the module keeps its IDs in. */
    public const ACCOUNT_FIELD = 'Sifruno account ID';
    public const JOB_FIELD = 'Sifruno job ID';

    public const PHP_VERSIONS = ['8.1', '8.2', '8.3', '8.4'];

    /** Seconds CreateAccount follows the job, and how often it asks. */
    public const CREATE_WAIT = 15;
    public const POLL_EVERY = 3;

    /** Seconds each kind of request may take. */
    public const READ_TIMEOUT = 30;
    // The panel gives starting a job 60 seconds: it lists the accounts and
    // probes the database first.
    public const START_TIMEOUT = 60;
    // The panel gives a website change 11 minutes; a delete may take 10.
    public const CHANGE_TIMEOUT = 660;

    private const DEFAULT_PORT = 8443;
    private const CONNECT_TIMEOUT = 10;
    private const MAX_RESPONSE = 8 << 20;
    private const LOGGED_RESPONSE = 20000;
    private const MASK = '********';

    /** @var string[] values that must never reach a log or a message */
    private array $secrets;

    private function __construct(
        private string $base,
        private string $host,
        private string $token,
        private ?string $caFile,
        private string $action,
    ) {
        $this->secrets = [$token];
    }

    /**
     * Reads the server's settings. Nothing is sent when they are wrong.
     */
    public static function fromParams(array $params, string $action): self
    {
        $token = trim((string) ($params['serverpassword'] ?? ''));
        if (preg_match('/^sfr_[A-Za-z0-9_-]{43}$/', $token) !== 1) {
            throw new SifrunoError("The server's Password field does not hold a Sifruno API token, so nothing was sent to the panel. Create a token in the panel under Security > API tokens and paste it into the Password field of this server in WHMCS.");
        }
        $host = strtolower(trim((string) ($params['serverhostname'] ?? '')));
        if ($host === '') {
            $host = strtolower(trim((string) ($params['serverip'] ?? '')));
        }
        if (filter_var($host, FILTER_VALIDATE_IP, FILTER_FLAG_IPV6) !== false) {
            $authority = '[' . $host . ']';
        } elseif (filter_var($host, FILTER_VALIDATE_IP, FILTER_FLAG_IPV4) !== false
            || preg_match('/^(?=.{1,253}$)[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*$/', $host) === 1) {
            $authority = $host;
        } else {
            throw new SifrunoError("The server's Hostname is empty or is not a host name, so nothing was sent to the panel. Put the name from the panel's https address in the Hostname field of this server in WHMCS.");
        }
        $port = (int) ($params['serverport'] ?? 0);
        if ($port < 1 || $port > 65535) {
            $port = self::DEFAULT_PORT;
        }
        $ca = trim((string) ($params['serveraccesshash'] ?? ''));
        if ($ca !== '' && (!str_starts_with($ca, '/') || !is_file($ca) || !is_readable($ca))) {
            throw new SifrunoError("The server's Access Hash field is not the full path of a certificate file WHMCS can read, so nothing was sent to the panel. Leave it empty when the panel has a certificate from a public authority, or put the full path of the panel's certificate file on this WHMCS server there.");
        }
        return new self('https://' . $authority . ':' . $port, $host, $token, $ca === '' ? null : $ca, $action);
    }

    /**
     * Adds a value, such as a WordPress password, that must be masked.
     */
    public function secret(string $value): void
    {
        if ($value !== '') {
            $this->secrets[] = $value;
        }
    }

    /**
     * Sends one request. Returns the HTTP status and the decoded JSON body
     * (null when the body is not a JSON object or list). A request that got no
     * answer throws. Each call goes to the module log without the token and
     * with the WordPress password masked.
     *
     * @return array{status: int, data: ?array}
     */
    public function call(string $what, string $method, string $path, ?array $body, int $timeout): array
    {
        $headers = ['Authorization: Bearer ' . $this->token, 'Accept: application/json'];
        $logged = $method . ' ' . $path;
        $json = null;
        if ($body !== null) {
            // An empty body is an object for the panel, not json_encode's [].
            $json = $body === [] ? '{}' : json_encode($body, JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR);
            $headers[] = 'Content-Type: application/json';
            if (array_key_exists('admin_password', $body)) {
                $body['admin_password'] = self::MASK;
            }
            $logged .= "\n" . json_encode($body, JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR);
        }
        $raw = '';
        $tooLarge = false;
        $options = [
            CURLOPT_URL => $this->base . $path,
            CURLOPT_CUSTOMREQUEST => $method,
            CURLOPT_HTTPHEADER => $headers,
            CURLOPT_FOLLOWLOCATION => false,
            CURLOPT_SSL_VERIFYPEER => true,
            CURLOPT_SSL_VERIFYHOST => 2,
            CURLOPT_SSLVERSION => CURL_SSLVERSION_TLSv1_2,
            CURLOPT_CONNECTTIMEOUT => self::CONNECT_TIMEOUT,
            CURLOPT_TIMEOUT => $timeout,
            CURLOPT_WRITEFUNCTION => static function ($handle, string $chunk) use (&$raw, &$tooLarge): int {
                if (strlen($raw) + strlen($chunk) > self::MAX_RESPONSE) {
                    $tooLarge = true;
                    return 0;
                }
                $raw .= $chunk;
                return strlen($chunk);
            },
        ];
        if ($this->caFile !== null) {
            $options[CURLOPT_CAINFO] = $this->caFile;
        }
        if ($json !== null) {
            $options[CURLOPT_POSTFIELDS] = $json;
        }
        $handle = curl_init();
        curl_setopt_array($handle, $options);
        $answered = curl_exec($handle) !== false;
        $status = (int) curl_getinfo($handle, CURLINFO_RESPONSE_CODE);
        $errno = curl_errno($handle);
        $error = curl_error($handle);
        curl_close($handle);
        if (!$answered) {
            $message = $this->scrub($this->transportError($what, $errno, $error, $tooLarge, $method !== 'GET', $timeout));
            $this->log($logged, 'no answer: curl error ' . $errno . ': ' . $error, $message);
            throw new SifrunoError($message);
        }
        $data = json_decode($raw, true);
        $data = is_array($data) ? $data : null;
        // A sign-in link works once for its owner: its secret, what follows
        // the #, is masked in the log like the token.
        if (is_string($data['url'] ?? null) && str_contains($data['url'], '#')) {
            $this->secret(substr($data['url'], strpos($data['url'], '#') + 1));
        }
        $shown = $this->scrub(strlen($raw) > self::LOGGED_RESPONSE ? substr($raw, 0, self::LOGGED_RESPONSE) . "\n(cut at " . self::LOGGED_RESPONSE . ' bytes)' : $raw);
        $this->log($logged, 'HTTP ' . $status . "\n" . $shown, $data === null ? 'not JSON' : 'JSON');
        return ['status' => $status, 'data' => $data];
    }

    /**
     * Explains an answer the module did not expect, from the panel's problem
     * JSON: its detail says why and what to do; its status, code and first
     * error go under "Technical details".
     *
     * @param array{status: int, data: ?array} $res
     */
    public function fail(string $what, array $res): SifrunoError
    {
        $status = $res['status'];
        $data = $res['data'] ?? [];
        $detail = self::text($data['detail'] ?? '');
        $code = self::text($data['error'] ?? '');
        $first = '';
        if (isset($data['errors'][0]) && is_array($data['errors'][0])) {
            $first = self::text($data['errors'][0]['message'] ?? '');
        }
        $why = match (true) {
            $status === 401 => 'The panel refused the API token: it is wrong, expired or revoked. Create a new token in the panel under Security > API tokens and paste it into the Password field of this server in WHMCS.',
            $status === 421 => 'The panel does not answer for the host name ' . $this->host . '. Put a name the panel serves (its --panel-host) in the Hostname field of this server in WHMCS.',
            $status === 429 => 'The panel is refusing API tokens for a while because too many wrong ones were sent. Wait a minute, check the token, then try again.',
            $detail !== '' => $detail,
            $res['data'] === null => 'The panel answered with something that is not the Sifruno API. Check that the Hostname and Port of this server in WHMCS point at the Sifruno panel.',
            $status >= 200 && $status < 300 => 'The panel answered in a form this module does not expect. Check that the panel and this module are both up to date.',
            default => 'The panel refused the request without saying why.',
        };
        $technical = 'HTTP ' . $status . ($code !== '' ? ' ' . $code : '') . ($first !== '' ? '; ' . $first : '');
        return new SifrunoError($this->scrub($what . '. ' . $why . ' Technical details: ' . $technical . '.'));
    }

    /**
     * Writes a module function's final error to the module log.
     */
    public function note(string $message): void
    {
        $this->log('', '', $message);
    }

    /**
     * Masks every secret in a text.
     */
    public function scrub(string $text): string
    {
        foreach ($this->secrets as $secret) {
            $text = str_replace($secret, self::MASK, $text);
        }
        return $text;
    }

    /**
     * Logs an error from outside the panel calls. Only the class and the line
     * are shown: an exception's message can hold values.
     */
    public static function unexpected(string $action, Throwable $e, array $params): string
    {
        $message = 'The Sifruno module stopped on an unexpected error, so it is not known whether the panel made the change. Check the website in the panel before trying again. Technical details: ' . get_class($e) . ' in ' . basename($e->getFile()) . ' line ' . $e->getLine() . '.';
        $secrets = array_values(array_filter([trim((string) ($params['serverpassword'] ?? '')), (string) ($params['password'] ?? '')], static fn (string $s): bool => $s !== ''));
        logModuleCall('sifruno', $action, '', '', $message, $secrets);
        return $message;
    }

    /**
     * Server text made safe to show: no control characters, one line, at
     * most 600 characters.
     */
    public static function text(mixed $value): string
    {
        if (!is_string($value)) {
            return '';
        }
        // preg_replace with /u returns null for text that is not UTF-8.
        $value = trim((string) preg_replace('/[\x00-\x1f\x7f]+/u', ' ', $value));
        if (strlen($value) > 600 && preg_match('/^.{600}/su', $value, $cut) === 1) {
            return $cut[0] . '...';
        }
        return $value;
    }

    private function transportError(string $what, int $errno, string $error, bool $tooLarge, bool $change, int $timeout): string
    {
        $technical = ' Technical details: curl error ' . $errno . ': ' . self::text($error) . '.';
        $unknown = $change ? ' The change may still finish on the panel, so check the website there before trying again.' : '';
        if ($tooLarge) {
            return $what . '. The panel\'s answer was larger than 8 MiB, so the module stopped reading it.' . $unknown . $technical;
        }
        switch ($errno) {
            case 51: // CURLE_PEER_FAILED_VERIFICATION, before curl 7.62
            case 60: // CURLE_PEER_FAILED_VERIFICATION
            case 77: // CURLE_SSL_CACERT_BADFILE
            case 83: // CURLE_SSL_ISSUER_ERROR
                return $what . '. The panel\'s HTTPS certificate could not be verified, so nothing was sent. If the panel uses its own self-signed certificate, copy panel-cert.pem from the tls folder of the panel\'s state directory to this WHMCS server and put its full path in the Access Hash field of this server in WHMCS. The Hostname must be a name the certificate is for.' . $technical;
            case 35: // CURLE_SSL_CONNECT_ERROR
                return $what . '. HTTPS could not be set up with ' . $this->host . ', so nothing was sent. Check that the Port is the panel\'s HTTPS port (8443 unless it was changed) and that the panel runs with --https-listen.' . $technical;
            case 6: // CURLE_COULDNT_RESOLVE_HOST
                return $what . '. The host name ' . $this->host . ' could not be found, so nothing was sent. Check the Hostname of this server in WHMCS.' . $technical;
            case 7: // CURLE_COULDNT_CONNECT
                return $what . '. Nothing answered at ' . $this->host . ', so nothing was sent. Check that the panel runs with --https-listen, that the Port is right, and that the panel\'s firewall lets this WHMCS server in.' . $technical;
            case 28: // CURLE_OPERATION_TIMEDOUT
                return $what . '. The panel did not answer within ' . $timeout . ' seconds.' . ($change ? $unknown : ' Try again in a few minutes.') . $technical;
        }
        return $what . '. The request to the panel failed.' . $unknown . $technical;
    }

    private function log(string $request, string $response, string $processed): void
    {
        logModuleCall('sifruno', $this->action, $request, $response, $processed, $this->secrets);
    }
}

/**
 * The website behind one WHMCS service.
 */
final class SifrunoSite
{
    /**
     * Runs a module function's work: "success", or the message WHMCS shows.
     */
    public static function run(string $action, array $params, callable $work): string
    {
        $panel = null;
        try {
            $panel = SifrunoPanel::fromParams($params, $action);
            $work($panel);
            return 'success';
        } catch (SifrunoError $e) {
            if ($panel === null) {
                logModuleCall('sifruno', $action, '', '', $e->getMessage(), array_values(array_filter([trim((string) ($params['serverpassword'] ?? ''))])));
                return $e->getMessage();
            }
            $message = $panel->scrub($e->getMessage());
            $panel->note($message);
            return $message;
        } catch (Throwable $e) {
            return SifrunoPanel::unexpected($action, $e, $params);
        }
    }

    /**
     * The service's domain as the panel wants it.
     */
    public static function domain(array $params): string
    {
        $domain = strtolower(trim((string) ($params['domain'] ?? '')));
        if (strlen($domain) > 253 || filter_var($domain, FILTER_VALIDATE_IP) !== false
            || preg_match('/^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/', $domain) !== 1) {
            throw new SifrunoError('This service has no domain, or its domain is not a plain domain name such as example.com, so nothing was sent to the panel. Set the domain on the service, then try again.');
        }
        return $domain;
    }

    /**
     * The product's disk limit in MiB, or null when the setting is blank.
     * Blank means the panel's default (1024 MiB) for a new website, and
     * "leave the disk alone" for a package change: a quota an admin raised
     * on the panel by hand must not turn a PHP-only change into a shrink.
     */
    public static function diskTarget(array $params, string $what): ?int
    {
        $setting = $params['configoption2'] ?? '';
        $value = is_string($setting) || is_int($setting) ? trim((string) $setting) : null;
        if ($value === '') {
            return null;
        }
        if ($value === null || preg_match('/^[1-9][0-9]{3,6}$/D', $value) !== 1 || (int) $value < 1024 || (int) $value > 1048576) {
            throw new SifrunoError($what . '. The product\'s Disk limit (MiB) is invalid, so nothing was changed. On the product\'s Module Settings tab, enter a whole number from 1024 to 1048576 or leave it blank.');
        }
        return (int) $value;
    }

    /**
     * The product's plan on the panel (its name or ID), or '' when the
     * setting is blank: the PHP version and disk limit settings then decide,
     * as before plans.
     */
    public static function plan(array $params, string $what): string
    {
        $setting = $params['configoption3'] ?? '';
        $plan = is_string($setting) ? trim(html_entity_decode($setting, ENT_QUOTES | ENT_HTML5, 'UTF-8')) : null;
        if ($plan === null || strlen($plan) > 64 || preg_match('/[\x00-\x1f\x7f]/', $plan) === 1) {
            throw new SifrunoError($what . '. The product\'s Plan setting is not a plan\'s name, so nothing was changed. On the product\'s Module Settings tab, enter the name of a plan as the panel shows it under Customers, Plans, or leave it blank.');
        }
        return $plan;
    }

    /**
     * Whether the plan the panel shows for a website is the product's plan:
     * by its ID, its name or a name it had before, whatever the case, as the
     * panel itself finds a plan. A plan renamed on the panel is then still
     * the plan of a product that has the old name.
     */
    public static function isOnPlan(array $now, string $plan): bool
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

    /** Older panels accept only the original six fields for the default quota. */
    public static function diskLimit(array $params, string $what): array
    {
        $target = self::diskTarget($params, $what);
        if ($target === null || $target === 1024) {
            return [];
        }
        return ['quota_mib' => $target];
    }

    /**
     * The WordPress admin username: the service's username when WordPress
     * accepts it, otherwise the domain's first label.
     */
    public static function adminUser(array $params, string $domain): string
    {
        $user = trim((string) ($params['username'] ?? ''));
        if (preg_match('/^[A-Za-z0-9_.@][A-Za-z0-9_.@-]{0,59}$/', $user) === 1) {
            return $user;
        }
        $label = substr((string) preg_replace('/[^a-z0-9]/', '', explode('.', $domain)[0]), 0, 20);
        return $label !== '' ? $label : 'wpadmin';
    }

    /**
     * A new WordPress admin password: 32 characters from 24 random bytes.
     */
    public static function newPassword(): string
    {
        return rtrim(strtr(base64_encode(random_bytes(24)), '+/', '-_'), '=');
    }

    public static function validId(mixed $id): bool
    {
        return is_string($id) && preg_match('/^[a-f0-9]{32}$/', $id) === 1;
    }

    /**
     * A value the module saved on the service.
     */
    public static function stored(array $params, string $field): string
    {
        $model = $params['model'] ?? null;
        if (is_object($model)) {
            return trim((string) ($model->serviceProperties->get($field) ?? ''));
        }
        return trim((string) ($params['customfields'][$field] ?? ''));
    }

    /**
     * Saves values on the service as its custom fields (Service Properties,
     * WHMCS 7.2 and later). WHMCS creates a field that does not exist yet.
     */
    public static function store(array $params, array $values): void
    {
        $model = $params['model'] ?? null;
        if (!is_object($model)) {
            throw new SifrunoError('WHMCS did not pass the service to the module, so it could not save the website\'s IDs. This module needs WHMCS 7.2 or later.');
        }
        $model->serviceProperties->save($values);
    }

    /**
     * Finds the service's website: by the saved account ID, else (only when
     * $byDomain) by domain. Without a website, the wizard job the service
     * started, if the panel still has it. A change or a repeated create passes
     * $byDomain false: a website found by domain alone may be another
     * service's, and deleting or claiming it would hit the wrong client.
     *
     * @return array{site: ?array, job: ?array}
     */
    public static function locate(SifrunoPanel $panel, array $params, string $domain, string $what, bool $byDomain = true): array
    {
        $id = self::stored($params, SifrunoPanel::ACCOUNT_FIELD);
        if (self::validId($id)) {
            $res = $panel->call($what, 'GET', '/api/v1/websites/sites/' . $id, null, SifrunoPanel::READ_TIMEOUT);
            if ($res['status'] === 200 && self::isSite($res['data'])) {
                return ['site' => $res['data'], 'job' => null];
            }
            if ($res['status'] !== 404) {
                throw $panel->fail($what, $res);
            }
        }
        // The job this service started is what ties a website to it: once the
        // job has finished, its account is this service's and is saved, before
        // any lookup by domain (which finds the website too, as soon as the
        // panel lists it, but never saves it).
        $job = null;
        $jobId = self::stored($params, SifrunoPanel::JOB_FIELD);
        if (self::validId($jobId)) {
            $res = $panel->call($what, 'GET', '/api/v1/websites/jobs/' . $jobId, null, SifrunoPanel::READ_TIMEOUT);
            if ($res['status'] === 200 && is_array($res['data']['job'] ?? null)) {
                $job = $res['data']['job'];
            } elseif ($res['status'] !== 404) {
                throw $panel->fail($what, $res);
            }
        }
        $account = $job['result']['account_id'] ?? null;
        if (($job['state'] ?? '') === 'succeeded' && self::validId($account) && $account !== $id) {
            $res = $panel->call($what, 'GET', '/api/v1/websites/sites/' . $account, null, SifrunoPanel::READ_TIMEOUT);
            if ($res['status'] === 200 && self::isSite($res['data'])) {
                self::store($params, [SifrunoPanel::ACCOUNT_FIELD => $account]);
                return ['site' => $res['data'], 'job' => null];
            }
            if ($res['status'] !== 404) {
                throw $panel->fail($what, $res);
            }
        }
        if ($byDomain) {
            $res = $panel->call($what, 'GET', '/api/v1/websites/sites', null, SifrunoPanel::READ_TIMEOUT);
            if ($res['status'] !== 200 || !is_array($res['data']['sites'] ?? null)) {
                throw $panel->fail($what, $res);
            }
            foreach ($res['data']['sites'] as $site) {
                if (self::isSite($site) && $site['domain'] === $domain) {
                    return ['site' => $site, 'job' => null];
                }
            }
        }
        return ['site' => null, 'job' => $job];
    }

    /**
     * The service's website, or an error that says why there is none.
     */
    public static function find(SifrunoPanel $panel, array $params, string $domain, string $what, bool $byDomain = true): array
    {
        $found = self::locate($panel, $params, $domain, $what, $byDomain);
        if ($found['site'] !== null) {
            return $found['site'];
        }
        $job = $found['job'];
        $state = is_array($job) ? ($job['state'] ?? '') : '';
        if ($state === 'running') {
            throw new SifrunoError($what . '. The website is still being created on the panel (' . self::currentStep($job) . '). Wait until it is finished, then try again; creating a website can take up to 15 minutes.');
        }
        if ($state === 'failed') {
            throw new SifrunoError($what . '. ' . self::jobFailure($job));
        }
        if (!$byDomain) {
            throw new SifrunoError($what . '. This service does not record which website on the panel is its own (its Sifruno account ID field is empty or names no website), so nothing changed. Open the website in the panel, copy the account ID from its page into that field, then try again. If the website was deleted there, set this service\'s status in WHMCS by hand.');
        }
        throw new SifrunoError($what . '. The panel has no website for ' . $domain . ', so nothing changed. Check Websites in the panel. If the website was deleted there, set this service\'s status in WHMCS by hand.');
    }

    /**
     * Sends one change to the website with the revision the panel last showed.
     * When someone else changed the website in between, the panel answers
     * 409 and nothing changed; the module reads the website again and retries,
     * three tries in all.
     *
     * @param callable(array): array{0: string, 1: array} $request the path and body for the website
     */
    public static function change(SifrunoPanel $panel, array $params, string $domain, string $what, callable $request): array
    {
        for ($try = 1; ; $try++) {
            // Only the website this service recorded: never one matched by
            // domain alone.
            $site = self::find($panel, $params, $domain, $what, false);
            [$path, $body] = $request($site);
            $res = $panel->call($what, 'POST', $path, $body, SifrunoPanel::CHANGE_TIMEOUT);
            if ($res['status'] === 200) {
                return $res['data'] ?? [];
            }
            if ($res['status'] !== 409 || $try === 3) {
                throw $panel->fail($what, $res);
            }
        }
    }

    /**
     * Suspends or resumes the website.
     */
    public static function setState(SifrunoPanel $panel, array $params, string $state): void
    {
        $domain = self::domain($params);
        $what = ($state === 'suspended' ? 'Could not suspend' : 'Could not unsuspend') . ' the website for ' . $domain;
        self::change($panel, $params, $domain, $what, static fn (array $site): array => [
            '/api/v1/websites/sites/' . $site['account_id'] . '/state',
            ['state' => $state, 'expected_revision' => $site['revision']],
        ]);
    }

    /**
     * Follows a wizard job until it ends or the time is up. A failed read is
     * logged and ends the wait: the job was accepted and runs on.
     */
    public static function follow(SifrunoPanel $panel, string $what, array $job, int $seconds): array
    {
        $until = microtime(true) + $seconds;
        while (($job['state'] ?? '') === 'running' && microtime(true) < $until) {
            sleep(SifrunoPanel::POLL_EVERY);
            try {
                $res = $panel->call($what, 'GET', '/api/v1/websites/jobs/' . $job['id'], null, SifrunoPanel::READ_TIMEOUT);
            } catch (SifrunoError $e) {
                break;
            }
            if ($res['status'] !== 200 || !is_array($res['data']['job'] ?? null) || ($res['data']['job']['id'] ?? '') !== $job['id']) {
                break;
            }
            $job = $res['data']['job'];
        }
        return $job;
    }

    /**
     * What a failed job says: what, why, what next, then its details.
     */
    public static function jobFailure(array $job): string
    {
        $error = is_array($job['error'] ?? null) ? $job['error'] : [];
        $parts = array_filter([
            SifrunoPanel::text($error['what'] ?? ''),
            SifrunoPanel::text($error['why'] ?? ''),
            SifrunoPanel::text($error['next'] ?? ''),
        ], static fn (string $s): bool => $s !== '');
        $text = 'Creating the website failed on the panel.' . ($parts === [] ? '' : ' ' . implode(' ', $parts));
        $technical = 'job ' . SifrunoPanel::text($job['id'] ?? '');
        $step = SifrunoPanel::text($error['step'] ?? '');
        if ($step !== '') {
            $technical .= ', step ' . $step;
        }
        $detail = SifrunoPanel::text($error['technical'] ?? '');
        if ($detail !== '') {
            $technical .= '; ' . $detail;
        }
        return $text . ' Technical details: ' . $technical . '.';
    }

    /**
     * The step a running job is on, as the panel names it.
     */
    public static function currentStep(array $job): string
    {
        foreach (is_array($job['steps'] ?? null) ? $job['steps'] : [] as $step) {
            if (is_array($step) && ($step['state'] ?? '') === 'running') {
                $title = SifrunoPanel::text($step['title'] ?? '');
                if ($title !== '') {
                    return 'now: ' . $title;
                }
            }
        }
        return 'starting';
    }

    public static function html(string $text): string
    {
        return htmlspecialchars($text, ENT_QUOTES | ENT_SUBSTITUTE, 'UTF-8');
    }

    private static function isSite(mixed $site): bool
    {
        return is_array($site) && self::validId($site['account_id'] ?? null) && is_string($site['domain'] ?? null)
            && is_string($site['state'] ?? null) && is_int($site['revision'] ?? null);
    }
}

/**
 * The daily usage import: the panel's numbers, and the WHMCS services they
 * belong to.
 */
/**
 * The customer login a WHMCS client signs in to the panel with, as the
 * panel's customer-login route takes it (internal/api/website_login.go).
 */
final class SifrunoLogin
{
    public static function username(array $params): string
    {
        return 'whmcs-' . (int) ($params['userid'] ?? 0);
    }

    /**
     * The client's company name, else its first and last name, and its
     * email, each sent only when the panel keeps it as it is: a name of at
     * most 100 characters with no control characters, a plain address of
     * at most 254. Anything else is left out rather than refused, as the
     * panel uses neither to sign anyone in.
     */
    public static function request(array $params): array
    {
        if ((int) ($params['userid'] ?? 0) < 1) {
            throw new SifrunoError('Could not open the panel. This service has no client, so the panel cannot tell whose login it is. Contact support.');
        }
        $client = is_array($params['clientsdetails'] ?? null) ? $params['clientsdetails'] : [];
        $name = trim((string) ($client['companyname'] ?? ''));
        if ($name === '') {
            $name = trim(trim((string) ($client['firstname'] ?? '')) . ' ' . trim((string) ($client['lastname'] ?? '')));
        }
        $email = trim((string) ($client['email'] ?? ''));
        $body = ['username' => self::username($params)];
        if ($name !== '' && preg_match('/^[^\p{Cc}]{1,100}$/u', $name) === 1) {
            $body['name'] = $name;
        }
        if ($email !== '' && strlen($email) <= 254 && filter_var($email, FILTER_VALIDATE_EMAIL) !== false) {
            $body['email'] = $email;
        }
        return $body;
    }
}

final class SifrunoUsage
{
    private const MIB = 1 << 20;

    /**
     * Each listed website's usage as tblhosting holds it, in MB, by account
     * ID. A website the list shows without usage, or with numbers that are
     * not whole numbers of 0 or more, is left out.
     *
     * @return array<string, array{diskusage: int, disklimit: int, bwusage: int}>
     */
    public static function bySite(array $sites): array
    {
        $out = [];
        foreach ($sites as $site) {
            $usage = is_array($site) ? ($site['usage'] ?? null) : null;
            $numbers = is_array($usage) ? [$usage['disk_used_bytes'] ?? null, $usage['disk_limit_bytes'] ?? null, $usage['traffic_bytes'] ?? null] : [];
            if (!SifrunoSite::validId($site['account_id'] ?? null) || count(array_filter($numbers, static fn (mixed $n): bool => is_int($n) && $n >= 0)) !== 3) {
                continue;
            }
            [$used, $limit, $traffic] = array_map(static fn (int $bytes): int => (int) round($bytes / self::MIB), $numbers);
            $out[$site['account_id']] = ['diskusage' => $used, 'disklimit' => $limit, 'bwusage' => $traffic];
        }
        return $out;
    }

    /**
     * The active and suspended services on a server, by service ID, with the
     * account ID each saved, and what could not be settled. A service without
     * an account ID is left out: matching by domain could hand one client's
     * numbers to another. So is a service whose field cannot be read, and
     * every service of an account ID that two or more share: which one owns
     * the website is not for the module to guess.
     *
     * shortcut: one Service Properties read per service; batch it with a
     * join on tblcustomfieldsvalues if a server ever holds thousands.
     *
     * @return array{services: array<int, string>, errors: list<string>}
     */
    public static function services(int $serverId): array
    {
        $byAccount = [];
        $errors = [];
        $services = \WHMCS\Service\Service::where('server', $serverId)->whereIn('domainstatus', ['Active', 'Suspended'])->get();
        foreach ($services as $service) {
            try {
                $account = trim((string) ($service->serviceProperties->get(SifrunoPanel::ACCOUNT_FIELD) ?? ''));
            } catch (Throwable $e) {
                $errors[] = 'service ' . (int) $service->id . ': ' . SifrunoPanel::text($e->getMessage());
                continue;
            }
            if (SifrunoSite::validId($account)) {
                $byAccount[$account][] = (int) $service->id;
            }
        }
        $out = [];
        foreach ($byAccount as $account => $ids) {
            if (count($ids) > 1) {
                $errors[] = 'account ID ' . $account . ' is saved on ' . implode(', ', array_map(static fn (int $id): string => 'service ' . $id, $ids)) . ', so none of them was written';
                continue;
            }
            $out[$ids[0]] = (string) $account;
        }
        return ['services' => $out, 'errors' => $errors];
    }

    /**
     * Writes one service's usage. Returns the database's error, or '' when
     * the row was written.
     */
    public static function save(int $serviceId, array $usage): string
    {
        try {
            \WHMCS\Database\Capsule::table('tblhosting')->where('id', $serviceId)->update($usage + ['lastupdate' => date('Y-m-d H:i:s')]);
            return '';
        } catch (Throwable $e) {
            return 'service ' . $serviceId . ': ' . SifrunoPanel::text($e->getMessage());
        }
    }
}

function sifruno_MetaData(): array
{
    return [
        'DisplayName' => 'Sifruno',
        'APIVersion' => '1.1',
        'RequiresServer' => true,
        // The module always uses HTTPS, so both are the panel's HTTPS port.
        'DefaultSSLPort' => '8443',
        'DefaultNonSSLPort' => '8443',
    ];
}

function sifruno_ConfigOptions(): array
{
    return [
        'PHP version' => [
            'Type' => 'dropdown',
            'Options' => implode(',', SifrunoPanel::PHP_VERSIONS),
            'Default' => '8.3',
            'Description' => 'PHP version for the WordPress website',
        ],
        'Disk limit (MiB)' => [
            'Type' => 'text',
            'Size' => '7',
            'Default' => '',
            'Description' => '1024 to 1048576 MiB for new websites. Leave blank for 1024 MiB.',
        ],
        'Plan' => [
            'Type' => 'text',
            'Size' => '30',
            'Default' => '',
            'Description' => 'A plan\'s name from the panel (Customers, Plans). It sets all limits, and the disk limit above is then not used. Leave blank to use the disk limit above.',
        ],
    ];
}

/**
 * Proves the token works: an authenticated read of the panel's websites.
 */
function sifruno_TestConnection(array $params): array
{
    $result = SifrunoSite::run('TestConnection', $params, static function (SifrunoPanel $panel): void {
        $what = 'The connection test failed';
        $res = $panel->call($what, 'GET', '/api/v1/websites/sites', null, SifrunoPanel::READ_TIMEOUT);
        if ($res['status'] !== 200 || !is_array($res['data']['sites'] ?? null)) {
            throw $panel->fail($what, $res);
        }
    });
    return $result === 'success' ? ['success' => true, 'error' => ''] : ['success' => false, 'error' => $result];
}

/**
 * Starts the panel's New website wizard for the service's domain, saves the
 * WordPress login as the service's username and password and the job ID on
 * the service, and follows the job for CREATE_WAIT seconds.
 */
function sifruno_CreateAccount(array $params): string
{
    return SifrunoSite::run('CreateAccount', $params, static function (SifrunoPanel $panel) use ($params): void {
        $domain = SifrunoSite::domain($params);
        $what = 'Could not create the website for ' . $domain;
        $php = trim((string) ($params['configoption1'] ?? ''));
        if (!in_array($php, SifrunoPanel::PHP_VERSIONS, true)) {
            throw new SifrunoError($what . '. The product\'s PHP version setting is not 8.1, 8.2, 8.3 or 8.4, so nothing was sent to the panel. Choose one on the product\'s Module Settings tab, then try again.');
        }
        $email = trim((string) ($params['clientsdetails']['email'] ?? ''));
        if ($email === '' || strlen($email) > 100 || filter_var($email, FILTER_VALIDATE_EMAIL) === false) {
            throw new SifrunoError($what . '. The client\'s email address is missing or is not a plain address, and WordPress needs one for its admin, so nothing was sent to the panel. Correct it on the client\'s profile, then try again.');
        }
        // A repeated Create (WHMCS retries after a timeout, or an admin runs it
        // again) finds the website or job this service already started, by the
        // IDs it saved, and changes nothing. A website found by domain alone is
        // not taken over: the panel refuses the duplicate domain instead.
        $found = SifrunoSite::locate($panel, $params, $domain, $what, false);
        if ($found['site'] !== null || ($found['job']['state'] ?? '') === 'running') {
            return;
        }
        $plan = SifrunoSite::plan($params, $what);
        // A plan gives the disk limit, and the panel takes one or the other.
        $limits = $plan !== '' ? ['plan' => $plan] : SifrunoSite::diskLimit($params, $what);
        $user = SifrunoSite::adminUser($params, $domain);
        $password = SifrunoSite::newPassword();
        $panel->secret($password);
        $res = $panel->call($what, 'POST', '/api/v1/websites/wordpress', [
            'domain' => $domain,
            'title' => $domain,
            'admin_user' => $user,
            'admin_email' => $email,
            'admin_password' => $password,
            'php_version' => $php,
        ] + $limits, SifrunoPanel::START_TIMEOUT);
        $job = $res['data']['job'] ?? null;
        if ($res['status'] !== 202 || !is_array($job) || !SifrunoSite::validId($job['id'] ?? null)) {
            throw $panel->fail($what, $res);
        }
        // The login first: it exists nowhere else. UpdateClientProduct stores
        // the service password the way WHMCS stores every service password,
        // and the client sees it on the service.
        $saved = localAPI('UpdateClientProduct', [
            'serviceid' => (int) ($params['serviceid'] ?? 0),
            'serviceusername' => $user,
            'servicepassword' => $password,
        ]);
        if (($saved['result'] ?? '') !== 'success') {
            throw new SifrunoError('The website for ' . $domain . ' is being created, but WHMCS did not save its WordPress login on the service, so the client cannot see it. Do not run Create again: the website exists. When it is ready, set a new password for the WordPress user ' . $user . ' in WordPress and put it in this service\'s Password field.');
        }
        SifrunoSite::store($params, [SifrunoPanel::JOB_FIELD => $job['id']]);
        $job = SifrunoSite::follow($panel, $what, $job, SifrunoPanel::CREATE_WAIT);
        if (($job['state'] ?? '') === 'failed') {
            throw new SifrunoError($what . '. ' . SifrunoSite::jobFailure($job));
        }
        if (($job['state'] ?? '') === 'succeeded' && SifrunoSite::validId($job['result']['account_id'] ?? null)) {
            SifrunoSite::store($params, [SifrunoPanel::ACCOUNT_FIELD => $job['result']['account_id']]);
        }
    });
}

function sifruno_SuspendAccount(array $params): string
{
    return SifrunoSite::run('SuspendAccount', $params, static function (SifrunoPanel $panel) use ($params): void {
        SifrunoSite::setState($panel, $params, 'suspended');
    });
}

function sifruno_UnsuspendAccount(array $params): string
{
    return SifrunoSite::run('UnsuspendAccount', $params, static function (SifrunoPanel $panel) use ($params): void {
        SifrunoSite::setState($panel, $params, 'active');
    });
}

/**
 * Applies the (new) product's PHP version and disk limit to the website, as
 * an upgrade or downgrade in WHMCS asks. Only what differs is sent, each
 * change with the revision the panel last showed and the same 409 retry as
 * suspend. A product with a plan puts the website on it instead of using the
 * disk limit. A blank disk limit leaves the disk alone. The panel can only
 * grow a disk quota, never shrink it, so a smaller limit is refused before
 * anything is sent: WHMCS then keeps the old package instead of recording
 * a downgrade the panel never made. The PHP change needs the website live;
 * the panel says so itself when it is suspended.
 */
function sifruno_ChangePackage(array $params): string
{
    return SifrunoSite::run('ChangePackage', $params, static function (SifrunoPanel $panel) use ($params): void {
        $domain = SifrunoSite::domain($params);
        $what = 'Could not change the package of the website for ' . $domain;
        $php = trim((string) ($params['configoption1'] ?? ''));
        if (!in_array($php, SifrunoPanel::PHP_VERSIONS, true)) {
            throw new SifrunoError($what . '. The product\'s PHP version setting is not 8.1, 8.2, 8.3 or 8.4, so nothing was sent to the panel. Choose one on the product\'s Module Settings tab, then try again.');
        }
        $plan = SifrunoSite::plan($params, $what);
        $disk = $plan !== '' ? null : SifrunoSite::diskTarget($params, $what);
        // Only the website this service recorded, as for suspend and delete.
        $site = SifrunoSite::find($panel, $params, $domain, $what, false);
        $quota = is_int($site['quota_mib'] ?? null) ? $site['quota_mib'] : 0;
        if ($disk !== null && $quota > 0 && $disk < $quota) {
            throw new SifrunoError($what . '. The new product\'s disk limit is ' . $disk . ' MiB, but the website\'s disk quota on the panel is ' . $quota . ' MiB and the panel cannot shrink a quota, so nothing was changed. Keep a disk limit of at least ' . $quota . ' MiB on the product, or move the website to a new service by hand.');
        }
        // The plan goes first: a plan the panel does not have, or one too
        // small for what the website uses, then changes nothing at all. A
        // website already on it is sent again only when it still has the
        // plan's old limits; limits an admin changed by hand are kept.
        if ($plan !== '') {
            $now = is_array($site['plan'] ?? null) ? $site['plan'] : [];
            if (!SifrunoSite::isOnPlan($now, $plan) || ($now['standing'] ?? '') === 'earlier') {
                SifrunoSite::change($panel, $params, $domain, $what, static fn (array $site): array => [
                    '/api/v1/websites/sites/' . $site['account_id'] . '/plan',
                    ['plan' => $plan, 'expected_revision' => $site['revision']],
                ]);
            }
        }
        if (($site['php_version'] ?? '') !== $php) {
            SifrunoSite::change($panel, $params, $domain, $what, static fn (array $site): array => [
                '/api/v1/websites/sites/' . $site['account_id'] . '/php',
                ['php_version' => $php, 'expected_revision' => $site['revision']],
            ]);
        }
        // An unreported quota (0) is left to the panel: its disk change
        // refuses a limit that is not greater than the current quota, and
        // that refusal is shown as it stands.
        if ($disk !== null && $disk !== $quota) {
            SifrunoSite::change($panel, $params, $domain, $what, static fn (array $site): array => [
                '/api/v1/websites/sites/' . $site['account_id'] . '/disk',
                ['quota_mib' => $disk, 'expected_revision' => $site['revision']],
            ]);
        }
    });
}

/**
 * Deletes the website, its database and its hosting account. The service's
 * domain is sent as confirm_domain, so the panel refuses when the website the
 * service points at has another domain.
 */
function sifruno_TerminateAccount(array $params): string
{
    return SifrunoSite::run('TerminateAccount', $params, static function (SifrunoPanel $panel) use ($params): void {
        $domain = SifrunoSite::domain($params);
        $what = 'Could not delete the website for ' . $domain;
        SifrunoSite::change($panel, $params, $domain, $what, static fn (array $site): array => [
            '/api/v1/websites/sites/' . $site['account_id'] . '/delete',
            ['confirm_domain' => $domain, 'expected_revision' => $site['revision']],
        ]);
    });
}

/**
 * Opens the panel as the service's customer: asks the panel for a one-time
 * link that signs in the one customer login that has the service's website,
 * and sends the client there. The link works once and for a minute, so it is
 * made on each click and never saved or logged. The panel answers 409 when
 * no customer login, or more than one, has the website; its words are the
 * message, as they say what to do.
 *
 * First the client's own login is made sure of: one per WHMCS client
 * (whmcs-<client ID>), so a client's services share it. The panel makes it
 * on the first click, adds each further website, and changes nothing after
 * that. A service moved to another client in WHMCS moves to that client's
 * login on the new client's first click; until then the old client's login
 * still has the website. Until the client has set the login up, the panel's link is a setup
 * link instead, made on the click like a sign-in link and never shown in
 * WHMCS. Suspend and Terminate need nothing of their own: a service that
 * is not active cannot open the panel, and a deleted website leaves the
 * login.
 */
function sifruno_ServiceSingleSignOn(array $params): array
{
    $url = '';
    $message = SifrunoSite::run('ServiceSingleSignOn', $params, static function (SifrunoPanel $panel) use ($params, &$url): void {
        $what = 'Could not open the panel';
        // A link opens the customer's login with full access: only for an
        // active service, and only the website this service itself owns.
        // WHMCS's documented module parameters carry no status, so it is read
        // from the service itself, as SifrunoUsage reads domainstatus.
        $serviceId = (int) ($params['serviceid'] ?? 0);
        if (count(\WHMCS\Service\Service::where('id', $serviceId)->whereIn('domainstatus', ['Active'])->get()) !== 1) {
            throw new SifrunoError($what . '. This service is not active, so the panel cannot be opened from here. Contact support.');
        }
        $account = SifrunoSite::stored($params, SifrunoPanel::ACCOUNT_FIELD);
        if (!SifrunoSite::validId($account)) {
            throw new SifrunoError($what . '. This service has no website saved yet, so there is nothing to sign in to. If it was created a moment ago, wait for the website to finish building.');
        }
        // Another service with the same account ID could be another client's:
        // the admin reads which in the module log, the client is not told.
        $owned = SifrunoUsage::services((int) ($params['serverid'] ?? 0));
        if (($owned['services'][(int) ($params['serviceid'] ?? 0)] ?? '') !== $account) {
            $panel->note('Sign-in refused: account ID ' . $account . ' is not saved on this service alone (' . (implode('; ', $owned['errors']) ?: 'service ' . (int) ($params['serviceid'] ?? 0) . ' was not found among the active and suspended services of this server') . '). Fix the Sifruno account ID fields, then try again.');
            throw new SifrunoError($what . '. This service cannot open the panel right now. Contact support.');
        }
        // The website must still be this service's domain, as Terminate checks.
        $domain = SifrunoSite::domain($params);
        $res = $panel->call($what, 'GET', '/api/v1/websites/sites/' . $account, null, SifrunoPanel::READ_TIMEOUT);
        if ($res['status'] !== 200) {
            throw $panel->fail($what, $res);
        }
        if (($res['data']['domain'] ?? null) !== $domain) {
            $panel->note('Sign-in refused: the website with account ID ' . $account . ' is ' . SifrunoPanel::text($res['data']['domain'] ?? '') . ', not ' . $domain . '. Check the Sifruno account ID field of this service.');
            throw new SifrunoError($what . '. This service cannot open the panel right now. Contact support.');
        }
        $scope = $what . ". This server's API token may not sign clients in to the panel. In the panel, open Security > API tokens, create a token with the access \"Websites and client sign-in\", and paste it into the Password field of this server in WHMCS.";
        $res = $panel->call($what, 'POST', '/api/v1/websites/sites/' . $account . '/customer-login', SifrunoLogin::request($params), SifrunoPanel::READ_TIMEOUT);
        if ($res['status'] === 403 && ($res['data']['error'] ?? '') === 'token_scope') {
            throw new SifrunoError($scope);
        }
        if ($res['status'] !== 200) {
            // Its words are for the admin (another login, another token):
            // the module log has them, the client is sent to support.
            $panel->note('Sign-in refused: the panel did not give the website ' . $account . ' to the customer login ' . SifrunoLogin::username($params) . ' (HTTP ' . $res['status'] . '): ' . SifrunoPanel::text($res['data']['detail'] ?? ''));
            throw new SifrunoError($what . '. This service cannot open the panel right now. Contact support.');
        }
        $res = $panel->call($what, 'POST', '/api/v1/websites/sites/' . $account . '/sign-in-link', [], SifrunoPanel::READ_TIMEOUT);
        if ($res['status'] === 403 && ($res['data']['error'] ?? '') === 'token_scope') {
            throw new SifrunoError($scope);
        }
        $detail = SifrunoPanel::text($res['data']['detail'] ?? '');
        if (in_array($res['status'], [404, 409], true) && $detail !== '') {
            throw new SifrunoError($detail);
        }
        $link = $res['data']['url'] ?? null;
        if ($res['status'] !== 201 || !is_string($link) || preg_match('~^https://[^\s#]+/(sign-in|setup)#[A-Za-z0-9_-]{43}$~', $link) !== 1) {
            throw $panel->fail($what, $res);
        }
        $url = $link;
    });
    return $message === 'success' ? ['success' => true, 'redirectTo' => $url] : ['success' => false, 'errorMsg' => $message];
}

/**
 * The daily import of disk use and traffic. WHMCS's cron calls it once per
 * server, not per service: one read of the panel's websites list gives every
 * website's numbers, and each active or suspended service on this server
 * gets its own website's, found by the account ID it saved. WHMCS shows them
 * on the service and uses them for overage billing. The bandwidth limit is
 * left alone, as the panel sets none.
 */
function sifruno_UsageUpdate(array $params): string
{
    return SifrunoSite::run('UsageUpdate', $params, static function (SifrunoPanel $panel) use ($params): void {
        $what = 'Could not import disk and traffic usage';
        $serverId = (int) ($params['serverid'] ?? 0);
        if ($serverId < 1) {
            throw new SifrunoError($what . '. WHMCS did not say which server this is, so nothing was read or changed. Check that the server is set up under System Settings > Servers.');
        }
        $res = $panel->call($what, 'GET', '/api/v1/websites/sites', null, SifrunoPanel::READ_TIMEOUT);
        if ($res['status'] !== 200 || !is_array($res['data']['sites'] ?? null)) {
            throw $panel->fail($what, $res);
        }
        $usage = SifrunoUsage::bySite($res['data']['sites']);
        if ($usage === [] && $res['data']['sites'] !== []) {
            throw new SifrunoError($what . '. The panel listed its websites without their usage: its account service did not answer within a few seconds. Nothing was changed in WHMCS; the next daily run tries again.');
        }
        $found = SifrunoUsage::services($serverId);
        $failed = $found['errors'];
        foreach ($found['services'] as $serviceId => $account) {
            $error = isset($usage[$account]) ? SifrunoUsage::save($serviceId, $usage[$account]) : '';
            if ($error !== '') {
                $failed[] = $error;
            }
        }
        if ($failed !== []) {
            throw new SifrunoError($what . '. ' . count($failed) . ' problem(s) stopped the usage of some services from being saved; the others were updated. Fix what the details name (the database, or an account ID saved on the wrong service), then wait for the next daily run. Technical details: ' . implode('; ', $failed) . '.');
        }
    });
}

/**
 * Shows the website's state on the service's page in the admin area.
 */
function sifruno_AdminServicesTabFields(array $params): array
{
    $panel = null;
    try {
        $panel = SifrunoPanel::fromParams($params, 'AdminServicesTabFields');
        $domain = SifrunoSite::domain($params);
        $found = SifrunoSite::locate($panel, $params, $domain, 'Could not read the website for ' . $domain);
        $site = $found['site'];
        if ($site !== null) {
            $state = ['active' => 'Live', 'suspended' => 'Suspended', 'recovery_required' => 'Needs a check on the panel', 'partly_deleted' => 'Partly deleted: delete it again to remove the rest'][$site['state']] ?? SifrunoPanel::text($site['state']);
            $url = SifrunoPanel::text($site['url'] ?? '');
            $fields = ['Sifruno website' => SifrunoSite::html($state . ': ' . $site['domain'])];
            if (preg_match('#^https?://#', $url) === 1) {
                $fields['Website address'] = '<a href="' . SifrunoSite::html($url) . '" target="_blank" rel="noopener noreferrer">' . SifrunoSite::html($url) . '</a>';
            }
            $fields['PHP version'] = SifrunoSite::html(SifrunoPanel::text($site['php_version'] ?? ''));
            if (is_int($site['quota_mib'] ?? null) && $site['quota_mib'] > 0) {
                $fields['Disk quota'] = SifrunoSite::html($site['quota_mib'] . ' MiB');
            }
            $fields['Technical details'] = SifrunoSite::html('account ' . $site['account_id'] . ', revision ' . $site['revision']);
            return $fields;
        }
        $job = $found['job'];
        $state = is_array($job) ? ($job['state'] ?? '') : '';
        if ($state === 'running') {
            return ['Sifruno website' => SifrunoSite::html('Being created (' . SifrunoSite::currentStep($job) . ')')];
        }
        if ($state === 'failed') {
            return ['Sifruno website' => SifrunoSite::html(SifrunoSite::jobFailure($job))];
        }
        return ['Sifruno website' => SifrunoSite::html('The panel has no website for ' . $domain . '.')];
    } catch (SifrunoError $e) {
        return ['Sifruno website' => SifrunoSite::html($panel === null ? $e->getMessage() : $panel->scrub($e->getMessage()))];
    } catch (Throwable $e) {
        return ['Sifruno website' => SifrunoSite::html(SifrunoPanel::unexpected('AdminServicesTabFields', $e, $params))];
    }
}
