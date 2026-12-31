package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"

	"bulwarkcp/internal/agent/countries"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
)

// CountriesLoad keeps the present list if anything goes wrong.
func (a *Agent) CountriesLoad(ctx context.Context, _ ops.CountriesLoadIn) (out ops.CountriesLoadOut, err error) {
	unlock, err := a.locks.lock(ctx, "countries")
	if err != nil {
		return out, err
	}
	defer unlock()
	var data []byte
	err = fetchRegistry(ctx, func(r io.Reader) (err error) {
		data, out.Networks, err = countryList(r)
		return err
	})
	if err != nil {
		return ops.CountriesLoadOut{}, err
	}
	// Written also if nothing changed, because its time says how old the list is.
	if err := fsx.WriteFile(countries.Path, data, 0o644, 0); err != nil {
		return ops.CountriesLoadOut{}, fmt.Errorf("save the list of countries: %w", err)
	}
	return out, nil
}

func countryList(r io.Reader) (data []byte, networks int, err error) {
	var list countries.List
	err = readRegistry(r, func(country, family, start, size string) error {
		network, err := registryRange(family, start, size)
		if err != nil {
			return err
		}
		if list.Add(country, network.from, network.to); list.Full() {
			return errors.New("the list of the registries has more networks than there can be")
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return list.Encode()
}

func (a *Agent) CountriesForget(ctx context.Context, _ ops.CountriesForgetIn) (out ops.CountriesForgetOut, err error) {
	unlock, err := a.locks.lock(ctx, "countries")
	if err != nil {
		return out, err
	}
	defer unlock()
	if err := ignoreMissing(os.Remove(countries.Path)); err != nil {
		return out, fmt.Errorf("delete the list of countries: %w", err)
	}
	return out, nil
}

func (a *Agent) CountriesFind(_ context.Context, in ops.CountriesFindIn) (ops.CountriesFindOut, error) {
	codes, err := findCountries(countries.Path, in.Addresses)
	return ops.CountriesFindOut{Codes: codes}, err
}

func findCountries(path string, addresses []string) ([]string, error) {
	codes := make([]string, len(addresses))
	list, err := countries.Open(path)
	if errors.Is(err, countries.ErrNotLoaded) {
		return codes, nil
	}
	if err != nil {
		return nil, err
	}
	defer list.Close()
	for i, text := range addresses {
		address, err := netip.ParseAddr(text)
		if err != nil {
			return nil, err
		}
		if codes[i], err = list.Find(address); err != nil {
			return nil, err
		}
	}
	return codes, nil
}
