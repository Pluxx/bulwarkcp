// Command bulwarkcp-mail lets sites send mail without the password of the provider, see ADR 033. A site calls it by the name sendmail. For each
// message systemd starts it once more, with "receive" and the password, outside of what the site can reach. The agent uses "test".
package main

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"bulwarkcp/internal/sitemail"
)

func main() {
	signal.Ignore(syscall.SIGPIPE) // a side that has left is an error of the write
	if filepath.Base(os.Args[0]) == "sendmail" {
		os.Exit(sitemail.Front(os.Args[1:], os.Stdin, os.Stderr))
	}
	var err error
	switch {
	case len(os.Args) == 2 && os.Args[1] == "receive":
		err = sitemail.Receive(os.Stdin)
	case len(os.Args) == 2 && os.Args[1] == "test":
		err = sitemail.Test(os.Stdin, os.Stdout)
	default:
		fmt.Fprintln(os.Stderr, "Programs of a site call this as sendmail, see "+sitemail.Sendmail)
		os.Exit(64)
	}
	if err != nil {
		os.Exit(1)
	}
}
