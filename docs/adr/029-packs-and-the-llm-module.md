# 29. Optional packages, and the LLM Module as the first one

**A pack** is a Debian package of ours, `bulwarkcp-pack-<name>`, with a version of its own. An owner installs, updates and removes it under
System, Components. Without it nothing of it is on the server. Only packs from the panel's signed repository, or a file that root installs by
`bulwarkcp pack install`. No packs of others: a package is root at the moment it is installed.

**The LLM Module (`llm`)** holds everything that talks to a language model: Anthropic, Google Gemini, OpenAI, Mistral, DeepSeek and a server of one's
own. Providers, models, prices, prompts and notices change often, so they get updates without a panel release. The panel's own programs lose the
Anthropic SDK and shrink.

| In the panel (core) | In the pack |
|---|---|
| tools, approvals, policies, masking, budget, conversations, the page of the assistant | one model call: provider's request, stream, errors, tokens and price |
| counting in the logs and judging by rules (ADR 28); works without the pack | the prompts of the log check and the report summary |
| rules of the assistant, and the prompts of drafts, which belong to the panel's forms | |
| sealed keys, consent for each provider, the sentence that says which data a feature sends | list of providers and models, what each does with the data |

What decides stays in the core, what only talks goes into the pack. A pack can't read the database, the keys or the files of sites.

**Process.** systemd listens on `/run/bulwarkcp/pack-llm.sock` (0600 for the panel's user, in a folder that others can't enter) and starts one confined
process for each connection, at most 8, each as a user of its own, so that one can't read the key of another. Between calls nothing runs. The agent writes both units when it installs a pack, because the confined program must not set its own limits: `DynamicUser`, no
capabilities, no file of the server but the pack, certificates and what names need, 64 MB without swap, one processor, no loopback, private or
link-local addresses and none of this server, except the resolver and the address of the own server. The pack ends itself after 5 minutes, systemd 10
seconds later, so that a request can still say what it cost. systemd filters addresses, not ports: the resolver and the own server are open on all
ports. If the resolver runs on 127.0.0.1 itself, or the own server on this one, so are the programs that listen there, each with its own sign-in. Only the metadata service of clouds, which
can have the address of the resolver and asks for no password, is closed by a rule of nftables for every user that systemd makes up. The units are written anew when the agent starts, and with each installation, upgrade and change of settings; a change of the DNS servers or
addresses in between counts from the next one.
Standard error goes nowhere, since systemd would send it into the socket, and there are no core dumps, because they would hold the key.

**Protocol 1** (`internal/packs/protocol`). JSON lines, one request and its answers for each connection. A line has at most 3 MB: a history may have
1 MB, and tools, results and the new messages come on top.
- `hello` answers name, version, protocol, providers and models. No key, no network.
- `step`: provider, model, key, system text, tools, history, and a question or the results of tools. Answers `text` and `note` while it runs, then
  `done` with the calls of tools (both sides refuse one that wasn't offered), the tokens, the price and the messages to append. The panel runs the
  tools and asks for the next step. History belongs to one provider and is opaque, so a conversation can't change its provider. After a failed step nothing is appended; its results go along with the next
  question, or the panel drops everything since the last one.
- `fill`: one answer in the shape of a JSON schema. The pack checks the shape for every provider and asks once more. For the log check and the summary the
  panel sends only the data; the table of the log check has numbers and fixed words, and the pack refuses anything else.
- `fail`: a code, a sentence for people and what was used. The provider's own words are never passed on.
- An answer has at most 2 MB of text, notes and arguments. More is `too_long`, with the price until then.
- A request that may have reached the provider is never sent a second time. Without an answer its price is estimated, rather too high than too low.
- To cancel, the panel closes its sending side. The pack stops and still says what the request cost, so leaving early doesn't get around the budget.

The panel treats every answer as untrusted input: known fields, limits, `redact.Clean`, plain text. The key goes over the socket only.

**Install, update, remove** by the agent: `pack.list`, `pack.install {name, version}`, `pack.remove`. Checksum from the signed index, then a look into the
package before dpkg sees it: no maintainer scripts, triggers, configuration files, links or special modes, nothing outside
`/usr/lib/bulwarkcp/packs/<name>` and its documentation. The field `Bulwarkcp-Protocol` in its control file lets the agent choose a version that fits
from the index. apt never upgrades a pack by itself (a pin), because it would skip that look. Then `hello`; if it fails, the previous file comes back. An older version is refused while a newer one is installed, but not after a removal: an earlier
version of the panel may need it, and it is signed and confined as well. The protocol number decides what
fits together. A panel update never waits for a pack: one that no longer fits is paused with an alert. Removing deletes keys, consent and
settings first and the package after them, so an interrupted removal leaves no key behind and can be repeated. After a rollback the version before the
module writes its own settings again (`ai.consent` is never empty then); on the next update they replace the key and all consents of their provider,
so what was taken back there stays taken back. It never sees the history of newer conversations, which has another name in the stored JSON.
Conversations stay readable unless the owner deletes them with it.

**Left out until a second pack needs it:** settings pages drawn from a manifest (the pages are part of the panel, shown only with the pack), JavaScript,
tables or permanent processes of packs, automatic updates of packs.

**Google** is asked through `generateContent`, although Google recommends its Interactions API for new projects: it keeps no conversation, and its
history is a plain list of messages. Only the pack changes when that ends.

**Other models at Anthropic.** For the models of the list, except Claude Haiku, the module lets Anthropic's servers give a request that the chosen model
declines for safety reasons to another Claude model that Anthropic picks (`fallbacks: default`). The data stays with the same company, but another
model answers, for about an hour also the next questions of that conversation. Each attempt is booked at its own model's price, an unlisted one at the
dearest. Models entered by hand don't get this. The pages for consent have to say it.

**Data protection.** Consent is given for each provider and purpose (assistant, log check). Another region, or another address of an own server, needs a new one. A
conversation goes on only with the provider, region, address, format and model it began with, and stays readable otherwise. Consent names the company, the country, training and storage as far as the provider states it.
What isn't documented is said to be unknown. Nothing is preselected.
