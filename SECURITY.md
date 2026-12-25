# Security

Please report problems privately to the maintainer, not in a public issue. A contact address will be added before the first release.

## Model
- The web process has no privileges. A break-in there can only call typed operations of the root agent, which checks every value again and
  builds all configuration itself. It accepts no commands, paths or config text to run as root. It can still do what the panel can do
  (create, change and delete sites), so this limits a break-in, it doesn't make it harmless.
- Each site and each Docker stack has its own Linux user, limits and sandbox. Work inside a site's folder runs as that user.
- The panel listens on the loopback address until an owner publishes it under a hostname for chosen networks.
- A second factor is required unless the owner switches that off (ADR 026). Changes to sign-in data and accounts always ask again; for other risky actions the owner decides (ADR 026). Sessions are bound to a strict cookie and a CSRF token.
- Wrong passwords lock an account for strangers only: a browser that signed in before (a sealed cookie, 180 days) and a tunnel have a
  lock and a limit of their own, so nobody who knows an email address can keep its owner out. Addresses without an account lock the same way.
- After ten wrong codes behind the right password the lock grows up to a day, and an alert goes out. Disabling an account deletes its sessions,
  API tokens and connected apps.
- Stored secrets are encrypted with a key that only root and the panel's processes can read. Root can read everything.
- The LLM Module is a package of its own. Each call runs in a process with its own user, without rights, files of the server or access to local networks, and ends with
  the call. It sees the key and the text of that call, nothing else (ADR 029).
- AI agents get a limited set of tools. Changes wait for a person's approval, and tool output is masked.

## Not covered
Someone with root, a kernel hole, and mistakes in hosted applications beyond their own site. There has been no external audit yet.
