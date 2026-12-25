import type { components } from '../src/lib/api/schema.d.ts';
import { find, MockError, startJob, type Call, type Handler } from './handlers.ts';
import type { World } from './world.ts';

type S = components['schemas'];
type Purpose = S['AiProvider']['consents'][number];
export type Module = 'ready' | 'missing' | 'unfit' | 'broken' | 'update';

const model = (id: string, name: string, input: number, output: number, notice = ''): S['AiModel'] => ({ id, name, input, output, notice });
const KEPT = 'This model requires Anthropic to keep the data for 30 days.';
const offer = (id: string, name: string, company: string, country: string, key_url: string, notice: string, models: S['AiModel'][], regions: S['AiChoice'][] = []) =>
  ({ id, name, company, country, key_url, notice, models, regions, needs_key: true, own: false, formats: [] as S['AiChoice'][], default_model: models[0]!.id, small_model: models.at(-1)!.id });

/** Like internal/packs/llm/catalogue.go. */
const OFFERS = [
  offer('anthropic', 'Anthropic (Claude)', 'Anthropic PBC', 'USA', 'https://platform.claude.com/settings/keys', 'The data goes to Anthropic, a company in the USA. Its terms for the API decide how long it is kept there; some models require 30 days. When a model declines a question for safety reasons, another Claude model may answer it.', [model('claude-opus-5-6', 'Claude Opus 5.6', 4, 20, KEPT), model('claude-sonnet-5-6', 'Claude Sonnet 5.6', 2, 10), model('claude-haiku-5-5', 'Claude Haiku 5.5', 0.1, 0.5)]),
  offer('google', 'Google (Gemini)', 'Google LLC', 'USA', 'https://aistudio.google.com/api-keys', 'The data goes to Google, a company in the USA. Use the key of a project with billing: Google may use what is sent to a free project to improve its products, and people may read it. In the European Economic Area, Switzerland and the United Kingdom a project with billing is required by Google\'s terms. With billing, Google says that it doesn\'t use the data for improvement and logs it for a limited time to find abuse.', [model('gemini-helium', 'Gemini Helium', 1.5, 7.5), model('gemini-3.5-flash-lite', 'Gemini 3.5 Flash-Lite', 0.3, 2.5)]),
  offer('openai', 'OpenAI (GPT)', 'OpenAI', 'USA', 'https://platform.openai.com/api-keys', 'The data goes to OpenAI, a company in the USA. OpenAI says that it doesn\'t train on data from the API unless you allow it, and that it keeps logs to find abuse for up to 30 days.', [model('gpt-6.1-terra', 'GPT-6.1 Terra', 1, 5), model('gpt-6-luna', 'GPT-6 Luna', 0.1, 0.5)], [{ id: 'eu', name: 'In Europe', notice: 'Works only with the key of a project that was created in OpenAI\'s European region. Costs 10 % more.' }]),
  offer('mistral', 'Mistral', 'Mistral AI', 'France', 'https://console.mistral.ai/api-keys', 'The data goes to Mistral AI, a company in France. We couldn\'t confirm whether Mistral trains models on data from the API by default, or how long it is kept. Check the privacy settings of your Mistral account.', [model('mistral-large-4-0', 'Mistral Large 4', 0.7, 2.1), model('mistral-small-2603', 'Mistral Small 4', 0.15, 0.6)], [{ id: 'eu', name: 'Europe only', notice: 'The models run in the EU or EFTA. Costs 10 % more.' }]),
  offer('deepseek', 'DeepSeek', 'Hangzhou DeepSeek', 'China', 'https://platform.deepseek.com/api_keys', 'The data goes to DeepSeek, a company in Hangzhou, China. We couldn\'t confirm where it is stored, how long it is kept, or whether it is used to train models.', [model('deepseek-v4-pro', 'DeepSeek V4 Pro', 1.32, 3.96), model('deepseek-flash', 'DeepSeek Flash', 0.3, 1.2)]),
  { id: 'own', name: 'Your own server', company: 'You', country: 'Where your server is', key_url: '', notice: 'The data goes to the server whose address you enter. Whoever runs it decides what happens there.', models: [], regions: [], needs_key: false, own: true, formats: [{ id: 'anthropic', name: 'Anthropic Messages', notice: '' }, { id: 'chat', name: 'OpenAI chat completions', notice: '' }], default_model: '', small_model: '' },
];

