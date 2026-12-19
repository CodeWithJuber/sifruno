<?php
/**
 * Stand-ins for the two WHMCS database classes UsageUpdate uses: the service
 * model's query (where, whereIn, get) and Capsule's tblhosting update (table,
 * where, update). They read and record through SifrunoTestWHMCS. Loaded by
 * stubs.php; the classes live in WHMCS's namespaces, which stubs.php's global
 * code cannot open.
 */

declare(strict_types=1);

namespace WHMCS\Service {
    /** WHMCS\Service\Service: the services matching where and whereIn. */
    final class Service
    {
        /** @param array<string, list<mixed>> $filters */
        private function __construct(private array $filters)
        {
        }

        public static function where(string $column, mixed $value): self
        {
            return new self([$column => [$value]]);
        }

        public function whereIn(string $column, array $values): self
        {
            return new self($this->filters + [$column => array_values($values)]);
        }

        /** @return list<\SifrunoTestService> */
        public function get(): array
        {
            return array_values(array_filter(\SifrunoTestWHMCS::$services, function (\SifrunoTestService $service): bool {
                foreach ($this->filters as $column => $values) {
                    if (!in_array($service->{$column}, $values, true)) {
                        return false;
                    }
                }
                return true;
            }));
        }
    }
}

namespace WHMCS\Database {
    /** WHMCS\Database\Capsule: an update of one tblhosting row by ID. */
    final class Capsule
    {
        private int $id = 0;

        private function __construct(private string $table)
        {
        }

        public static function table(string $table): self
        {
            return new self($table);
        }

        public function where(string $column, mixed $value): self
        {
            if ($this->table !== 'tblhosting' || $column !== 'id' || !is_int($value)) {
                throw new \LogicException('the stand-in updates tblhosting by integer id only');
            }
            $this->id = $value;
            return $this;
        }

        public function update(array $values): int
        {
            if (in_array($this->id, \SifrunoTestWHMCS::$hostingFails, true)) {
                throw new \RuntimeException('SQLSTATE[HY000]: the stand-in refused the update');
            }
            \SifrunoTestWHMCS::$hosting[$this->id] = $values;
            return 1;
        }
    }
}
