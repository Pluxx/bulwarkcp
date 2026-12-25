// Installs WordPress from a hidden folder and moves it into the document root when it is complete, so that nobody can
// reach its setup page. "php -r" runs this as the site user, with JSON on stdin. It has to work with PHP 7.4.
// It runs twice: WordPress keeps roles and options in memory, so the installation may not see what the first run removes.

const BCP_MARK = 'wp_bulwarkcp_setup'; // this table exists while an installation is unfinished

function bcp_fail(string $why): void
{
    fwrite(STDERR, "\nerror: " . trim(preg_replace('/\s+/', ' ', strip_tags($why))) . "\n");
    exit(1);
}

// WordPress would write to the administrator before the site works.
function wp_new_blog_notification(): void
{
}

set_exception_handler(static function (Throwable $e): void {
    bcp_fail($e->getMessage());
});
register_shutdown_function(static function (): void {
    $last = error_get_last();
    if ($last && $last['type'] & (E_ERROR | E_PARSE | E_CORE_ERROR | E_COMPILE_ERROR)) {
        fwrite(STDERR, "\nerror: " . strtok($last['message'], "\n") . "\n");
    }
});

$in = json_decode(stream_get_contents(STDIN), true, 4, JSON_THROW_ON_ERROR);

if (! extension_loaded('mysqli')) {
    bcp_fail('PHP ' . PHP_VERSION . ' has no MySQL extension.');
}
mysqli_report(MYSQLI_REPORT_OFF);
$db = @new mysqli((string) getenv('DB_HOST'), (string) getenv('DB_USER'), (string) getenv('DB_PASSWORD'), (string) getenv('DB_NAME'));
if ($db->connect_errno) {
    bcp_fail('The database does not answer: ' . $db->connect_error);
}
$db->close();

$GLOBALS['wp_filter']['wp_die_handler'][10][] = ['accepted_args' => 1, 'function' => static function () {
    return static function ($message): void {
        bcp_fail(is_wp_error($message) ? $message->get_error_message() : (string) $message);
    };
}];
define('WP_INSTALLING', true);
if ($in['clear']) {
    define('WP_REPAIRING', true); // otherwise WordPress refuses to load with half of its tables
}
define('WP_SITEURL', $in['url']);
define('WP_HOME', $in['url']);
$_SERVER['HTTP_HOST'] = parse_url($in['url'], PHP_URL_HOST);
require $in['stage'] . '/wp-load.php';
require_once ABSPATH . 'wp-admin/includes/upgrade.php';

// The installer would try out the site's address, which does not answer yet.
add_filter('pre_http_request', static function () {
    return new WP_Error('off', 'No requests during the installation.');
});

$tables = $wpdb->get_col($wpdb->prepare('SHOW TABLES LIKE %s', $wpdb->esc_like('wp_') . '%'));
if ($tables && ! in_array(BCP_MARK, $tables, true)) {
    bcp_fail('The database already has tables of WordPress. Empty it, or give the site another database.');
}
$wpdb->query($wpdb->prepare('CREATE TABLE IF NOT EXISTS %i (id INT)', BCP_MARK));
if ($in['clear']) {
    foreach (array_diff($tables, [BCP_MARK]) as $table) {
        $wpdb->query($wpdb->prepare('DROP TABLE %i', $table));
    }
    exit("\ndone\n");
}

$password = wp_slash($in['password']); // WordPress never unslashes what its sign-in form sends, and compares it like this
wp_install($in['title'], $in['user'], $in['email'], true, '', $password);
$user = wp_authenticate($in['user'], $password);
if (is_wp_error($user) || ! user_can($user, 'manage_options')) {
    bcp_fail('WordPress was set up, but its administrator cannot sign in.');
}
if ($in['pretty']) {
    update_option('permalink_structure', '/%postname%/');
    delete_option('rewrite_rules'); // built by the first visit
}

// wp-config.php goes first, because without it WordPress offers its setup; index.php goes last.
$root = dirname($in['stage']);
$names = array_diff(scandir($in['stage']), ['.', '..', 'wp-config.php', 'index.php']);
$moved = [];
foreach (array_merge(['wp-config.php'], $names, ['index.php']) as $name) {
    if (file_exists("$root/$name") || ! rename("{$in['stage']}/$name", "$root/$name")) {
        foreach (array_reverse($moved) as $back) {
            rename("$root/$back", "{$in['stage']}/$back");
        }
        bcp_fail("$name could not be moved into the public folder.");
    }
    $moved[] = $name;
}
$wpdb->query($wpdb->prepare('DROP TABLE %i', BCP_MARK));
echo "\ndone\n";
