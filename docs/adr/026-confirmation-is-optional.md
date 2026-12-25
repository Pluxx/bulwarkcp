# 026: Confirming risky actions is a choice

**Decision.** The installer asks, and Settings, Access offers, whether the panel asks for the second factor again before risky actions when the last confirmation is older
than 10 minutes. It is on by default (`--confirm-actions=false` for the installer). Off, a signed-in browser is enough. The setting counts for the whole server.

**Always asked:** a second factor removed or reset, new recovery codes, passkeys, the password, API tokens, accounts invited, changed or deleted, AI agents and their access, and the address, allowed networks and required second factor of the panel. With these somebody
at an open browser could keep access for good or make themselves an owner.

**The price.** Off, anybody at an unlocked computer, or with a stolen session, can delete sites, read database passwords and open terminals. Dialogs that name what
is deleted stay in any case. AI agents still can't use actions that are marked for confirmation.