type Stored = { key: boolean; region: string; consents: Purpose[] };
export function newAi(module: Module) {
  const installed = module !== 'missing';
  return {
    version: installed ? '1.0.0' : '', available: module === 'update' || module === 'unfit' ? '1.1.0' : '', state: (module === 'update' ? 'ready' : module) as S['PackState'],
    settings: { enabled: installed, provider: installed ? 'anthropic' : '', model: installed ? 'claude-opus-5-6' : '', small_model: installed ? 'claude-haiku-5-5' : '', budget_cents: 2000, files: false, summary: false },
    providers: (installed ? { anthropic: { key: true, region: '', consents: ['assistant', 'logcheck'] }, openai: { key: true, region: 'eu', consents: [] } } : {}) as Record<string, Stored>,
    base_url: '', format: '',
  };
}

const usable = ({ ai }: World, id: string) => (id === 'own' ? ai.base_url !== '' : Boolean(ai.providers[id]?.key));
export const agreed = ({ ai }: World, id: string, purpose: Purpose) => ai.providers[id]?.consents.includes(purpose) ?? false;
export const mayAsk = (world: World, id: string, purpose: Purpose) => world.ai.state === 'ready' && usable(world, id) && agreed(world, id, purpose);

/** Refuses like hasAccess in internal/api/ai_settings.go, then gives the consent or takes it back. */
export function setConsent(world: World, id: string, purpose: Purpose, given: boolean): void {
  if (given && !usable(world, id)) throw id === 'own' ? new MockError(422, 'invalid', 'Enter the address of your server first.', 'base_url') : new MockError(422, 'invalid', 'Enter an API key first.', 'api_key');
  const stored = world.ai.providers[id];
  if (stored) stored.consents = [...stored.consents.filter((one) => one !== purpose), ...(given ? [purpose] : [])];
}

function providersOf({ ai }: World): S['AiProvider'][] {
  const none: Stored = { key: false, region: '', consents: [] };
  const known = ai.state === 'ready' ? OFFERS : Object.keys(ai.providers).map((id) => ({ ...OFFERS.at(-1)!, id, name: OFFERS.find((one) => one.id === id)?.name ?? id, company: '', country: '', notice: '', formats: [], own: id === 'own', needs_key: id !== 'own' }));
  return known.map((one) => {
    const { key, region, consents } = ai.providers[one.id] ?? none;
    return { ...one, key_set: key, region, consents, base_url: one.own ? ai.base_url : '', format: one.own ? ai.format : '' };
  });
}

function aiSettings(world: World): S['AiSettings'] {
  const { settings, state, providers } = world.ai;
  const offer = OFFERS.find(({ id }) => id === settings.provider);
  const special = [...(offer?.regions.filter(({ id }) => id === providers[settings.provider]?.region) ?? []), ...(offer?.models.filter(({ id }) => id === settings.model || id === settings.small_model) ?? [])];
  const notice = state === 'ready' && offer ? offer.notice : '';
  const notices = notice ? special.filter((one) => one.notice).map(({ id, name, notice }) => ({ id, name, notice })) : [];
  return {
    ...settings, module: state, ready: settings.enabled && settings.model !== '' && mayAsk(world, settings.provider, 'assistant'), provider_name: offer?.name ?? settings.provider, notice, notices,
    used_cents: 412.5, used_tokens: 312_000, key_set: providers[settings.provider]?.key ?? false, consent: agreed(world, settings.provider, 'assistant'),
    sends: 'The assistant sends your questions and what it reads for them: names and settings of sites, lines of logs, results of jobs and, if you allow it, files. Known passwords and keys, email and IP addresses are masked first.',
    providers: world.user.role === 'owner' ? providersOf(world) : [],
  };
}

