import { messages } from '#lib/i18n/index.ts';

/** Settings by the path that the server names. The words are those of their forms. */
const t = messages('history.fields', {
  name: 'Name', kind: 'Kind', domains: 'Domains of this site', redirect_domains: 'Domains that lead to the main address', docroot: 'Public folder', php_version: 'PHP version', 'php.memory_mb': 'Memory per request (MB)', 'php.upload_mb': 'Largest upload (MB)', 'php.max_execution_s': 'Longest run time (seconds)', 'php.max_children': 'Requests at the same time',
  'php.display_errors': 'Show PHP errors to visitors', 'php.runtime': 'What runs PHP', 'php.worker_script': 'Worker script', 'php.workers': 'Copies of the app', 'php.timezone': 'Time zone', 'php.max_input_vars': 'Fields a form may have', 'php.session_minutes': 'Keep sessions for (minutes)', 'php.opcache': 'OPcache', front_controller: 'Send all requests without a file to index.php', mail: 'May send mail',
  command: 'Command', port: 'Port', 'limits.memory_mb': 'Memory (MB)', 'limits.cpu_percent': 'Processor (%)', 'limits.tasks': 'Processes and threads', https_redirect: 'Always use HTTPS', hsts: 'Browsers remember to use HTTPS only', maintenance: 'Maintenance mode', lock_code: 'Lock the code', writable_paths: 'Folders the site may still write to',
  allow_ips: 'Only these addresses may visit', deny_ips: 'Blocked addresses', rate_limit_rps: 'Requests per second and visitor', login_limit: 'Sign-in attempts per minute and visitor', login_paths: 'Paths of the sign-in forms', protected_paths: 'Paths that ask for the password', error_pages: 'Own error pages', workers: 'Permanent commands', php_per_visitor: 'PHP requests at the same time per visitor', hotlink_protection: 'Keep other sites from embedding your images and videos', redirects: 'Redirects', snippet: 'Own nginx rules', redis_mb: 'Redis: memory (MB)', memcached_mb: 'Memcached: memory (MB)',
  performance: 'When nobody visits', 'page_cache.enabled': 'Page cache', 'page_cache.seconds': 'Keep pages for (seconds)', 'page_cache.disk_mb': 'At most on disk (MB)', 'page_cache.exclude': 'Never keep these paths',
  schedule: 'Calendar expression', once_at: 'Date and time', timeout_s: 'Stop after (seconds)', enabled: 'Active', catch_up: 'Make up for missed runs', ports: 'Ports', compose: 'Compose file', recipe: 'App', modules: 'Settings of modules', env: 'Variables', countries: 'Blocked countries', networks: 'Blocked networks', allow: 'Exceptions', web: 'Block websites and the panel, too', from: 'From', to: 'To', code: 'Status', fields: 'Settings of the app', rules: 'Rules',
  protocol: 'Protocol', port_end: 'Last port', sources: 'Addresses', rate_per_minute: 'New connections per minute', comment: 'Purpose',
  require_2fa: 'Require a second factor', acme_email: 'Contact for certificates', acme_staging: 'Use the test environment', auto_certificates: 'Request certificates for new sites', hostname: 'Host name', panel_ips: 'Who may open it', auto_security_updates: 'Install security updates automatically', sign_in_alerts: 'Alert about sign-ins with a new browser', php_way_back: 'Set PHP back if its update causes errors',
  confirm_actions: 'Confirm risky actions', auto_restart_hour: 'Restart the server for updates', http2: 'HTTP/2', http3: 'HTTP/3', save_memory: 'Save memory', server_ips: 'Public addresses of this server', languages: 'Languages', report: 'Report',
});
type Known = Parameters<typeof t>[0];

/** "Memory (MB)", or for a part of a known setting "Redirects (3.to)". Undefined when the panel has no name for it. */
export function fieldName(path: string): string | undefined {
  const parts = path.split('.');
  for (let length = parts.length; length > 0; length--) {
    const name = t(parts.slice(0, length).join('.') as Known) as unknown;
    const rest = parts.slice(length).join('.');
    if (typeof name === 'string') return rest ? `${name} (${rest})` : name;
  }
  return undefined;
}
