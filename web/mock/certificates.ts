import { find, MockError, startJob, type Handler } from './handlers.ts';
import { DAY, perWorld } from './shared.ts';
import type { World } from './world.ts';

type Certificate = NonNullable<World['sites'][number]['certificate']>;
/** Certificates that belong to no site. */
const extra = perWorld((world): Certificate[] => {
  const now = world.now();
  const base = { domains: [], challenge: 'http-01', state: 'valid', issuer: '', last_error: '', sites: [], renew_at: 0 } as const;
  return [
    { ...base, id: 90, name: 'example.com', domains: ['*.example.com', 'example.com'], kind: 'acme' as const, challenge: 'dns-01' as const, issuer: 'Let’s Encrypt E7', not_after: now + 71 * DAY, renew_at: now + 41 * DAY, dns_account_id: 1, sites: [] },
    { ...base, id: 91, name: 'bought.example.net', domains: ['bought.example.net'], kind: 'custom' as const, issuer: 'Sectigo RSA DV', not_after: now - 2 * DAY, sites: [] },
    { ...base, id: 92, name: 'new.example.com', domains: ['new.example.com'], kind: 'acme' as const, state: 'pending' as const, not_after: 0, sites: [] },
  ];
});
const all = (world: World) => [...world.sites.flatMap((site) => (site.certificate ? [site.certificate] : [])), ...extra.get(world).filter(() => world.user.role !== 'customer')];
const issue = (world: World, certificate: Certificate) => () => {
  Object.assign(certificate, { state: 'valid', last_error: '', not_after: world.now() + 90 * DAY, renew_at: world.now() + 60 * DAY });
  world.emit('certificate', { id: certificate.id });
};

const checkRecord = (world: World, record: World['dnsRecords'][number]) => startJob(world, 'dns.record', `Check the DNS records of ${record.domain}`, { onDone: () => {
  Object.assign(record, { state: 'ok', addresses: ['203.0.113.10'], last_error: '', changed_at: world.now() });
  world.emit('dns-records', {});
} });

export const certificateHandlers = {
  listCertificates: ({ world }) => all(world).map((c) => ({ ...c, unused: !c.sites.length })),
  requestCertificate({ world, body }) {
    const certificate: Certificate = { id: world.id(), name: body.domains[0], domains: body.domains, kind: 'acme', challenge: body.challenge, state: 'pending', issuer: 'Let’s Encrypt R12', not_after: 0, renew_at: 0, last_error: '', sites: [] };
    extra.get(world).push(certificate);
    return startJob(world, 'certificate.issue', `Get a certificate for ${certificate.name}`, { siteId: body.site_id, onDone: issue(world, certificate) });
  },
  uploadCertificate({ world, body }) {
    if (!body.certificate_pem.includes('BEGIN CERTIFICATE')) throw new MockError(422, 'invalid', 'This is not a PEM certificate.', 'certificate_pem');
    const certificate: Certificate = { id: world.id(), name: body.name, domains: [body.name], kind: 'custom', challenge: 'http-01', state: 'pending', issuer: 'Sectigo RSA DV', not_after: 0, renew_at: 0, last_error: '', sites: [] };
    extra.get(world).push(certificate);
    return startJob(world, 'certificate.issue', `Install the certificate ${body.name}`, { onDone: issue(world, certificate) });
  },
  renewCertificate({ world, params }) {
    const certificate = find(all(world), params.id);
    return startJob(world, 'certificate.issue', `Renew ${certificate.name}`, { onDone: issue(world, certificate) });
  },
  deleteCertificate({ world, params }) {
    const certificate = find(all(world), params.id);
    if (certificate.sites.length) throw new MockError(409, 'in_use', `The site ${certificate.sites[0]} uses this certificate. Give it another one first.`);
    return startJob(world, 'certificate.delete', `Delete the certificate ${certificate.name}`, { onDone: () => (extra.set(world, extra.get(world).filter((c) => c !== certificate)), world.emit('certificate', {})) });
  },
  checkDns({ query }) {
    const domain = query.get('domain')!;
    const away = domain.includes('away');
    return { domain, addresses: [away ? '203.0.113.99' : '203.0.113.10'], points_here: !away, message: away ? `${domain} points to 203.0.113.99, not to this server. Change it to an A record with 203.0.113.10. Behind a proxy such as Cloudflare, use the DNS check instead.` : `${domain} points to this server.` };
  },
  listDnsRecords: ({ world }) => ({ records: world.dnsRecords, lookup: world.dnsLookup, addresses: ['203.0.113.10'] }),
  setAddressLookup: ({ world, body }) => void (world.dnsLookup = body.enabled),
  addDnsRecord({ world, body }) {
    if (world.dnsRecords.some((record) => record.domain === body.domain)) throw new MockError(422, 'invalid', 'The panel keeps the records of this domain already.', 'domain');
    const record: World['dnsRecords'][number] = { id: world.id(), domain: body.domain, dns_account_id: body.dns_account_id, state: 'pending', addresses: [], last_error: '', changed_at: world.now() };
    world.dnsRecords.push(record);
    return checkRecord(world, record);
  },
  syncDnsRecord: ({ world, params }) => checkRecord(world, find(world.dnsRecords, params.id)),
  forgetDnsRecord: ({ world, params }) => void (world.dnsRecords = world.dnsRecords.filter((record) => record.id !== Number(params.id))),
  createDnsAccount({ world, body }) {
    const id = world.id();
    world.dnsAccounts.push({ id, name: body.name, provider: body.provider, created_at: world.now() });
    return { id };
  },
} satisfies Record<string, Handler>;
