import type { Schemas } from '#lib/api/types.ts';

export type Rule = Schemas['FirewallRule'];
export type Firewall = Schemas['Firewall'];

const KNOWN: Record<string, string> = {
  'tcp/22': 'SSH', 'tcp/80': 'HTTP', 'tcp/443': 'HTTPS', 'udp/443': 'HTTP/3', 'tcp/25': 'SMTP', 'tcp/465': 'SMTPS', 'tcp/587': 'SMTP', 'tcp/143': 'IMAP', 'tcp/993': 'IMAPS', 'tcp/3306': 'MariaDB', 'tcp/5432': 'PostgreSQL',
  'udp/51820': 'WireGuard', 'tcp/25565': 'Minecraft Java', 'udp/19132': 'Minecraft Bedrock',
};
/** "TCP 22", "UDP 2456–2457" */
export const portsText = ({ protocol, port, port_end }: Pick<Rule, 'protocol' | 'port' | 'port_end'>) => `${protocol.toUpperCase()} ${port}${port_end > port ? `–${port_end}` : ''}`;
/** What usually listens there; undefined for ranges and unknown ports. */
export const knownService = ({ protocol, port, port_end }: Pick<Rule, 'protocol' | 'port' | 'port_end'>) => (port_end > port ? undefined : KNOWN[`${protocol}/${port}`]);

/** Addresses one per line or separated by commas or spaces, each once. */
export const parseSources = (text: string): string[] => [...new Set(text.split(/[\s,;]+/).filter(Boolean))];

/** A first look; the server decides. */
export const looksLikeNetwork = (text: string) => /^(\d{1,3}\.){3}\d{1,3}(\/\d{1,2})?$/.test(text) || (text.includes(':') && /^[\da-f:.]+(\/\d{1,3})?$/i.test(text));

/** Seconds at which the remaining time is read out: often enough to act, rare enough not to talk over everything. */
export const ANNOUNCE_AT = [60, 45, 30, 20, 10, 5];
/** The mark a countdown passed last, so the live region changes only at marks. */
export const lastMark = (left: number) => ANNOUNCE_AT.findLast((mark) => left <= mark);
