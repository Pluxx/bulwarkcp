// Installs Drupal with the function that its own command line and Drush use. JSON on stdin.
$in = json_decode(stream_get_contents(STDIN), true, 4, JSON_THROW_ON_ERROR);
chdir('web');
$loader = require 'autoload.php';
require_once 'core/includes/install.core.inc';
try {
    install_drupal($loader, [
        'interactive' => false,
        'site_path' => 'sites/default',
        'parameters' => ['profile' => 'standard', 'langcode' => 'en'],
        'forms' => ['install_configure_form' => [
            'site_name' => $in['title'],
            'site_mail' => $in['email'],
            'account' => ['name' => $in['user'], 'mail' => $in['email'], 'pass' => ['pass1' => $in['password'], 'pass2' => $in['password']]],
            'enable_update_status_module' => true,
            'enable_update_status_emails' => null, // how a form says no
        ]],
    ]);
    $account = \Drupal::service('user.auth')->lookupAccount($in['user']);
    if (! $account || ! \Drupal::service('user.auth')->authenticateAccount($account, $in['password'])) {
        throw new RuntimeException('Drupal was set up, but its administrator cannot sign in');
    }
    if (\Drupal::moduleHandler()->moduleExists('automated_cron')) { // the panel runs cron, so no visitor has to wait for it
        \Drupal::configFactory()->getEditable('automated_cron.settings')->set('interval', 0)->save();
    }
    $site = \Drupal::configFactory()->getEditable('system.site');
    if ($site->get('page.front') === '/admin/welcome') { // visitors would only see "Access denied"
        $site->set('page.front', '/user/login')->save();
    }
} catch (Throwable $e) {
    fwrite(STDERR, "\nerror: " . preg_replace('/\s+/', ' ', strip_tags($e->getMessage())) . "\n");
    exit(1);
}
echo "\ndone\n";
