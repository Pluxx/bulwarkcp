# 026: Confirming risky actions is a choice

**Decision.** The installer asks, and Settings, Access offers, whether the panel asks for the second factor again before risky actions when the last confirmation is older
than 10 minutes. It is on by default (`--confirm-actions=false` for the installer). Off, a signed-in browser is enough. The setting counts for the whole server.

**Always asked:** a second factor removed or reset, new recovery codes, passkeys, the password, API tokens, every added SSH or SFTP key, accounts invited, changed or deleted, AI agents and their access, and the address, allowed networks and required second factor of the panel. With these somebody
at an open browser could keep access for good or make themselves an owner.

**The price.** Off, anybody at an unlocked computer, or with a stolen session, can delete sites, read database passwords and open terminals. Dialogs that name what
is deleted stay in any case. AI agents still can't use actions that are marked for confirmation.

**A new Compose file counts as reading passwords.** It can print the stored variables, so changing the text of a stack that keeps some asks like showing them does; when an AI proposes it, whoever approves has to pass that check, whatever the policy or an earlier approval allows.

**So does every program that an AI writes.** It runs with the variables of the site and can print them in a form that no mask recognizes. These always wait for a person who passes that check, and can't be allowed for an hour: a new or changed scheduled command, another command or kind of a site, a new site with a command, and variables that make an interpreter load something, such as `NODE_OPTIONS`. Running an unchanged command, deploying from the stored repository and all other settings of a site follow the policy.

**The second factor at sign-in is a choice too.** The installer asks (`--second-factor=false`), and Settings, General offers it. It is required by default. Off, nobody has to
set one up: the password signs in and also confirms what always asks. Every account can still add a passkey or an authenticator app, and is then asked for it.
The price: a stolen or reused password alone opens the panel, and with it the whole server. The Security page keeps saying how many accounts have none, as a warning.
