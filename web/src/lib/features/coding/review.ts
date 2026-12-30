import type { Schemas } from '#lib/api/types.ts';
import { messages } from '#lib/i18n/index.ts';

const t = messages('coding.reviewText', { lead: 'A second model says the following about your changes. Check each point before you change something:' });

export type Finding = Schemas['ReviewFinding'];
export const MODELS: Record<Schemas['ReviewModel'], string> = { haiku: 'Haiku', sonnet: 'Sonnet', opus: 'Opus' };
export const modelName = (model: string) => MODELS[model as Schemas['ReviewModel']] ?? model;

const ORDER: Record<Finding['severity'], number> = { serious: 0, medium: 1, small: 2 };
export const bySeverity = (findings: readonly Finding[]) => findings.toSorted((a, b) => ORDER[a.severity] - ORDER[b.severity]);

/** "src/Cart.php:48"; empty if the model named no file. */
export const placeOf = ({ file, line }: Finding) => (file && line ? `${file}:${line}` : file);

/** A branch that was never pushed has no count of its commits. */
export const unpushed = ({ changes, more, ahead, upstream, empty }: Schemas['GitStatus']) => changes.length > 0 || more || ahead > 0 || (!upstream && !empty);

/** The most that a console takes at once. */
const MAX_MESSAGE = 5000;
/** The agent has to read first that a model claims this. */
export const withLead = (text: string) => `${t('lead')}\n${text}`;
export const leadText = () => t('lead');
export const messageRoom = () => MAX_MESSAGE - withLead('').length;

/** The first findings as a list, as many as fit in `room` characters, and how many those are. */
export function listOf(findings: readonly Finding[], room = Infinity): { text: string; count: number } {
  let text = '';
  let count = 0;
  for (const finding of findings) {
    const line = `- ${[placeOf(finding), finding.problem.replace(/\s+/g, ' ').trim()].filter(Boolean).join(': ')}`;
    const longer = text ? `${text}\n${line}` : line;
    if (longer.length > room) break;
    text = longer;
    count++;
  }
  return { text, count };
}