const PACK = { name: 'llm', title: 'LLM Module', summary: 'Connects the panel with AI providers: Anthropic, Google, OpenAI, Mistral, DeepSeek or a server of your own. The assistant and the AI of the log check need it.', cost: 'About 15 MB of disk space. It uses memory only while an AI answers.' };
const ready = ({ ai }: World) => {
  if (ai.state !== 'ready') throw new MockError(409, `module_${ai.state}`, 'This needs the LLM Module. An owner can install it under System, Components.');
};
/** Of another provider than the chosen one. Only the opened conversation knows the other reasons. */
const closedBy = ({ ai }: World, provider?: string) => (provider !== ai.settings.provider ? { closed: 'provider' as const } : {});

export const aiHandlers = {
  listPacks: ({ world: { ai } }): S['Pack'][] => [{ ...PACK, version: ai.version, available_version: ai.available, state: ai.state }],
  installPack: ({ world }) => startJob(world, 'pack.install', 'Install the LLM Module', { onDone: () => (Object.assign(world.ai, { version: world.ai.available || '1.0.0', available: '', state: 'ready' }), world.emit('system', {})) }),
  removePack: ({ world, query }) => startJob(world, 'pack.remove', 'Remove the LLM Module', {
    onDone() {
      world.ai = newAi('missing');
      Object.assign(world.logCheck.settings, { ai: false, provider: '', model: '' });
      if (query.get('conversations') === 'true') world.conversations = [];
      world.emit('system', {});
    },
  }),
  getAiSettings: ({ world }) => aiSettings(world),
  updateAiSettings({ world, body: { consent, ...body } }) {
    if (body.enabled && !body.provider) throw new MockError(422, 'invalid', 'Choose a provider first.', 'provider');
    if (body.enabled && !consent) throw new MockError(422, 'invalid', 'Confirm first that data is sent to this provider.', 'consent');
    if (body.provider !== world.ai.settings.provider) ready(world);
    setConsent(world, body.provider, 'assistant', consent);
    for (const key of Object.keys(world.ai.settings)) if (key in body) Object.assign(world.ai.settings, { [key]: body[key] }); // the real one ignores the rest, too
    world.emit('system', {});
  },
  updateAiProvider({ world, params, body }: Call) {
    ready(world);
    const { ai } = world;
    const id = params.provider!;
    if (body.api_key && body.api_key.length < 20 && id !== 'own') throw new MockError(422, 'invalid', 'This is not an API key.', 'api_key');
    if (body.base_url?.startsWith('http://') && !/^http:\/\/(10|127|192\.168)\./.test(body.base_url)) throw new MockError(422, 'invalid', 'Use https, or the IP address of a server in your own network.', 'base_url');
    const old = ai.providers[id] ?? { key: false, region: '', consents: [] };
    const moved = (body.region ?? old.region) !== old.region || (id === 'own' && (body.base_url ?? ai.base_url) !== ai.base_url);
    ai.providers[id] = { key: body.api_key === undefined ? old.key && !(moved && id === 'own') : body.api_key !== '', region: body.region ?? old.region, consents: moved ? [] : old.consents };
    if (id === 'own') Object.assign(ai, { base_url: body.base_url ?? ai.base_url, format: body.format ?? 'anthropic' });
    world.emit('system', {});
  },
  deleteAiProvider({ world, params }) {
    const { ai } = world;
    delete ai.providers[params.provider!];
    if (params.provider === 'own') Object.assign(ai, { base_url: '', format: '' });
    if (params.provider === ai.settings.provider) ai.settings.enabled = false;
    world.emit('system', {});
  },
  listConversations: ({ world }) => world.conversations.map(({ messages: _, closed: __, ...c }) => ({ ...c, ...closedBy(world, c.provider) })),
  getConversation({ world, params }) {
    const found = find(world.conversations, params.id);
    return { ...found, ...closedBy(world, found.provider) };
  },
} satisfies Record<string, Handler>;
