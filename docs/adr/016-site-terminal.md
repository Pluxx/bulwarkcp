# 016: Terminal of a site

**Decision.** An optional terminal in the browser, off by default (feature `terminal`), for one site at a time. It runs as the site's own user in
the same sandbox and with the same limits as its cron jobs. There is no terminal as root and none for the whole server.

**How it works.** The API opens a pseudo-terminal and gives the agent only its number. The agent checks that this terminal belongs to the panel,
holds it open so that the number can't pass to another one, and starts `bash` on it as a transient systemd unit. The API keeps the other end
and has the agent end the unit, with everything in it, before it closes that. When the API stops, systemd ends the unit. No helper process runs, and an open terminal costs about 5 MB.

**Put aside.** Closing or leaving a terminal asks whether it ends or goes on in the background. Those in the background are behind a button at the
top right, also after a reload, until the session ends. The API remembers the last 128 kB of output, not more, and shows them when the terminal
is opened again. Without a page it reads on and forgets, so programs never wait. Answers of the browser to old output are not sent to the shell.

**Transport.** The output is one long answer, the input goes in small requests in order. Both pass the same checks as every other call, so no
WebSocket and no library for it were needed.

**Safety.** Role developer with access to the site, a browser session (no API tokens, no AI agents) and an
identity confirmed within the last ten minutes.
Only the session that opened a terminal can use it. One in the background takes no input, and opening it again needs a confirmed identity like a
new one, because its ID is in a list. Access is checked again every 25 seconds, also in the background. Four for each person, 16 in all; one ends
after 30 minutes without use, unless it is in the background, and after 8 hours at the latest. Suspending the site ends it. The audit log has the opening, never the input.
The home folder of the shell is new each time and out of reach of the website, which could otherwise plant a `.bashrc`; so the history ends
with the terminal.

**In the browser.** xterm.js and JetBrains Mono (41 kB) load when a terminal is opened. Copying and pasting work by keyboard, mouse and button.
Control characters are removed from pasted text, and several lines need a yes when the program would run them at once. A click in the command
line moves the cursor. Ctrl+Shift+X leaves the terminal, so the keyboard is never trapped.
