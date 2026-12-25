// Finishes what "typo3 setup" leaves: the database access goes back out of the settings, and the site works under every domain.
require 'vendor/autoload.php';

$file = 'config/system/settings.php';
$settings = require $file;
foreach (['host', 'port', 'dbname', 'user', 'password'] as $key) {
    unset($settings['DB']['Connections']['Default'][$key]);
}
file_put_contents($file, "<?php\nreturn " . \TYPO3\CMS\Core\Utility\ArrayUtility::arrayExport($settings) . ";\n") || exit(1);

$file = 'config/sites/main/config.yaml';
$site = \Symfony\Component\Yaml\Yaml::parseFile($file);
$site['base'] = '/';
file_put_contents($file, \Symfony\Component\Yaml\Yaml::dump($site, 99, 2)) || exit(1);
echo "\ndone\n";
