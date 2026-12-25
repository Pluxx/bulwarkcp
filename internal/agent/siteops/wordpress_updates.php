// Looks for updates of WordPress and installs them. "php -r" runs this as the site user, with JSON on stdin.
// It has to work with PHP 7.4 and with old releases of WordPress.

function bcp_reply(array $reply): void
{
    echo "\nbcp:" . json_encode($reply, JSON_INVALID_UTF8_SUBSTITUTE) . "\n";
    exit(0);
}

$bcp_in = json_decode(stream_get_contents(STDIN), true, 4, JSON_THROW_ON_ERROR);
$_SERVER['HTTP_HOST'] = $bcp_in['host'];
$_SERVER['REQUEST_METHOD'] = 'GET';
$_SERVER['REQUEST_URI'] = '/';
if ($bcp_in['https']) {
    $_SERVER['HTTPS'] = 'on';
}
define('WP_USE_THEMES', false);
define('DISABLE_WP_CRON', true);
set_time_limit(0);
require $bcp_in['path'] . '/wp-load.php';
foreach (['file', 'misc', 'plugin', 'theme', 'update', 'upgrade', 'class-wp-upgrader'] as $bcp_file) {
    require_once ABSPATH . "wp-admin/includes/$bcp_file.php";
}
// A new release may bring a new structure of the database, which only its own code can build.
if ($bcp_in['step'] === 'finish') {
    wp_upgrade();
}
add_filter('filesystem_method', static fn () => 'direct');

wp_version_check([], true);
wp_update_plugins();
wp_update_themes();

/** The newest offered release; $minor stays on the current branch, such as 7.0. */
function bcp_core(bool $minor): ?object
{
    $now = $GLOBALS['wp_version'];
    $branch = implode('.', array_slice(explode('.', $now), 0, 2));
    $best = null;
    foreach (get_site_transient('update_core')->updates ?? [] as $offer) {
        $version = $offer->current ?? '';
        $same = $version === $branch || strpos($version, "$branch.") === 0;
        if (version_compare($version, $best->current ?? $now, '>') && (! $minor || $same)) {
            $best = $offer;
        }
    }
    return $best;
}

$bcp_failed = [];
if ($bcp_in['step'] === 'minor' || $bcp_in['step'] === 'all') {
    if (! wp_is_file_mod_allowed('bulwarkcp_updates')) {
        bcp_reply(['error' => 'The wp-config.php of this site forbids updates with DISALLOW_FILE_MODS.']);
    }
    require_once ABSPATH . 'wp-admin/includes/class-wp-ajax-upgrader-skin.php';
    foreach (['Plugin_Upgrader' => get_plugin_updates(), 'Theme_Upgrader' => get_theme_updates()] as $bcp_class => $bcp_items) {
        // Those without a package are paid ones that need a license.
        $bcp_items = array_filter($bcp_items, static fn ($item) => ! empty(((object) $item->update)->package));
        if (! $bcp_items) {
            continue;
        }
        $bcp_done = (new $bcp_class(new WP_Ajax_Upgrader_Skin()))->bulk_upgrade(array_keys($bcp_items));
        foreach (array_keys($bcp_items) as $bcp_item) {
            if (! is_array($bcp_done[$bcp_item] ?? null)) {
                $bcp_failed[] = (string) $bcp_item;
            }
        }
    }
    if ($bcp_offer = bcp_core($bcp_in['step'] === 'minor')) {
        $bcp_done = (new Core_Upgrader(new WP_Ajax_Upgrader_Skin()))->upgrade($bcp_offer);
        if (! is_string($bcp_done)) {
            $bcp_failed[] = 'WordPress ' . $bcp_offer->current . (is_wp_error($bcp_done) ? ': ' . $bcp_done->get_error_message() : '');
        }
    }
    bcp_reply(['failed' => $bcp_failed]);
}

$bcp_updates = [];
if ($bcp_offer = bcp_core(false)) {
    $bcp_updates[] = ['kind' => 'core', 'name' => 'WordPress', 'from' => $GLOBALS['wp_version'], 'to' => $bcp_offer->current];
}
foreach (get_plugin_updates() as $bcp_item) {
    $bcp_updates[] = ['kind' => 'plugin', 'name' => $bcp_item->Name, 'from' => $bcp_item->Version, 'to' => $bcp_item->update->new_version ?? ''];
}
foreach (get_theme_updates() as $bcp_item) {
    $bcp_updates[] = ['kind' => 'theme', 'name' => $bcp_item->get('Name'), 'from' => $bcp_item->get('Version'), 'to' => $bcp_item->update['new_version'] ?? ''];
}
// Asks this server, wherever the domain points to.
add_action('http_api_curl', static function ($handle) use ($bcp_in): void {
    curl_setopt($handle, CURLOPT_RESOLVE, ["{$bcp_in['host']}:80:127.0.0.1", "{$bcp_in['host']}:443:127.0.0.1"]);
});
$bcp_page = wp_remote_get(($bcp_in['https'] ? 'https://' : 'http://') . $bcp_in['host'] . '/', ['timeout' => 30, 'sslverify' => false, 'redirection' => 0]);
bcp_reply([
    'version' => $GLOBALS['wp_version'],
    'updates' => $bcp_updates,
    'broken' => ! is_wp_error($bcp_page) && wp_remote_retrieve_response_code($bcp_page) >= 500,
]);
