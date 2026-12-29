import { describe, expect, test } from 'vitest';
import { handlers, type Handler } from '../../mock/handlers.ts';
import { spec } from '../../mock/server.ts';
import { newWorld } from '../../mock/world.ts';

type Schema = { $ref?: string; allOf?: Schema[]; type?: string | string[]; enum?: unknown[]; required?: string[]; properties?: Record<string, Schema>; additionalProperties?: Schema | boolean; items?: Schema; nullable?: boolean };

const schemas = spec.components.schemas as Record<string, Schema>;
const resolve = (schema: Schema): Schema => {
  if (schema.$ref) return resolve(schemas[schema.$ref.split('/').at(-1)!]!);
  if (!schema.allOf) return schema;
  const parts = schema.allOf.map(resolve);
  return { type: 'object', properties: Object.assign({}, ...parts.map((p) => p.properties)), required: parts.flatMap((p) => p.required ?? []) };
};

/** Only what the fixtures need: types, enums, required and unknown fields. */
function problems(raw: Schema, value: unknown, at: string): string[] {
  const schema = resolve(raw);
  const types = [schema.type ?? (schema.properties ? 'object' : [])].flat();
  if (value === null) return schema.nullable || types.includes('null') || !types.length ? [] : [`${at}: null`];
  if (schema.enum && !schema.enum.includes(value)) return [`${at}: ${JSON.stringify(value)} is not in the enum`];
  const type = Array.isArray(value) ? 'array' : typeof value === 'number' && Number.isInteger(value) ? 'integer' : typeof value;
  if (types.length && !types.includes(type) && !(type === 'integer' && types.includes('number'))) return [`${at}: ${type} instead of ${types.join()}`];
  if (Array.isArray(value)) return value.flatMap((item, i) => (schema.items ? problems(schema.items, item, `${at}[${i}]`) : []));
  if (type !== 'object' || (!schema.properties && !schema.additionalProperties)) return [];
  const entries = Object.entries(value as object).filter(([, v]) => v !== undefined);
  const known = schema.properties ?? {};
  const rest = schema.additionalProperties;
  return [
    ...(schema.required ?? []).filter((key) => !entries.some(([name]) => name === key)).map((key) => `${at}.${key}: missing`),
    ...entries.flatMap(([key, v]) => (known[key] ? problems(known[key], v, `${at}.${key}`) : typeof rest === 'object' ? problems(rest, v, `${at}.${key}`) : rest ? [] : [`${at}.${key}: not in the spec`])),
  ];
}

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
    if (schema) expect(problems(schema, result, id)).toEqual([]);
  });
});
