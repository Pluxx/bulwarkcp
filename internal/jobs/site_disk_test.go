package jobs

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSizeAfterJob(t *testing.T) {
	r, agent := newRun(t)
	site, other := newSite(t, r, "shop"), newSite(t, r, "gone")
	agent.on("site.disk", func(in map[string]any) (any, error) {
		if in["name"] == "gone" {
			return nil, errors.New("no folder")
		}
		return map[string]any{"bytes": 4096}, nil
	})
	agent.on("file.extract", func(map[string]any) (any, error) { return map[string]any{}, nil })
	size := func(id int64) int64 {
		s, err := r.Store.GetSite(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return s.DiskBytes
	}
	if _, err := Enqueue(t.Context(), r.Store.Queries, r.Box, Spec{Kind: "file.extract", Title: "unzip", Lock: SiteLock(site.ID), SiteID: &site.ID, Args: FileArgs{SiteID: site.ID, Path: "a.zip"}}); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- (&Worker{Deps: r.Deps}).Run(ctx, make(chan struct{})) }()
	for range 500 {
		if size(site.ID) != 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := size(site.ID); got != 4096 {
		t.Fatalf("after unpacking: %d", got)
	}
	// One site that can't be measured doesn't keep the others from it.
	third := newSite(t, r, "zoo")
	if err := measureAll(t.Context(), r, struct{}{}); err != nil || size(third.ID) != 4096 || size(other.ID) != 0 {
		t.Fatalf("%v, %d, %d", err, size(third.ID), size(other.ID))
	}
}
