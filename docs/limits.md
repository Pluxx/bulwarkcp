# Known limits
- The benchmark measures the disk of `/var/tmp`. Sites on a disk of their own may be faster or slower (ADR 020).
- A program of the benchmark can write at most 4 GB to one file, but there is no limit for all its files together. A broken or manipulated download
  could fill the disk until the run ends, after an hour at most.
- A site can occupy a free port and so keep an app or database of another site from starting (ADR 008).
- Whoever knows an e-mail address can keep browsers the panel doesn't know yet from signing in to it with a password, by guessing on and on.
  Known browsers, passkeys and the SSH tunnel aren't affected. A count per address would let an attacker with many addresses guess faster.
- The filter for secrets in AI requests misses very short passwords and ones in plain sentences.
- The assistant's answers were never tried with a real Anthropic key, only with a stand-in for it. A server of your own counts as free, so the budget doesn't limit it.
  Tried with Ollama and a very small model (qwen3 1.7b): it works, but its drafts can be wrong ("every night" became Monday to Friday). Use a larger one.
- An app connected to an agent has to be connected again if the agent is paused while the app renews its access.
- When an AI suggests a value for an environment variable, the person who approves it sees that value.
- Node.js, Composer and WP-CLI are updated with a button, not by themselves.
- FrankenPHP comes from a repository run by one person; WordPress offers only weak checksums (ADR 010, 011).
- A site that stops or starts slowly can hold back other changes of nginx for about 90 seconds.
- Not supported: GitLab signing tokens, Bitbucket Data Center.
- After sshd moves to another port, the firewall keeps the previous one open until the rules are confirmed again, so that nobody is locked out.
- If the page's own frame can't be loaded, SvelteKit's plain error page stays empty, because Trusted Types block it.
- Translations were made by an AI model and not yet read by native speakers. Alerts by email and chat, the setup in the terminal and output
  of commands stay in English (ADR 015), and so do errors of single nginx rules, of policies for agents and of the root agent, and log lines
  that start with a name.
- The terminal of a site forgets its history and home folder when it closes, on purpose (ADR 016). A folder that the website can write to
  stays risky: a program started there may read settings that the website planted.
- SSH for sites opens a shell only: no `ssh host command`, no rsync and no VS Code. Its keys belong to the site, so remove those of a person who
  leaves (ADR 022).
- Countries go by where a network is registered; a VPN gets around the block (ADR 014).
- The storage limit of a customer stops uploads and new sites, but SFTP and the sites themselves can write past it; an hourly check then alerts
  the owner (ADR 023).
- Backups cover sites and their databases, not Docker stacks and not the panel itself.
- Through an SSH tunnel LDB opens on localhost:8444 or 127.0.0.1:8444 only, so two servers can't be tunnelled at once with LDB on both.
- A page cache can't know that a page differs by language, device or address unless the site says so. An answer without an end can fill the disk for
  up to 2 minutes; a proxy's target isn't stopped at all (ADR 027).
- Never tried: arm64, FrankenPHP with Laravel, a real mail provider, real DNS providers, and Google Drive and OneDrive with a real account (only
  with stand-ins).
- Scheduled commands that were missed while the server was off aren't made up. A site can't have daemons of its own, such as queue workers,
  except as a Node.js app or a Docker stack.
- A PHP update that is set back reopens the holes it closed (ADR 013).
