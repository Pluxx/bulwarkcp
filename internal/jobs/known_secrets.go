package jobs

import (
	"cmp"
	"encoding/json"
	"slices"

	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

// AdminPassword returns the password of the app administrator that a job was started with. Finished jobs have forgotten it.
func AdminPassword(box *secrets.Box, job db.Job) (string, error) {
	if len(job.ArgsEnc) == 0 || !slices.Contains([]string{"site.create", "site.wordpress", "site.app"}, job.Kind) {
		return "", nil
	}
	raw, err := box.Open(argsLabel, job.ArgsEnc)
	if err != nil {
		return "", err
	}
	var args struct {
		WordPress WordPress `json:"wordpress"`
		Setup     AppSetup  `json:"setup"`
	}
	err = json.Unmarshal(raw, &args)
	return cmp.Or(args.WordPress.Password, args.Setup.Password), err
}
