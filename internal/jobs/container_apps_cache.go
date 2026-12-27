package jobs

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

// appCache is what the panel knows about the cache of an app's builds. Every build can write to it, so each later one trusts all of them.
type appCache struct {
	Source string `json:"source"`          // of the builds in it, see cacheSource
	Since  int64  `json:"since"`           // release that began it
	Stale  bool   `json:"stale,omitempty"` // the next build must not use it
	Live   string `json:"live,omitempty"`  // repository that the live release stands for, see repositoryOf
}

func appCacheKey(siteID int64) string { return fmt.Sprintf("app.cache:%d", siteID) }

func loadAppCache(ctx context.Context, q *db.Queries, siteID int64) (cache appCache, err error) {
	raw, err := q.GetSetting(ctx, appCacheKey(siteID))
	if errors.Is(err, sql.ErrNoRows) {
		return cache, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &cache)
	}
	if err != nil {
		return cache, fmt.Errorf("look at the build cache of the app: %w", err)
	}
	return cache, nil
}

func (c appCache) store(ctx context.Context, q *db.Queries, siteID int64) error {
	raw, err := json.Marshal(c)
	if err == nil {
		err = q.SetSetting(ctx, db.SetSettingParams{Key: appCacheKey(siteID), Value: string(raw)})
	}
	if err != nil {
		return fmt.Errorf("note the state of the build cache: %w", err)
	}
	return nil
}

// cacheSource changes with whoever decides about the code: another repository, branch, folder, or Dockerfile of the project itself.
func cacheSource(d db.GitDeploy, config apigen.AppConfig) (string, error) {
	return hashOf(d.Repository, d.Ref, config.Folder, config.Dockerfile != "")
}

func hashOf(values ...any) (string, error) {
	raw, err := json.Marshal(values)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), err
}

func repositoryOf(d db.GitDeploy) (string, error) { return hashOf(d.Repository, d.Ref) }

// currentRepository is empty for an app without one.
func currentRepository(ctx context.Context, q *db.Queries, siteID int64) (string, error) {
	d, err := q.GetGitDeploy(ctx, siteID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("load the repository of the app: %w", err)
	}
	return repositoryOf(d)
}

// RepositoryChanged says whether somebody chose another repository or branch since the live release was built, or since somebody went back
// to it. Without a note nothing has changed.
func RepositoryChanged(ctx context.Context, q *db.Queries, siteID int64) (bool, error) {
	cache, err := loadAppCache(ctx, q, siteID)
	if err != nil || cache.Live == "" {
		return false, err
	}
	now, err := currentRepository(ctx, q, siteID)
	return now != "" && now != cache.Live, err
}

func noteRepository(ctx context.Context, q *db.Queries, siteID int64, repository string) error {
	cache, err := loadAppCache(ctx, q, siteID)
	if err != nil || cache.Live == repository {
		return err
	}
	cache.Live = repository
	return cache.store(ctx, q, siteID)
}

// openCache decides whether a build may use the cache. It is stale until a build without it has worked: one that failed may have ended
// before the server threw the old cache away.
func (w *appWork) openCache(ctx context.Context, d db.GitDeploy, config apigen.AppConfig, number int64, asked bool) (fresh bool, err error) {
	cache, err := loadAppCache(ctx, w.Store.Queries, w.site.ID)
	if err != nil {
		return false, err
	}
	source, err := cacheSource(d, config)
	if err != nil {
		return false, err
	}
	if !asked && !cache.Stale && cache.Source == source {
		return false, nil
	}
	if cache.Source != "" {
		w.Printf("This build doesn't use the cache of earlier ones, so it takes longer")
	}
	cache.Source, cache.Since, cache.Stale = source, number, true
	return true, cache.store(ctx, w.Store.Queries, w.site.ID)
}

func (w *appWork) cacheIsFresh(ctx context.Context) error {
	ctx = context.WithoutCancel(ctx)
	cache, err := loadAppCache(ctx, w.Store.Queries, w.site.ID)
	if err != nil {
		return err
	}
	cache.Stale = false
	return cache.store(ctx, w.Store.Queries, w.site.ID)
}

// distrustCache is for a release that an administrator deletes. If its build may be in the cache, so may be what is wrong with it. That also
// counts for one that failed, and for older ones than the last.
func distrustCache(ctx context.Context, q *db.Queries, release db.AppRelease) error {
	cache, err := loadAppCache(ctx, q, release.SiteID)
	if err != nil || cache.Source == "" || cache.Stale || release.ImageNumber < cache.Since {
		return err
	}
	cache.Stale = true
	return cache.store(ctx, q, release.SiteID)
}

// BuildFresh has an update that still waits build without the cache.
func BuildFresh(ctx context.Context, q *db.Queries, box *secrets.Box, jobID int64) error {
	job, err := q.GetJob(ctx, jobID)
	if err != nil {
		return fmt.Errorf("load job %d: %w", jobID, err)
	}
	var args AppReleaseArgs
	if err := box.OpenJSON(argsLabel, job.ArgsEnc, &args); err != nil {
		return fmt.Errorf("read job %d: %w", jobID, err)
	}
	args.Fresh = true
	sealed, err := box.SealJSON(argsLabel, args)
	if err == nil {
		err = q.SetJobArgs(ctx, db.SetJobArgsParams{ArgsEnc: sealed, ID: jobID})
	}
	if err != nil {
		return fmt.Errorf("change job %d: %w", jobID, err)
	}
	return nil
}
