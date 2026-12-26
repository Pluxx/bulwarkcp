package exec

var (
	AptCache = Bin{"/usr/bin/apt-cache"}
	// Updater is the copy of the command line that the agent makes before an update: the version that runs well does the
	// update, whatever the new one brings.
	Updater = Bin{"/var/lib/bulwarkcp-update/bulwarkcp"}
	// Panel is the command line. The agent itself knows nothing about the database.
	Panel = Bin{"/usr/bin/bulwarkcp"}
)
