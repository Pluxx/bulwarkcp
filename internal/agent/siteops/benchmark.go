package siteops

import "strings"

// BenchmarkSandbox lists the systemd properties of the service that runs YABS and the programs it downloads: a user that exists only
// for this run, the internet but not this server's network, and the first to go when memory runs out.
func BenchmarkSandbox(resolvers []string) []string {
	return append([]string{
		"DynamicUser=yes",
		"Group=" + FetchGroup,
		"TemporaryFileSystem=/srv:ro",
		"IPAddressDeny=" + closedNetworks(),
		"IPAddressAllow=" + strings.Join(resolvers, " "),
		"RuntimeMaxSec=3500",
		"MemoryMax=75%",
		"OOMScoreAdjust=1000",
		"TasksMax=1024",
		"LimitFSIZE=4G", // the test file has 2 GB
	}, isolation...)
}
