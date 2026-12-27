package render

const (
	// ProbeTag marks the lines in which nginx names an address that searches for holes.
	ProbeTag = "bulwarkcp_probe"
	// ProbesPath is included by every server of nginx. It exists only while somebody reads these lines.
	ProbesPath    = ConfigDir + "nginx/probes.conf"
	ProbesInclude = "# Managed by BulwarkCP; changes are overwritten.\n" +
		"access_log syslog:server=unix:/dev/log,nohostname,tag=" + ProbeTag + " " + ProbeTag + " if=$bcp_probe;\n"
)
