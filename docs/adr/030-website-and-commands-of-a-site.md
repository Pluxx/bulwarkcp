# 30. A website and the other commands of its site don't trust each other

**Problem.** The website, scheduled commands, deploys and the panel's file helpers of a site run as the same Linux user. An attacker who takes over the
website may be able to write only to a few folders. Without more rules they could get further through the other programs: by planting settings that
a deploy reads, or by reaching the files of a running helper.

**Home folder.** Scheduled commands and deploys have their home in `/srv/sites/<site>/home`. Composer, npm and Git read settings there that can name
code to run, so it must not be `tmp`, where the website writes. The website's own sandbox doesn't offer the folder for writing.
Files that people kept in `tmp` for this (`auth.json`, `.npmrc`) have to be moved by hand: the panel can't know who wrote them.

**One harmless capability.** Linux lets a process look into another one of the same user through `/proc/<pid>/root`, unless the other holds a capability
that the first one lacks. Every command outside the website gets `CAP_BLOCK_SUSPEND`, which allows nothing but keeping the computer awake.
The agent's own helpers get `CAP_WAKE_ALARM` instead, so commands of a site can't look into them either.
The agent starts them through a small stage of its own binary that changes the user after the start: a site that stops the process while it still is a
fork of the agent would stop the whole agent. A separate user
for commands would do the same, but then the website couldn't change what a deploy wrote.

**Paths in nginx.** A rewrite in a snippet could lead a request out of the document root with `..`. The panel refuses rewrites whose result it can't prove to be
clean, and `$bcp_outside` in front of each root turns any path that still has `.` or `..` into one below `/dev/null`.

**After an update of the panel** the job `site.refresh` renders all sites anew, one after another, because such rules help only once the files of the sites have
them. A site that can't be rendered goes on as before, with an alert.
