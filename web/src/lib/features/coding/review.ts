import type { Schemas } from '#lib/api/types.ts';
import { messages } from '#lib/i18n/index.ts';

const t = messages('coding.reviewText', { lead: 'A second model says the following about your changes. Check each point before you change something:' });

export type Finding = Schemas['ReviewFinding'];
/** The three that Claude Code knows by a short name; all others are shown as they are. */
const MODELS: Record<string, string> = { haiku: 'Haiku', sonnet: 'Sonnet', opus: 'Opus' };
export const modelName = (model: string) => MODELS[model] ?? model;

type Reviewer = Schemas['Reviewer'];
type Choice = Schemas['ReviewerChoice'];
type Provider = Schemas['ReviewProvider'];
/** Where keys and names of models are found. `passes`: it sends the code on to whoever makes the model. */
const PROVIDERS: Record<Exclude<Provider, ''>, { name: string; keys: string; models: string; passes?: boolean }> = {
  anthropic: { name: 'Anthropic', keys: 'console.anthropic.com', models: 'platform.claude.com/docs/en/about-claude/models/overview' },
  openai: { name: 'OpenAI', keys: 'platform.openai.com/api-keys', models: 'platform.openai.com/docs/models' },
  google: { name: 'Google', keys: 'aistudio.google.com/apikey', models: 'ai.google.dev/gemini-api/docs/models' },
  mistral: { name: 'Mistral', keys: 'console.mistral.ai', models: 'docs.mistral.ai/getting-started/models' },
  deepseek: { name: 'DeepSeek', keys: 'platform.deepseek.com', models: 'api-docs.deepseek.com/quick_start/pricing' },
  openrouter: { name: 'OpenRouter', keys: 'openrouter.ai/keys', models: 'openrouter.ai/models', passes: true },
  opencode: { name: 'OpenCode Zen', keys: 'opencode.ai/auth', models: 'opencode.ai/docs/zen', passes: true },
  'opencode-go': { name: 'OpenCode Go', keys: 'opencode.ai/auth', models: 'opencode.ai/docs/go', passes: true },
};
export const providerName = (provider: Provider) => (provider ? PROVIDERS[provider].name : '');
/** Of the tools that work with one company only. */
const MAKERS: Partial<Record<Choice['tool'], Exclude<Provider, ''>>> = { 'claude-code': 'anthropic', codex: 'openai', antigravity: 'google', 'mistral-vibe': 'mistral' };
/** Who gets the code and issues the key. */
export function recipientOf({ tool, vendor }: Choice, provider: Provider) {
  const known = PROVIDERS[provider || (MAKERS[tool] ?? 'anthropic')];
  return { ...known, name: vendor || known.name };
}

/** What the form starts with: the tool in use, else Claude Code, else the first one that is installed. */
export function firstChoice({ enabled, tool, tools }: Pick<Reviewer, 'enabled' | 'tool' | 'tools'>): Choice | undefined {
  const installed = tools.filter((choice) => choice.installed);
  return (enabled && installed.find((choice) => choice.tool === tool)) || installed.find((choice) => choice.tool === 'claude-code') || installed[0];
}
/** The stored key belongs to this tool and provider; it is never sent to anybody else. */
export const keepsKey = (reviewer: Pick<Reviewer, 'enabled' | 'tool' | 'provider'>, tool: Choice['tool'], provider: Provider) => reviewer.enabled && reviewer.tool === tool && reviewer.provider === provider;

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
