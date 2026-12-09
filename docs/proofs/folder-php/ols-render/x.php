<?php
header('Content-Type: application/json');
$names = ['memory_limit','upload_max_filesize','post_max_size','max_execution_time','max_input_vars','date.timezone','display_errors','html_errors','default_socket_timeout','precision','session.gc_maxlifetime','user_ini.filename','user_ini.cache_ttl'];
$all = ini_get_all(null, true);
$out = ['script' => __FILE__, 'uri' => $_SERVER['REQUEST_URI'] ?? '', 'script_name' => $_SERVER['SCRIPT_NAME'] ?? '', 'doc_root' => $_SERVER['DOCUMENT_ROOT'] ?? '', 'pid' => getmypid(), 'sapi' => php_sapi_name(), 'uid' => function_exists('posix_geteuid') ? posix_geteuid() : getmyuid(), 'ini' => [], 'access' => [], 'ini_set' => []];
foreach ($names as $n) { $out['ini'][$n] = ini_get($n); $out['access'][$n] = $all[$n]['access'] ?? null; }
// Settings PHP lets a script change (PHP_INI_ALL), each to a value no config here uses.
$try = ['memory_limit' => '177M', 'max_execution_time' => '77', 'default_socket_timeout' => '77', 'precision' => '5', 'session.gc_maxlifetime' => '777', 'date.timezone' => 'Asia/Tokyo', 'display_errors' => ($out['ini']['display_errors'] === '1' ? '0' : '1')];
foreach ($try as $n => $v) { $r = ini_set($n, $v); $out['ini_set'][$n] = ($r !== false && ini_get($n) === $v) ? 'changed' : 'refused'; }
echo json_encode($out, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES), "\n";
