/** Terminal colours mean nothing in the panel. */
export const plain = (line: string) => line.replace(/\u001b\[[0-9;]*[A-Za-z]/g, '');

export function severity(line: string): 'error' | 'warning' | undefined {
  const text = plain(line); // a colour code ends in a letter, right before the word
  return /\b(error|fatal|crit|failed)\b/i.test(text) ? 'error' : /\bwarn(ing)?\b/i.test(text) ? 'warning' : undefined;
}

/** A request that the web server answered with an error. */
const failedRequest = /" [45]\d\d /;

/** What to explain if nothing is selected: the last errors, or the end of the log if there are none. */
export function lastErrors(lines: readonly string[], count = 40): string {
  const errors = lines.filter((line) => severity(line) === 'error' || failedRequest.test(line));
  return (errors.length ? errors : lines).slice(-count).map(plain).join('\n');
}
