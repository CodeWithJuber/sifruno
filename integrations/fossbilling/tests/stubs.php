<?php
/**
 * Stand-ins for the FOSSBilling classes the server manager uses, so it runs
 * without FOSSBilling: Server_Manager and its HTTP client, the account,
 * client and package objects, Server_Exception and the log. They keep the
 * method names and what each gives back. run.php uses FOSSBilling's own
 * classes instead when FOSSBILLING_DIR names an unpacked release.
 */

declare(strict_types=1);

namespace FOSSBilling {
    final class Tools
    {
        public static function normalizePort(mixed $value, ?int $default = null): ?int
        {
            $port = is_int($value) || is_string($value) ? filter_var(trim((string) $value), FILTER_VALIDATE_INT, ['options' => ['min_range' => 1, 'max_range' => 65535]]) : false;

            return $port === false ? $default : $port;
        }
    }
}

namespace {
    class Server_Exception extends \Exception
    {
        public function __construct(string $message, ?array $variables = null, int $code = 0)
        {
            parent::__construct($variables === null ? $message : strtr($message, $variables), $code);
        }
    }

    class Box_Log
    {
        private array $writers = [];

        public function addWriter(object $writer): static
        {
            $this->writers[] = $writer;

            return $this;
        }

        public function __call(string $priority, array $arguments): void
        {
            foreach ($this->writers as $writer) {
                $writer->write(['message' => $arguments[0], 'priorityName' => strtoupper($priority)], 'application');
            }
        }
    }

    /** Get and set methods over one array, as FOSSBilling's value objects. */
    class SifrunoTestObject
    {
        protected array $values = [];

        public function __call(string $name, array $arguments): mixed
        {
            $field = substr($name, 3);
            if (str_starts_with($name, 'set')) {
                $this->values[$field] = $arguments[0];

                return $this;
            }

            return $this->values[$field] ?? null;
        }
    }

    final class Server_Account extends SifrunoTestObject
    {
    }
    final class Server_Client extends SifrunoTestObject
    {
    }
    final class Server_Package extends SifrunoTestObject
    {
        public function setCustomValue(string $name, ?string $value): static
        {
            $this->values['custom'][$name] = $value;

            return $this;
        }

        public function getCustomValue(string $name): ?string
        {
            return $this->values['custom'][$name] ?? null;
        }
    }

    abstract class Server_Manager
    {
        protected array $_config;
        private ?Box_Log $_log = null;

        public function __construct(array $options)
        {
            $this->_config = $options + array_fill_keys(['ip', 'host', 'port', 'username', 'password', 'accesshash'], null);
        }

        public function getLog(): ?Box_Log
        {
            return $this->_log;
        }

        public function setLog(Box_Log $log): static
        {
            $this->_log = $log;

            return $this;
        }

        public function generateUsername(string $domain)
        {
            return 'example';
        }

        public function getHttpClient(): object
        {
            return new SifrunoTestHttp();
        }
    }

    /** The one call of FOSSBilling's HTTP client (Symfony's) the manager makes. */
    final class SifrunoTestHttp
    {
        private const OPTIONS = ['headers', 'verify_peer', 'verify_host', 'max_redirects', 'timeout', 'max_duration', 'max_connect_duration', 'on_progress', 'cafile', 'body'];

        public function request(string $method, string $url, array $options): object
        {
            if (array_diff(array_keys($options), self::OPTIONS) !== [] || $options['verify_peer'] !== true || $options['verify_host'] !== true || $options['max_redirects'] !== 0) {
                throw new \RuntimeException('the stand-in client was given options it does not allow');
            }
            $headers = [];
            foreach ($options['headers'] as $name => $value) {
                $headers[] = $name . ': ' . $value;
            }
            $set = [
                CURLOPT_URL => $url, CURLOPT_CUSTOMREQUEST => $method, CURLOPT_HTTPHEADER => $headers, CURLOPT_RETURNTRANSFER => true,
                CURLOPT_FOLLOWLOCATION => false, CURLOPT_SSL_VERIFYPEER => true, CURLOPT_SSL_VERIFYHOST => 2,
                CURLOPT_CONNECTTIMEOUT => $options['max_connect_duration'], CURLOPT_TIMEOUT => $options['max_duration'],
            ];
            if (isset($options['cafile'])) {
                $set[CURLOPT_CAINFO] = $options['cafile'];
            }
            if (isset($options['body'])) {
                $set[CURLOPT_POSTFIELDS] = $options['body'];
            }
            $handle = curl_init();
            curl_setopt_array($handle, $set);
            $body = curl_exec($handle);
            if ($body === false) {
                throw new \RuntimeException(curl_error($handle) . ' for "' . $url . '".');
            }
            $status = (int) curl_getinfo($handle, CURLINFO_RESPONSE_CODE);
            curl_close($handle);

            return new class($status, $body) {
                public function __construct(private int $status, private string $body)
                {
                }

                public function getStatusCode(): int
                {
                    return $this->status;
                }

                public function getContent(bool $throw = true): string
                {
                    return $this->body;
                }
            };
        }
    }
}
