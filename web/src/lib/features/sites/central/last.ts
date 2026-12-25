const KEY = 'bcp.site';

/** The site somebody worked with last in this browser, for the pages that ask for a site first. */
export function lastSite(): number | undefined {
  try {
    return Number(localStorage.getItem(KEY)) || undefined;
  } catch {
    return undefined; // storage is blocked
  }
}
export function rememberSite(id: number): void {
  try {
    localStorage.setItem(KEY, String(id));
  } catch {
    // Then the first site comes up next time.
  }
}
/** Where to start: the last site, if it is still there for this person. */
export const firstSite = <T extends { id: number }>(sites: readonly T[], last: number | undefined): T | undefined => sites.find(({ id }) => id === last) ?? sites[0];
