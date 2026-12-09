<?php
// u04 proof page: what PHP-FPM gave this folder, by ini_get, and whether a
// script may change each setting (locked ones refuse ini_set).
header('Content-Type: application/json');
$names = ['memory_limit','max_input_vars','upload_max_filesize','post_max_size','max_execution_time','display_errors','precision','date.timezone','disable_functions','session.gc_maxlifetime','default_socket_timeout','html_errors','user_ini.filename','user_ini.cache_ttl'];
$out = ['script' => $_SERVER['SCRIPT_NAME'] ?? '', 'sapi' => php_sapi_name(), 'pid' => getmypid(), 'ini' => [], 'ini_set' => []];
foreach ($names as $n) { $v = ini_get($n); $out['ini'][$n] = $v === false ? null : $v; }
foreach (['max_execution_time' => '5', 'post_max_size' => '5M', 'memory_limit' => '177M'] as $n => $v) {
    $r = ini_set($n, $v);
    $out['ini_set'][$n] = ($r !== false && ini_get($n) === $v) ? 'changed' : 'refused';
}
echo json_encode($out, JSON_UNESCAPED_SLASHES), "\n";
