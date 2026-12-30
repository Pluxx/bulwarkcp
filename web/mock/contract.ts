/** Compares what pages send and what fixtures answer with the spec, so that neither drifts away from the real API unnoticed. */
export type Schema = { $ref?: string; allOf?: Schema[]; type?: string | string[]; enum?: unknown[]; required?: string[]; properties?: Record<string, Schema>; additionalProperties?: Schema | boolean; items?: Schema; nullable?: boolean };

type Schemas = Record<string, Schema>;
const resolve = (schemas: Schemas, schema: Schema): Schema => {
  if (schema.$ref) return resolve(schemas, schemas[schema.$ref.split('/').at(-1)!]!);
  if (!schema.allOf) return schema;
  const parts = schema.allOf.map((part) => resolve(schemas, part));
  return { type: 'object', properties: Object.assign({}, ...parts.map((p) => p.properties)), required: parts.flatMap((p) => p.required ?? []) };
};

/** Only what the fixtures need: types, enums, required and unknown fields. */
export function problems(schemas: Schemas, raw: Schema, value: unknown, at: string): string[] {
  const schema = resolve(schemas, raw);
  const types = [schema.type ?? (schema.properties ? 'object' : [])].flat();
  if (value === null) return schema.nullable || types.includes('null') || !types.length ? [] : [`${at}: null`];
  if (schema.enum && !schema.enum.includes(value)) return [`${at}: ${JSON.stringify(value)} is not in the enum`];
  const type = Array.isArray(value) ? 'array' : typeof value === 'number' && Number.isInteger(value) ? 'integer' : typeof value;
  if (types.length && !types.includes(type) && !(type === 'integer' && types.includes('number'))) return [`${at}: ${type} instead of ${types.join()}`];
  if (Array.isArray(value)) return value.flatMap((item, i) => (schema.items ? problems(schemas, schema.items, item, `${at}[${i}]`) : []));
  if (type !== 'object' || (!schema.properties && !schema.additionalProperties)) return [];
  const entries = Object.entries(value as object).filter(([, v]) => v !== undefined);
  const known = schema.properties ?? {};
  const rest = schema.additionalProperties;
  return [
    ...(schema.required ?? []).filter((key) => !entries.some(([name]) => name === key)).map((key) => `${at}.${key}: missing`),
    ...entries.flatMap(([key, v]) => (known[key] ? problems(schemas, known[key], v, `${at}.${key}`) : typeof rest === 'object' ? problems(schemas, rest, v, `${at}.${key}`) : rest ? [] : [`${at}.${key}: not in the spec`])),
  ];
}
