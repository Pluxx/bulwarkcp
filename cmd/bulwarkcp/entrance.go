package main

import (
	"context"
	"errors"
	"fmt"

	"bulwarkcp/internal/entrance"
	"bulwarkcp/internal/jobs"
)

// changeEntrance shows the secret address of the panel, or switches or replaces it.
func changeEntrance(ctx context.Context, p *panel, args []string) error {
	wanted := ""
	if len(args) == 1 {
		wanted = args[0]
	}
	secret, err := entrance.Load(ctx, p.st, p.box)
	if err != nil && wanted != "off" && wanted != "new" { // these two repair a damaged one
		return err
	}
	switch {
	case len(args) == 0:
	case wanted == "off":
		if secret, err = "", entrance.Close(ctx, p.st); err != nil {
			return err
		}
	case wanted == "new", wanted == "on" && secret == "":
		if secret, err = entrance.Renew(ctx, p.st, p.box); err != nil {
			return err
		}
	case wanted != "on":
		return errors.New("use: bulwarkcp entrance [on|off|new]")
	}
	if wanted != "" {
		if err := p.audit(ctx, "entrance", wanted); err != nil {
			return err
		}
	}
	name, err := p.st.Setting(ctx, jobs.SettingHostname)
	if err != nil {
		return err
	}
	switch {
	case secret == "":
		fmt.Println("Off: everybody whose address is allowed can see the sign-in page.")
	case name == "":
		fmt.Println("On. It counts as soon as the panel has an address of its own, see Settings, Access.")
	default:
		fmt.Println("Open the panel at this address once in each browser:")
		fmt.Printf("\n  %s\n", entrance.Address(jobs.PanelURL(name), secret))
	}
	return nil
}

// chooseEntrance keeps an address that people use already.
func chooseEntrance(ctx context.Context, p *panel, on bool) error {
	if !on {
		return entrance.Close(ctx, p.st)
	}
	secret, err := entrance.Load(ctx, p.st, p.box)
	if err != nil || secret != "" {
		return err
	}
	_, err = entrance.Renew(ctx, p.st, p.box)
	return err
}
