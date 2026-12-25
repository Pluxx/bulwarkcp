# 12. systemd holds the plan for a restart of the server
An owner can restart the server from the panel, now, in some minutes or at the next occurrence of an hour. This needs a fresh confirmation and the
typed host name. It is no MCP tool, and the agent has no operation to switch the server off.

`system.reboot` runs `shutdown --reboot +N`, `system.reboot_cancel` runs `shutdown -c`. The plan is read from `/run/systemd/shutdown/scheduled`,
so the panel stores nothing, a plan made or canceled in a shell shows up, and the restart also happens while the panel is stopped. If
somebody planned to switch the server off in a shell, both operations refuse: that plan isn't the panel's to replace.

A restart must not cut off a restore, an update or a backup. The API refuses while one runs, unless forced. A job looks again two minutes before:
if important work runs, the restart moves by 15 minutes, for at most 3 hours, then it is canceled with an alert. Due backups don't start in the
minutes before a restart.

Still open: a forced restart, or one in less than 3 minutes, has no second look. Work that an owner starts in the last two minutes is cut off.

Alternative: a job that restarts the server when its time comes. It would need the panel to run and its own handling of a canceled plan.
