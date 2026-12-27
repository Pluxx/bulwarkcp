import { capitalize } from '#lib/format.ts';

/** "UpdateSite" and "restart_site" become "Update site" and "Restart site"; known abbreviations keep their capitals. */
export function readable(name: string): string {
  const words = name.replace(/([a-z0-9])([A-Z])/g, '$1 $2').split(/[\s._-]+/).filter(Boolean).map((word) => (/^(ssh|dns|totp|ldb|ai|api|php)$/i.test(word) ? word.toUpperCase() : word.toLowerCase()));
  return capitalize(words.join(' '));
}
