import type { Schemas } from '#lib/api/types.ts';
import { date } from '#lib/format.ts';
import { messages } from '#lib/i18n/index.ts';

const t = messages('sites.domainHints', {
  address: 'Address', certificate: 'Certificate', mx: 'MX', spf: 'SPF', dkim: 'DKIM', dmarc: 'DMARC', caa: 'CAA', until: 'Until {date}',
  noAddress: 'Create an A record that leads to this server.', elsewhere: 'It leads to another server or to a proxy such as Cloudflare: change the A record if this is not intended.',
  none: 'Request a certificate, or browsers will warn visitors.', expiring: 'Look under Certificates why it was not renewed.', expired: 'Renew it under Certificates: browsers refuse to open the site.', mismatch: 'Request a new certificate that contains this domain.',
  no_mx: 'Add an MX record if this domain should receive mail.', no_spf: 'Add a TXT record that names the servers that may send mail for this domain.', many_spf: 'Merge the SPF records into one, because receivers ignore them all.', spf_open: 'End the record with -all or ~all, because now every server may send mail in your name.', spf_lookups: 'Remove services that you no longer use: receivers allow only 10 lookups.',
  dkim_unknown: 'No key has a usual name: ask your mail provider whether DKIM is on.', no_dmarc: 'Add the TXT record _dmarc.{domain} with v=DMARC1; p=quarantine.', dmarc_none: 'Change p=none to p=quarantine once your own mail passes the checks.', caa_blocks: 'Allow letsencrypt.org in the CAA record, or the certificate cannot be renewed.', lookup_failed: 'The DNS did not answer: check again in a few minutes.',
});
type Report = Schemas['DomainReport'];
export type DomainRow = { key: string; label: string; state: 'ok' | 'warning' | 'missing' | 'unknown'; found: string; hint: string };

const CERTIFICATE = { none: 'missing', valid: 'ok', expiring: 'warning', expired: 'warning', mismatch: 'warning' } as const;

/** What was found for a domain, each with one sentence on what to do; none where all is well. */
export function domainRows({ domain, addresses, points_here, certificate, expires_at, mail }: Report): DomainRow[] {
  return [
    { key: 'address', label: t('address'), state: points_here ? 'ok' : addresses.length ? 'warning' : 'missing', found: addresses.join(', '), hint: points_here ? '' : t(addresses.length ? 'elsewhere' : 'noAddress') },
    { key: 'certificate', label: t('certificate'), state: CERTIFICATE[certificate], found: expires_at ? t('until', { date: date(expires_at) }) : '', hint: certificate === 'valid' ? '' : t(certificate) },
    ...mail.map(({ kind, state, found, hint }) => ({ key: kind, label: t(kind), state, found, hint: hint && t(hint, { domain }) })),
  ];
}
