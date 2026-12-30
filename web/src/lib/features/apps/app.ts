import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import type { EnvRow } from '#lib/features/docker/EnvFields.svelte';
import { serviceNames } from '#lib/features/docker/stack.ts';
import { isRepository } from '#lib/features/sites/builds.ts';
import { joinCommand, splitCommand } from '#lib/features/sites/draft.ts';
import { messages } from '#lib/i18n/index.ts';
import { keys } from '#lib/keys.ts';

export type App = Schemas['App'];
export type AppDetails = Schemas['AppDetails'];
export type AppConfig = Schemas['AppConfig'];
export type Release = Schemas['AppRelease'];
type Command = keyof Schemas['AppCommands'];

export const appsOptions = () => ({ queryKey: keys.containerApps, queryFn: () => ok(api.GET('/container-apps')) });
/** Only for sites that say `container_app`. */
export const appOptions = (siteId: number) => ({ queryKey: keys.sites.sub(siteId, 'app'), queryFn: () => ok(api.GET('/sites/{site_id}/container-app', { params: { path: { site_id: siteId } } })) });
export const appGitOptions = (siteId: number) => ({ queryKey: keys.sites.sub(siteId, 'git'), queryFn: () => ok(api.GET('/sites/{site_id}/git', { params: { path: { site_id: siteId } } })) });

const t = messages('apps.words', {
  new: 'Not started yet', working: 'In progress', active: 'Running', live: 'Running now', ready: 'Ready to go back to',
  image: 'Enter an image with a tag or a digest, such as ghcr.io/me/app:1.4.', repository: 'Enter an address such as git@github.com:you/shop.git.', ref: 'Enter a branch or tag.', range: 'Enter a whole number from {min} to {max}.',
  health: 'Enter a path such as /health.', inside: 'Enter a path inside the repository.', program: 'Enter the folder of the program, such as ./cmd/server.', password: 'Enter the password or token that belongs to this user name.', user: 'Enter the user name that belongs to this password.',
  volume: 'A volume needs a name of lowercase letters, digits and hyphens, and a path such as /data.', volumeTwice: 'Each volume needs a name and a path of its own.', variable: 'A name has only letters, digits and _, and doesn’t start with a digit.', variableTwice: 'Each variable can be there only once.',
});
/** Word and sign for the state of an app or of a release. */
export const stateOf = (state: App['state'] | Release['state']): { state: string; label?: string } =>
  state === 'new' ? { state: 'pending', label: t('new') } : state === 'working' ? { state: 'starting', label: t('working') } : state === 'active' || state === 'live' ? { state: 'active', label: t(state) } : state === 'ready' ? { state: 'none', label: t('ready') } : { state };

/** Twelve characters, as Docker shows them. */
export const shortDigest = (digest: string) => digest.replace(/^sha256:/, '').slice(0, 12);
/** Commit or tag, as in the version of an app. An image known only by its digest shows that. */
export function versionOf({ commit, image, digest, image_id }: Pick<Release, 'commit' | 'image' | 'digest' | 'image_id'>): string {
  if (commit) return commit.slice(0, 8);
  const tag = /:([\w][\w.-]*)$/.exec(image.split('@')[0]!)?.[1];
  return tag ?? shortDigest(digest || image_id);
}
/** People who aren't admins don't get the settings, but they see the container. */
export const hasDatabase = ({ app, config, containers }: Pick<AppDetails, 'app' | 'config' | 'containers'>) => config.database || serviceNames({ name: app.name, containers }).includes('database');

/** The settings as the form holds them: commands as one line each, and nothing of a stored secret but its name. */
export type AppDraft = {
  config: Omit<AppConfig, 'commands'>; commands: Record<Command, string>; env: EnvRow[]; registry_password: string;
  /** Stored with the site, not with the app. */
  repository: string; ref: string;
};
/** An app to be created, with its site. */
export type NewApp = { app: AppDraft; domains: string; /** Undefined until somebody types one. */ name?: string; certificate: boolean; /** Builds only once the Git host has the deploy key. */ keyFirst: boolean };
/** A deploy key works only over SSH. */
export const usesKey = (repository: string) => !/^https:/i.test(repository.trim());
export const newAppDraft = (): AppDraft => ({
  config: {
    source: 'image', image: '', registry_user: '', folder: '', dockerfile: '', package: '', port: 8080, health_path: '/health', volumes: [], limits: { memory_mb: 512, cpu_percent: 100, tasks: 256 },
    build: { minutes: 15, memory_mb: 2048 }, database: false, read_only: true, upload_mb: 64, streaming: false,
  },
  commands: { start: '', migrate: '', backup: '', restore: '' }, env: [], registry_password: '', repository: '', ref: 'main',
});
export function draftOf({ config: { commands, ...config }, env }: Pick<AppDetails, 'config' | 'env'>, git?: Pick<Schemas['GitDeploy'], 'repository' | 'ref'>): AppDraft {
  const line = (name: Command) => joinCommand(commands[name]);
  return {
    config, commands: { start: line('start'), migrate: line('migrate'), backup: line('backup'), restore: line('restore') },
    env: env.map((name) => ({ name, value: '', stored: true })), registry_password: '', repository: git?.repository ?? '', ref: git?.ref || 'main',
  };
}

