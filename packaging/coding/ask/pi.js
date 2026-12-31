// Gives Pi the functions that read a project, when another agent asks it. Pi takes servers only from its home folder or from an extension.
export default function (pi) {
  pi.registerMcpServer('bcp_project', {
    command: '/usr/lib/bulwarkcp/coding/bcp-ask',
    args: ['files'],
    env: { BCP_ASK_FOLDER: process.env.BCP_ASK_FOLDER ?? '' },
    exposure: 'direct',
  });
}
