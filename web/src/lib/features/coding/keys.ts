/** The name was checked by the server, so it needs no quotes. Git hands the line to a shell, which knows "~" as the home of the workspace. */
const ssh = (name: string) => `'ssh -i ~/.ssh/project_${name} -o IdentitiesOnly=yes'`;

export const cloneCommand = (name: string) => `git clone -c core.sshCommand=${ssh(name)} git@github.com:OWNER/REPOSITORY.git`;
export const configCommand = (name: string) => `git config core.sshCommand ${ssh(name)}`;
