/** The part of a policy that the form can show. The full language: internal/policy/policy.go. */
export type Policy = {
  /** Undefined means all sites, also later ones. */
  sites: string[] | undefined;
  reversible: 'off' | 'ask' | 'run';
  change: 'off' | 'ask';
  destructive: 'off' | 'ask';
  callsPerMinute: number;
  callsPerDay: number;
  changesPerHour: number;
  tokenMinutes: number;
  /** How long a proposal waits for a decision. */
  approvalMinutes: number;
  /** May read files of its sites. */
  files: boolean;
  /** YYYY-MM-DD, or empty. */
  expires: string;
};

/** A careful start: looks at chosen sites and asks for the everyday actions. */
export const newPolicy = (): Policy => ({ sites: [], reversible: 'ask', change: 'off', destructive: 'off', callsPerMinute: 30, callsPerDay: 2000, changesPerHour: 10, tokenMinutes: 60, approvalMinutes: 60, files: false, expires: '' });

export const LIMITS = { callsPerMinute: [0, 600], callsPerDay: [0, 100_000], changesPerHour: [0, 200] } as const;

export function writePolicy(policy: Policy): string {
  const rule = (tier: 'reversible' | 'change' | 'destructive') => (policy[tier] === 'off' ? [] : [`  ${tier}: {tools: "*", approval: ${policy[tier] === 'run' ? 'none' : 'required'}}`]);
  return [
    // Quoted: a site may be called "no" or "null", which mean something else in YAML.
    `sites: [${(policy.sites ?? ['*']).map((name) => JSON.stringify(name)).join(', ')}]`,
    'allow:',
    '  observe: "*"',
    ...rule('reversible'), ...rule('change'), ...rule('destructive'),
    `budget: {calls_per_minute: ${policy.callsPerMinute}, calls_per_day: ${policy.callsPerDay}, changes_per_hour: ${policy.changesPerHour}}`,
    `token_minutes: ${policy.tokenMinutes}`,
    // Left out where it is the default, as in the policies of older versions.
    ...(policy.approvalMinutes === 60 ? [] : [`approval_minutes: ${policy.approvalMinutes}`]),
    ...(policy.files ? ['files: true'] : []),
    ...(policy.expires ? [`expires: ${policy.expires}`] : []),
    '',
  ].join('\n');
}

/** A policy that the form wrote, or nothing for one written by hand: guessing at its meaning would be dangerous. */
export function readPolicy(text: string): Policy | undefined {
  const names = [...(/^sites: \[(.*)\]$/m.exec(text)?.[1] ?? '').matchAll(/"([^"]*)"/g)].map((match) => match[1]!);
  const tier = (name: string): Policy['reversible'] => {
    const approval = new RegExp(`^  ${name}: .*approval: (none|required)`, 'm').exec(text)?.[1];
    return approval ? (approval === 'none' ? 'run' : 'ask') : 'off';
  };
  const amount = (name: string) => Number(new RegExp(`\\b${name}: (\\d+)`).exec(text)?.[1] ?? NaN);
  const reversible = tier('reversible');
  const change = tier('change');
  const destructive = tier('destructive');
  if (change === 'run' || destructive === 'run') return undefined;
  const policy: Policy = {
    sites: names[0] === '*' ? undefined : names, reversible, change, destructive,
    callsPerMinute: amount('calls_per_minute'), callsPerDay: amount('calls_per_day'), changesPerHour: amount('changes_per_hour'), tokenMinutes: amount('token_minutes'),
    approvalMinutes: /^approval_minutes:/m.test(text) ? amount('approval_minutes') : 60, files: /^files: true$/m.test(text),
    expires: /^expires: (\d{4}-\d\d-\d\d)$/m.exec(text)?.[1] ?? '',
  };
  return writePolicy(policy).trim() === text.trim() ? policy : undefined;
}
