// Copies web/build to internal/webui/dist, where the Go binary embeds it. The .gitkeep stays, so Go also compiles without a build.
import { cpSync, readdirSync, rmSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const from = fileURLToPath(new URL('../build/', import.meta.url));
const to = fileURLToPath(new URL('../../internal/webui/dist/', import.meta.url));
for (const name of readdirSync(to)) if (name !== '.gitkeep') rmSync(join(to, name), { recursive: true });
// Language packs only as gzip, which every browser reads: that is a third of a pack in all three forms, and most servers use few of them.
cpSync(from, to, { recursive: true, filter: (file) => !/\/assets\/[a-z]{2}\.[^/]+\.json(\.br)?$/.test(file) });
