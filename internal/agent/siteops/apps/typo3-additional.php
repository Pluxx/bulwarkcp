<?php

// Written once by BulwarkCP. From now on this file belongs to the site.

// The panel keeps the database access under Environment, for PHP as well as for scheduled commands.
$GLOBALS['TYPO3_CONF_VARS']['DB']['Connections']['Default'] = array_replace(
    $GLOBALS['TYPO3_CONF_VARS']['DB']['Connections']['Default'] ?? [],
    [
        'host' => (string) getenv('DB_HOST'),
        'port' => (int) getenv('DB_PORT'),
        'dbname' => (string) getenv('DB_NAME'),
        'user' => (string) getenv('DB_USER'),
        'password' => (string) getenv('DB_PASSWORD'),
    ],
);

// The panel sets SITE_DOMAINS and updates it when the domains of the site change.
if (getenv('SITE_DOMAINS')) {
    $GLOBALS['TYPO3_CONF_VARS']['SYS']['trustedHostsPattern'] = '(?:' . implode('|', array_map(
        static fn(string $domain): string => str_replace('\*', '[^:]+', preg_quote($domain, '/')),
        explode(' ', getenv('SITE_DOMAINS')),
    )) . ')(?::\d+)?';
}

// Copies instead of links: the web server can't read the folder vendor.
$GLOBALS['TYPO3_CONF_VARS']['SYS']['SystemResources']['filesystemPublishingType'] = 'mirror';
