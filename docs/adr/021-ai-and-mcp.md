# 21. How AI models read and change things

**Changes name only what changes.** Models see masked addresses and emails. When they sent a whole site back, the masks ended up in the live config.
So for `x-mcp-partial` operations they send only the changed fields, the panel merges them into the stored state, and a mask in new text is refused.
- Masks are stable: one address has the same label in every answer (`[ip-1a2b3c4d]`), so a model can connect log lines, but can't tell who it is.
- A person sees the merged difference before approving. The digest ties the decision to exactly that.

**Two ways in for apps.** Over SSH, `bulwarkcp mcp --agent <name>` passes messages on and makes its own tokens for an hour; no port has to be open.
Over the web, OAuth 2.1 with PKCE: an app is known by the https address of its description, an owner picks the agent, and the token renews itself.
Dynamic registration is left out, because anyone could fill the database with it.

**Money instead of tokens.** The budget is in US dollars a month, since cached and written tokens differ in price up to a hundredfold. A server of
your own counts as free.

**Off until chosen:** the assistant, agents, reading files of sites, the summary in the report, a server of your own. Files with secrets are never offered.

**Rejected:** a shell or a "run command" tool, letting models see whole addresses (personal data, not needed for a diagnosis), and tools that send
something out, because a manipulated log line could then steal data.
