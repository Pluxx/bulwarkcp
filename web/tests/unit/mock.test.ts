import { describe, expect, test } from 'vitest';
import { problems, type Schema } from '../../mock/contract.ts';
import { handlers, type Handler } from '../../mock/handlers.ts';
import { spec } from '../../mock/server.ts';
import { newWorld } from '../../mock/world.ts';

const reads = Object.values(spec.paths).flatMap((path) => (path.get ? [path.get] : [])).filter((op) => !['streamEvents', 'streamTerminal', 'streamConsole'].includes(op.operationId));

describe('fixtures', () => {
  test('every handler belongs to an operation', () => {
    const known = Object.values(spec.paths).flatMap((path) => Object.values(path).map((op) => op.operationId));
    expect(Object.keys(handlers).filter((id) => !known.includes(id))).toEqual([]);
  });

  test.each(reads.map((op) => [op.operationId, op] as const))('%s answers like the spec', (id, operation) => {
    const handler = handlers[id as keyof typeof handlers] as Handler | undefined;
    expect(handler, 'no fixture').toBeDefined();
    const world = newWorld({ apps: 'ready' });
    const first = { listChangeSets: 1 } as Record<string, number>;
    const result = handler!({ world, params: { id: id === 'getJob' ? '41' : String(first[id] ?? 1), site_id: ['getApp', 'getAppLogs'].includes(id) ? '9' : '1' }, query: new URLSearchParams({ path: '', domain: 'example.com' }), body: undefined });
    const content = operation.responses['200']?.content ?? {};
    const schema = content['application/json']?.schema as Schema | undefined;
    if (schema) expect(problems(spec.components.schemas, schema, result, id)).toEqual([]);
  });
});
