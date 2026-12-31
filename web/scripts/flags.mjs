// The flags of country-flag-icons: each one a file that a page loads only when it shows it. They aren't compressed, because most have less than 700 bytes.
import { cpSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const source = fileURLToPath(new URL('../node_modules/country-flag-icons/', import.meta.url));
const { version } = JSON.parse(readFileSync(`${source}package.json`, 'utf8'));
/** Browsers keep the files for a year, so the version is in the address. */
export const flagsPath = `/_app/immutable/flags-${version}`;
/** @param {string} code */
export const flagFile = (code) => `${source}3x2/${code}.svg`;
/** Without those of regions, such as GB-WLS. @param {string} build */
export const copyFlags = (build) => cpSync(`${source}3x2`, build + flagsPath, { recursive: true, filter: (file) => !/\.\w+$/.test(file) || /\/[A-Z]{2}\.svg$/.test(file) });
