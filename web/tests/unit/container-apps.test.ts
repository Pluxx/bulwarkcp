import { describe, expect, test } from 'vitest';
import { draftOf, fieldOf, hasDatabase, inputOf, newAppDraft, problemsOf, versionOf, type AppDraft } from '../../src/lib/features/apps/app.ts';

const digest = `sha256:${'a1'.repeat(32)}`;
const wrong = (change: (draft: AppDraft) => void, stored = false) => {
  const draft = newAppDraft();
  draft.config.image = 'ghcr.io/me/app:1.4';
  change(draft);
  return Object.entries(problemsOf(draft, stored)).filter(([, problem]) => problem).map(([field]) => field);
};

describe('apps in containers', () => {
  test('an image needs a tag or a digest', () => {
    const bad = (image: string) => wrong((draft) => (draft.config.image = image)).length > 0;
    expect(['nginx:1.29', 'registry.example.com:5000/team/app:v1', `me/app@${digest}`, `ghcr.io/me/app:1.4@${digest}`].filter(bad)).toEqual([]);
    expect(['', 'nginx', 'ghcr.io/me/app', 'Me/app:1', 'http://ghcr.io/a:1', 'me/app:1 --privileged', 'me/../app:1'].filter((image) => !bad(image))).toEqual([]);
  });

  test('only the chosen source is checked and sent', () => {
    const git = (draft: AppDraft) => Object.assign(draft, { config: { ...draft.config, source: 'git', image: 'left over' }, repository: 'git@github.com:me/app.git' });
    expect(wrong(git)).toEqual([]);
    expect(wrong((draft) => (git(draft), Object.assign(draft.config, { folder: '../x', package: 'cmd/server' })))).toEqual(['folder', 'package']);
    const draft = newAppDraft();
    git(draft);
    draft.registry_password = 'secret';
    draft.commands.migrate = '/app migrate "to the top"';
    expect(inputOf(draft)).toMatchObject({ config: { image: '', commands: { start: [], migrate: ['/app', 'migrate', 'to the top'] } } });
    expect(inputOf(draft).registry_password).toBeUndefined();
  });

  test('volumes, variables and the sign-in of a registry', () => {
    expect(wrong((draft) => (draft.config.volumes = [{ name: 'data', path: 'data' }]))).toEqual(['volumes']);
    expect(wrong((draft) => (draft.config.volumes = [{ name: 'a', path: '/data' }, { name: 'b', path: '/data' }]))).toEqual(['volumes']);
    expect(wrong((draft) => (draft.env = [{ name: '1A', value: '', stored: false }]))).toEqual(['env']);
    expect(wrong((draft) => (draft.config.registry_user = 'bot'))).toEqual(['registry_password']);
    expect(wrong((draft) => (draft.config.registry_user = 'bot'), true)).toEqual([]);
  });

  test('settings survive the form', () => {
    const { config } = inputOf({ ...newAppDraft(), commands: { start: 'serve --name "my app"', migrate: '', backup: '', restore: '' } });
    const draft = draftOf({ config, env: ['TOKEN'] });
    expect(inputOf(draft)).toEqual({ config, env: [{ name: 'TOKEN', value: '' }] });
  });

  test('errors of the server find their field', () => {
    expect(['config.image', 'config.volumes.0.path', 'env.2.name', 'config.limits.memory_mb', 'other'].map(fieldOf)).toEqual(['image', 'volumes', 'env', 'limits', 'other']);
  });

  test('the version is the commit, the tag or the digest', () => {
    const release = { commit: '', image: '', digest: '', image_id: '' };
    expect(versionOf({ ...release, commit: '8c1f04ae5b7d2e93' })).toBe('8c1f04ae');
    expect(versionOf({ ...release, image: 'registry.example.com:5000/app:2.3' })).toBe('2.3');
    expect(versionOf({ ...release, image: `registry.example.com:5000/app@${digest}`, digest })).toBe('a1a1a1a1a1a1');
  });

  test('people who are not admins learn of the database from its container', () => {
    const { config } = inputOf(newAppDraft());
    const app = { site_id: 1, stack_id: 1, name: 'orders', domain: '', source: 'git' as const, version: '', state: 'active' as const, release: 1 };
    const container = (name: string) => ({ id: name, name, image: '', state: 'running', status: '' });
    expect([hasDatabase({ app, config, containers: [container('orders-app-1')] }), hasDatabase({ app, config, containers: [container('orders-app-1'), container('orders-database-1')] })]).toEqual([false, true]);
  });
});
