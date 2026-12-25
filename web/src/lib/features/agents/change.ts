import type { Schemas } from '#lib/api/types.ts';

export type ChangeLine = { sign: '+' | '-' | ' '; text: string };

/** Lines of a proposal: "- name: value" before, "+ name: value" after. */
export const changeLines = (diff: string): ChangeLine[] =>
  diff.replace(/\n$/, '').split('\n').map((line) => {
    const sign = line[0] === '+' || line[0] === '-' ? line[0] : ' ';
    return { sign, text: sign === ' ' ? line : line.slice(1).replace(/^ /, '') };
  });

/** Changes of the whole server: about no site, stack, certificate or service that a permission for an hour could name.
 * Mirrors `similarTo` in internal/api/ai_changes.go, which refuses them. */
const SERVER_WIDE = ['create_site', 'create_stack', 'create_database', 'request_certificate', 'upgrade_packages'];
/** A person looks at every new command. */
const COMMANDS = ['create_cron', 'update_cron'];
/** Could an owner let the agent repeat this without asking? */
export const isRepeatable = ({ agent, tier, tool, site_id }: Pick<Schemas['ChangeSet'], 'agent' | 'tier' | 'tool' | 'site_id'>) =>
  Boolean(agent) && tier === 'change' && !COMMANDS.includes(tool) && (Boolean(site_id) || !SERVER_WIDE.includes(tool));

/** 125 becomes "2:05". */
export const countdown = (seconds: number) => `${Math.floor(Math.max(0, seconds) / 60)}:${String(Math.max(0, Math.floor(seconds)) % 60).padStart(2, '0')}`;
