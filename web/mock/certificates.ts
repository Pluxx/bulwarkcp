import { find, MockError, startJob, type Handler } from './handlers.ts';
import type { World } from './world.ts';

type Certificate = NonNullable<World['sites'][number]['certificate']>;
const DAY = 86_400;
/** Certificates that belong to no site. */
const extra = new WeakMap<World, Certificate[]>();
function extraOf(world: World): Certificate[] {
  const now = world.now();
  const base = { domains: [], challenge: 'http-01', state: 'valid', issuer: '', last_error: '', sites: [], renew_at: 0 } as const;
  const found = extra.get(world) ?? [
    { ...base, id: 90, name: 'example.com', domains: ['*.example.com', 'example.com'], kind: 'acme' as const, challenge: 'dns-01' as const, issuer: 'Let’s Encrypt E7', not_after: now + 71 * DAY, renew_at: now + 41 * DAY, dns_account_id: 1, sites: [] },
    { ...base, id: 91, name: 'bought.example.net', domains: ['bought.example.net'], kind: 'custom' as const, issuer: 'Sectigo RSA DV', not_after: now - 2 * DAY, sites: [] },
    { ...base, id: 92, name: 'new.example.com', domains: ['new.example.com'], kind: 'acme' as const, state: 'pending' as const, not_after: 0, sites: [] },
  ];
  extra.set(world, found);
  return found;
}
const all = (world: World) => [...world.sites.flatMap((site) => (site.certificate ? [site.certificate] : [])), ...extraOf(world).filter(() => world.user.role !== 'customer')];
const issue = (world: World, certificate: Certificate) => () => {
  Object.assign(certificate, { state: 'valid', last_error: '', not_after: world.now() + 90 * DAY, renew_at: world.now() + 60 * DAY });
  world.emit('certificate', { id: certificate.id });
};

export const certificateHandlers = {
  listCertificates: ({ world }) => all(world).map((c) => ({ ...c, unused: !c.sites.length })),
  requestCertificate({ world, body }) {
    const certificate: Certificate = { id: world.id(), name: body.domains[0], domains: body.domains, kind: 'acme', challenge: body.challenge, state: 'pending', issuer: 'Let’s Encrypt R12', not_after: 0, renew_at: 0, last_error: '', sites: [] };
    extraOf(world).push(certificate);
    return startJob(world, 'certificate.issue', `Get a certificate for ${certificate.name}`, { siteId: body.site_id, onDone: issue(world, certificate) });
  },
  uploadCertificate({ world, body }) {
    if (!body.certificate_pem.includes('BEGIN CERTIFICATE')) throw new MockError(422, 'invalid', 'This is not a PEM certificate.', 'certificate_pem');
    const certificate: Certificate = { id: world.id(), name: body.name, domains: [body.name], kind: 'custom', challenge: 'http-01', state: 'pending', issuer: 'Sectigo RSA DV', not_after: 0, renew_at: 0, last_error: '', sites: [] };
    extraOf(world).push(certificate);
    return startJob(world, 'certificate.issue', `Install the certificate ${body.name}`, { onDone: issue(world, certificate) });
  },
  renewCertificate({ world, params }) {
    const certificate = find(all(world), params.id);
    return startJob(world, 'certificate.issue', `Renew ${certificate.name}`, { onDone: issue(world, certificate) });
  },
  deleteCertificate({ world, params }) {
    const certificate = find(all(world), params.id);
    if (certificate.sites.length) throw new MockError(409, 'in_use', `The site ${certificate.sites[0]} uses this certificate. Give it another one first.`);
    return startJob(world, 'certificate.delete', `Delete the certificate ${certificate.name}`, { onDone: () => (extra.set(world, extraOf(world).filter((c) => c !== certificate)), world.emit('certificate', {})) });
  },
  checkDns({ query }) {
    const domain = query.get('domain')!;
    const away = domain.includes('away');
    return { domain, addresses: [away ? '203.0.113.99' : '203.0.113.10'], points_here: !away, message: away ? `${domain} points to 203.0.113.99, not to this server. Change it to an A record with 203.0.113.10. Behind a proxy such as Cloudflare, use the DNS check instead.` : `${domain} points to this server.` };
  },
  createDnsAccount({ world, body }) {
    const id = world.id();
    world.dnsAccounts.push({ id, name: body.name, provider: body.provider, created_at: world.now() });
    return { id };
  },
} satisfies Record<string, Handler>;
