package server

import (
	"os"

	"bulwarkcp/internal/sftplink"
)

// sftpAddressVar: the target as the panel writes it, for the helper that restic starts.
const sftpAddressVar = "SFTP_TARGET"

func init() { Helpers["sftp"] = sftpHelper }

// sftpHelper is what restic starts instead of ssh, in the same sealed unit. So the password and keys are only in the environment.
func sftpHelper([]string) error {
	ctx, stop := helperContext()
	defer stop()
	return sftplink.New().Run(ctx, os.Getenv(sftpAddressVar), os.Getenv, os.Stdin, os.Stdout)
}
