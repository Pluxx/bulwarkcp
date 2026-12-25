export type EnvLine = { name: string; value: string };

export const isEnvName = (name: string) => /^[A-Za-z_][A-Za-z0-9_]{0,127}$/.test(name);

/**
 * Reads "NAME=value" lines as in a .env file: blank lines and # comments are skipped, "export " and one pair of quotes
 * around the value are dropped. `bad` is the number of the first line that is no variable, `twice` a repeated name.
 */
export function parseEnv(text: string): { variables: EnvLine[]; bad?: number; twice?: string } {
  const variables: EnvLine[] = [];
  for (const [index, raw] of text.split(/\r?\n/).entries()) {
    const line = raw.trim();
    if (!line || line.startsWith('#')) continue;
    const [, name = '', rest = ''] = /^(?:export\s+)?([^=\s]+)\s*=(.*)$/.exec(line) ?? [];
    if (!isEnvName(name)) return { variables, bad: index + 1 };
    if (variables.some((one) => one.name === name)) return { variables, twice: name };
    const value = rest.trim();
    variables.push({ name, value: /^(["'])(.*)\1$/.exec(value)?.[2] ?? value });
  }
  return { variables };
}
