package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/modules"
	"bulwarkcp/internal/store/db"
)

func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func headerOut(h modules.Header, sha256 string) apigen.ModuleHeader {
	return apigen.ModuleHeader{
		Name: h.Name, Title: h.Title, Summary: h.Summary, Version: h.Version, Author: h.Author, Recipes: append([]string{}, h.Recipes...),
		Hosts: append([]string{}, h.Hosts...), Background: &h.Background, Sha256: sha256,
	}
}

// storedHeader reads the header of a stored script. One that this version of the panel can't read still has to show up, to be removed.
func (s *Server) storedHeader(row db.Module) modules.Header {
	header, err := modules.ParseHeader(row.Script)
	if err != nil {
		s.Log.Warn("header of a module", "module", row.Name, "error", err)
		return modules.Header{Name: row.Name, Title: row.Name}
	}
	return header
}

func (s *Server) ListModules(ctx context.Context, _ apigen.ListModulesRequestObject) (apigen.ListModulesResponseObject, error) {
	rows, err := s.Store.ListModules(ctx)
	if err != nil {
		return nil, err
	}
	stacks, err := s.Store.ListStacks(ctx)
	if err != nil {
		return nil, err
	}
	used := map[string]int{}
	for _, stack := range stacks {
		set, err := jobs.StackModules(stack.Modules)
		if err != nil {
			return nil, err
		}
		for name := range set {
			used[name]++
		}
	}
	return apigen.ListModules200JSONResponse(mapAll(rows, func(row db.Module) apigen.Module {
		out := apigen.Module{Header: headerOut(s.storedHeader(row), row.Sha256), AddedAt: row.AddedAt, Stacks: used[row.Name]}
		if row.Previous != "" {
			out.PreviousVersion = s.storedHeader(db.Module{Name: row.Name, Script: row.Previous}).Version
		}
		return out
	})), nil
}

func readScript(script string) (modules.Header, error) {
	header, err := modules.ParseHeader(script)
	if err != nil {
		return header, badInput("script", "%s", sentence(err))
	}
	return header, nil
}

func (s *Server) CheckModule(ctx context.Context, in apigen.CheckModuleRequestObject) (apigen.CheckModuleResponseObject, error) {
	header, err := readScript(in.Body.Script)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListModules(ctx)
	if err != nil {
		return nil, err
	}
	out := apigen.CheckModule200JSONResponse{Header: headerOut(header, sha256Hex(in.Body.Script)), NewHosts: header.Hosts, NewRecipes: header.Recipes, NewBackground: &header.Background}
	if i := slices.IndexFunc(rows, func(m db.Module) bool { return m.Name == header.Name }); i >= 0 {
		installed := s.storedHeader(rows[i])
		out.InstalledVersion = &installed.Version
		out.NewHosts, out.NewRecipes = without(header.Hosts, installed.Hosts), without(header.Recipes, installed.Recipes)
		out.NewBackground = new(header.Background && !installed.Background)
	}
	return out, nil
}

func without(list, known []string) []string {
	return slices.DeleteFunc(append([]string{}, list...), func(v string) bool { return slices.Contains(known, v) })
}

// noteModule records what the owner agreed to.
func noteModule(ctx context.Context, header modules.Header, sha256 string) {
	note(ctx, "module", header.Name)
	note(ctx, "version", header.Version)
	note(ctx, "hosts", header.Hosts)
	note(ctx, "background", header.Background)
	note(ctx, "sha256", sha256)
}

func (s *Server) AddModule(ctx context.Context, in apigen.AddModuleRequestObject) (apigen.AddModuleResponseObject, error) {
	header, err := readScript(in.Body.Script)
	if err != nil {
		return nil, err
	}
	sha256 := sha256Hex(in.Body.Script)
	noteModule(ctx, header, sha256)
	if !equal(sha256, in.Body.Sha256) {
		return nil, problem(http.StatusConflict, "changed", "This isn't the file that was checked. Choose it again and look at what it asks for.")
	}
	ref, err := s.enqueue(ctx, jobs.ModuleAddSpec(header.Title, jobs.ModuleAddArgs{Script: in.Body.Script, Sha256: sha256}))
	return apigen.AddModule202JSONResponse(ref), err
}

func (s *Server) installedModule(ctx context.Context, name string) (db.Module, modules.Header, error) {
	row, err := s.Store.GetModule(ctx, name)
	if err != nil {
		return row, modules.Header{}, notFoundOr(err)
	}
	return row, s.storedHeader(row), nil
}

func (s *Server) RemoveModule(ctx context.Context, in apigen.RemoveModuleRequestObject) (apigen.RemoveModuleResponseObject, error) {
	row, header, err := s.installedModule(ctx, in.Module)
	if err != nil {
		return nil, err
	}
	noteModule(ctx, header, row.Sha256)
	ref, err := s.enqueue(ctx, jobs.ModuleRemoveSpec(row.Name, header.Title))
	return apigen.RemoveModule202JSONResponse(ref), err
}

func (s *Server) RevertModule(ctx context.Context, in apigen.RevertModuleRequestObject) (apigen.RevertModuleResponseObject, error) {
	row, _, err := s.installedModule(ctx, in.Module)
	if err != nil {
		return nil, err
	}
	if row.Previous == "" {
		return nil, problem(http.StatusConflict, "no_previous", "There is no earlier version of this module.")
	}
	header, err := readScript(row.Previous)
	if err != nil {
		return nil, err
	}
	sha256 := sha256Hex(row.Previous)
	noteModule(ctx, header, sha256)
	ref, err := s.enqueue(ctx, jobs.ModuleRevertSpec(header.Title, jobs.ModuleAddArgs{Script: row.Previous, Sha256: sha256}))
	return apigen.RevertModule202JSONResponse(ref), err
}
