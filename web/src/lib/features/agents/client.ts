/** Where agents connect, and the entry most clients take in their list of servers. */
export const mcpAddress = () => `${location.origin}/api/mcp`;
const entry = (server: object) => JSON.stringify({ mcpServers: { bulwarkcp: server } }, null, 2);
export const clientConfig = (token = '<token>') => entry({ type: 'http', url: mcpAddress(), headers: { Authorization: `Bearer ${token}` } });

/** SSH joins the words with spaces and hands them to a shell on the server. */
const word = (text: string) => (/^[\w.-]+$/.test(text) ? text : `'${text.replaceAll("'", `'\\''`)}'`);
/** For apps on a computer that may sign in to the server as root: no token and no open port. */
export const sshConfig = (agent: string, host = location.hostname) => entry({ command: 'ssh', args: [`root@${host}`, 'bulwarkcp', 'mcp', '--agent', word(agent)] });
