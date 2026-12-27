// Lists the plugins and themes of WordPress and changes one of them. "php -r" runs this as the site user, with JSON on stdin.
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
if ($bcp_in['bare']) {
    // WordPress loads neither plugins nor the theme while it is being installed, so one that crashes can't get in the way.
    define('WP_INSTALLING', true);
    define('WPMU_PLUGIN_DIR', $bcp_in['path'] . '/.bcp-none');
}
set_time_limit(0);
require $bcp_in['path'] . '/wp-load.php';
foreach (['file', 'misc', 'plugin', 'theme'] as $bcp_file) {
    require_once ABSPATH . "wp-admin/includes/$bcp_file.php";
}
add_filter('filesystem_method', static fn () => 'direct');

/** A plugin is a folder, or a single file. */
function bcp_slug(string $file): string
{
    return strpos($file, '/') === false ? basename($file, '.php') : strstr($file, '/', true);
}

function bcp_newer(string $transient, string $key, string $now): string
{
    $offer = (array) (get_site_transient($transient)->response[$key] ?? []);
    $version = (string) ($offer['new_version'] ?? '');
    return version_compare($version, $now, '>') ? $version : '';
}

/** The theme in use, and the one it is based on. */
function bcp_themes_in_use(): array
{
    return [(string) get_option('stylesheet'), (string) get_option('template'), get_stylesheet(), get_template()];
}

if ($bcp_in['action'] === 'list') {
    $bcp_list = [];
    foreach (get_plugins() as $bcp_file => $bcp_plugin) {
        $bcp_slug = bcp_slug($bcp_file);
        $bcp_first = $bcp_list[$bcp_slug] ?? null; // some folders have several
        $bcp_list[$bcp_slug] = [
            'kind' => 'plugin',
            'slug' => $bcp_slug,
            'name' => $bcp_first['name'] ?? $bcp_plugin['Name'],
            'version' => $bcp_first['version'] ?? $bcp_plugin['Version'],
            'active' => ($bcp_first['active'] ?? false) || is_plugin_active($bcp_file),
            'update' => ($bcp_first['update'] ?? '') ?: bcp_newer('update_plugins', $bcp_file, $bcp_plugin['Version']),
        ];
    }
    $bcp_list = array_values($bcp_list);
    foreach (wp_get_themes(['errors' => null]) as $bcp_slug => $bcp_theme) {
        $bcp_version = (string) $bcp_theme->get('Version');
        $bcp_list[] = [
            'kind' => 'theme',
            'slug' => (string) $bcp_slug,
            'name' => (string) $bcp_theme->get('Name'),
            'version' => $bcp_version,
            'active' => in_array((string) $bcp_slug, bcp_themes_in_use(), true),
            'update' => bcp_newer('update_themes', (string) $bcp_slug, $bcp_version),
        ];
    }
    bcp_reply(['version' => $GLOBALS['wp_version'], 'extensions' => $bcp_list]);
}

if ($bcp_in['action'] === 'delete') {
    if (is_multisite()) {
        bcp_reply(['error' => 'This WordPress has several sites, and one of them may use it. Delete it in WordPress.']);
    }
    if (! wp_is_file_mod_allowed('bulwarkcp_extensions')) {
        bcp_reply(['error' => 'The wp-config.php of this site forbids it with DISALLOW_FILE_MODS.']);
    }
}

$bcp_done = null;
if ($bcp_in['kind'] === 'theme') {
    if ($bcp_in['action'] !== 'delete') {
        bcp_reply(['error' => 'A theme can only be deleted here. Choose another one in WordPress.']);
    }
    if (! isset(wp_get_themes(['errors' => null])[$bcp_in['slug']])) {
        bcp_reply(['error' => 'WordPress has no such theme.']);
    }
    if (in_array($bcp_in['slug'], bcp_themes_in_use(), true)) {
        bcp_reply(['error' => 'The site uses this theme, or one that is based on it.']);
    }
    $bcp_done = delete_theme($bcp_in['slug']);
    if ($bcp_done !== true && ! is_wp_error($bcp_done)) {
        bcp_reply(['error' => 'WordPress could not delete the theme.']);
    }
    bcp_reply(is_wp_error($bcp_done) ? ['error' => $bcp_done->get_error_message()] : ['done' => true]);
}

$bcp_files = array_values(array_filter(array_keys(get_plugins()), static fn ($file) => bcp_slug($file) === $bcp_in['slug']));
if (! $bcp_files) {
    bcp_reply(['error' => 'WordPress has no such plugin.']);
}
if (count(array_unique(array_map('dirname', $bcp_files))) > 1 || $bcp_in['action'] === 'activate' && count($bcp_files) > 1) {
    bcp_reply(['error' => 'Several plugins have this name. Change them in WordPress.']);
}
$bcp_active = array_values(array_filter($bcp_files, 'is_plugin_active'));
switch ($bcp_in['action']) {
    case 'activate':
        $bcp_done = $bcp_active ? null : activate_plugin($bcp_files[0]);
        break;
    case 'deactivate':
        deactivate_plugins($bcp_active, $bcp_in['bare']);
        wp_cache_delete('alloptions', 'options');
        if (array_filter($bcp_files, 'is_plugin_active')) {
            bcp_reply(['error' => 'WordPress keeps the plugin switched on.']);
        }
        break;
    case 'delete':
        if ($bcp_active) {
            bcp_reply(['error' => 'The plugin is switched on. Switch it off first.']);
        }
        $bcp_done = delete_plugins($bcp_files);
        if ($bcp_done !== true && ! is_wp_error($bcp_done)) {
            bcp_reply(['error' => 'WordPress could not delete the plugin.']);
        }
}
bcp_reply(is_wp_error($bcp_done) ? ['error' => $bcp_done->get_error_message()] : ['done' => true]);
