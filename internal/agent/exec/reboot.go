package exec

// Shutdown is systemd's own. The agent uses it only with --reboot and -c.
var Shutdown = Bin{"/usr/sbin/shutdown"}