/** What belongs to the other source is left out. */
export function inputOf({ config, commands, env, registry_password }: AppDraft): Schemas['AppInput'] {
  const git = config.source === 'git';
  const text = (value: string, wanted: boolean) => (wanted ? value.trim() : '');
  return {
    config: {
      ...config, image: text(config.image, !git), registry_user: text(config.registry_user, !git), folder: text(config.folder, git), dockerfile: text(config.dockerfile, git), package: text(config.package, git), health_path: config.health_path.trim(),
      volumes: config.volumes.map(({ name, path }) => ({ name: name.trim(), path: path.trim() })),
      commands: { start: splitCommand(commands.start), migrate: splitCommand(commands.migrate), backup: splitCommand(commands.backup), restore: splitCommand(commands.restore) },
    },
    env: env.filter(({ name }) => name).map(({ name, value }) => ({ name, value })),
    ...(!git && registry_password && { registry_password }),
  };
}

// The same rules as in internal/agent/validate, which decides.
const IMAGE = /^(?:[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?(?::\d{1,5})?\/)?[a-z0-9]+(?:[._-]+[a-z0-9]+)*(?:\/[a-z0-9]+(?:[._-]+[a-z0-9]+)*)*(?::\w[\w.-]{0,127}(?:@sha256:[0-9a-f]{64})?|@sha256:[0-9a-f]{64})$/;
const PROGRAM = /^\.(?:\/\w[\w.-]*)*$/;
const isInside = (path: string) => !path || (!path.startsWith('/') && path.split('/').every((part) => part && part !== '.' && part !== '..'));
const twice = (list: readonly string[]) => new Set(list).size < list.length;

export const RANGES = { port: [1, 65_535], upload_mb: [1, 10_240], 'build.minutes': [1, 55], 'build.memory_mb': [512, 16_384], limits: [64, 262_144] } as const;
export const FIELDS = [...Object.keys(RANGES), 'image', 'registry_user', 'registry_password', 'repository', 'ref', 'health_path', 'folder', 'dockerfile', 'package', 'volumes', 'env', 'commands.start', 'commands.migrate', 'commands.backup', 'commands.restore'];
/** The field of the form that a name of the server belongs to: "config.volumes.0.path" is shown at the volumes. */
export function fieldOf(name: string): string {
  const own = name.replace(/^config\./, '');
  return FIELDS.find((field) => own === field || own.startsWith(`${field}.`)) ?? name;
}

export function problemsOf({ config, commands: _, env, registry_password, repository, ref }: AppDraft, passwordStored = false): Record<string, string | false> {
  const git = config.source === 'git';
  const outside = (field: keyof typeof RANGES, value: number | null) => {
    const [min, max] = RANGES[field];
    return !(Number.isInteger(value) && value! >= min && value! <= max) && t('range', { min, max });
  };
  const volumes = config.volumes.map(({ name, path }) => [name.trim(), path.trim()] as const);
  const names = env.map(({ name }) => name).filter(Boolean);
  return {
    ...(git
      ? {
          repository: !isRepository(repository.trim()) && t('repository'), ref: !/^[A-Za-z0-9][\w./-]*$/.test(ref.trim()) && t('ref'),
          folder: !isInside(config.folder.trim()) && t('inside'), dockerfile: !isInside(config.dockerfile.trim()) && t('inside'), package: config.package.trim() !== '' && !PROGRAM.test(config.package.trim()) && t('program'),
          'build.minutes': outside('build.minutes', config.build.minutes), 'build.memory_mb': outside('build.memory_mb', config.build.memory_mb),
        }
      : {
          image: !IMAGE.test(config.image.trim()) && t('image'),
          registry_user: Boolean(registry_password) && !config.registry_user.trim() && t('user'), registry_password: config.registry_user.trim() !== '' && !registry_password && !passwordStored && t('password'),
        }),
    port: outside('port', config.port), upload_mb: outside('upload_mb', config.upload_mb), limits: outside('limits', config.limits.memory_mb),
    health_path: !/^\/[A-Za-z0-9._~/%+@-]*$/.test(config.health_path.trim()) && t('health'),
    volumes: volumes.some(([name, path]) => !/^[a-z0-9][a-z0-9-]{0,23}$/.test(name) || !/^(?:\/[\w.-]+)+$/.test(path) || path.split('/').includes('..')) ? t('volume') : (twice(volumes.map(([name]) => name)) || twice(volumes.map(([, path]) => path))) && t('volumeTwice'),
    env: names.some((name) => !/^[A-Za-z_]\w*$/.test(name)) ? t('variable') : twice(names) && t('variableTwice'),
  };
}
