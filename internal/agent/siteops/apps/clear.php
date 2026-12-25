// Removes the tables of an interrupted installation. Runs as the site user; the database access is in the environment.
try {
    if (! extension_loaded('mysqli')) {
        throw new RuntimeException('PHP ' . PHP_VERSION . ' has no MySQL extension');
    }
    mysqli_report(MYSQLI_REPORT_ERROR | MYSQLI_REPORT_STRICT);
    $db = new mysqli(getenv('DB_HOST'), getenv('DB_USER'), getenv('DB_PASSWORD'), getenv('DB_NAME'), (int) getenv('DB_PORT'));
    $tables = array_column($db->query('SHOW TABLES')->fetch_all(), 0);
    if ($tables && getenv('BCP_CLEAR') !== '1') {
        throw new RuntimeException('It has tables already. Empty it, or give the site another database');
    }
    $db->query('SET FOREIGN_KEY_CHECKS = 0');
    foreach ($tables as $table) {
        $db->query('DROP TABLE `' . str_replace('`', '``', $table) . '`');
    }
} catch (Throwable $e) {
    fwrite(STDERR, "\nerror: The database can't be used: " . $e->getMessage() . "\n");
    exit(1);
}
echo "\ndone\n";
