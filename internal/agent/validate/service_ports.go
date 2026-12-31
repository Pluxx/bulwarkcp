package validate

import "slices"

// Loopback ports of the panel itself and of CrowdSec. CrowdSec's own default is 8080, which people's apps use.
const (
	PanelPort    = 8443
	LDBPort      = 844 // sites can't open ports below 1024, and nginx doesn't start while somebody else holds one of its ports
	CrowdSecPort = 17422
	// ReviewPort is where OpenCode talks to itself during a review, at an address of its own on the loopback interface.
	ReviewPort = 17423
	ReviewHost = "127.77.0.1"
)

// ServicePort belongs to a program of the server, installed or not, and never to a site or stack: whoever listens there
// first would keep the program from starting.
type ServicePort struct {
	Port  int
	Owner string
	// Closed ports refuse every connection of a site or stack.
	Closed bool
}

// ServicePorts is the only list of them.
var ServicePorts = []ServicePort{
	{3306, "MariaDB", false}, {5432, "PostgreSQL", false},
	{PanelPort, "the panel", true}, {LDBPort, "LDB", true}, {CrowdSecPort, "CrowdSec", true}, {ReviewPort, "the reviewer", true},
}

// ServicePortIn finds the first of them in a range that includes both ends.
func ServicePortIn(first, last int) (ServicePort, bool) {
	i := slices.IndexFunc(ServicePorts, func(s ServicePort) bool { return first <= s.Port && s.Port <= last })
	if i < 0 {
		return ServicePort{}, false
	}
	return ServicePorts[i], true
}
