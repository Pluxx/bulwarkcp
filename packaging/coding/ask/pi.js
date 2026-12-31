// Gives Pi the functions that read a project, when another agent asks it. The part of Pi that knows such servers would also start those of
// the person, so this asks ours directly.
import { spawnSync } from 'node:child_process';

function ask(method, params) {
  const request = JSON.stringify({ jsonrpc: '2.0', id: 1, method, params });
  const { stdout } = spawnSync('/usr/lib/bulwarkcp/coding/bcp-ask', ['--files'], { input: `${request}\n`, encoding: 'utf8', maxBuffer: 8 << 20 });
  if (!stdout) throw new Error('The files of the project can not be read.');
  return JSON.parse(stdout).result;
}

export default function (pi) {
  for (const { name, description, inputSchema } of ask('tools/list').tools) {
    pi.registerTool({
      name: `bcp_project_${name}`,
      label: name,
      description,
      parameters: inputSchema,
      async execute(_id, values) {
        const { content, isError } = ask('tools/call', { name, arguments: values });
        if (isError) throw new Error(content[0].text);
        return { content, details: {} };
      },
    });
  }
}
