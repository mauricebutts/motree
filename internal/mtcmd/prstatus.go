package mtcmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mauricebutts/motree/internal/ghutil"
	"github.com/mauricebutts/motree/internal/state"
)

// PRFetcher looks up the PR for one worktree. ghutil.GH satisfies it; tests
// pass a fake.
type PRFetcher interface {
	PRView(dir, prNumber string) (pr ghutil.PR, found bool, err error)
}

// prCacheMaxAge is how old a cached PR lookup may get before a refresh
// asks gh again.
const prCacheMaxAge = 60 * time.Second

// prEntry is one worktree's cached PR lookup. Found is false when gh said
// the branch has no PR, which is cached too so it isn't re-asked every
// refresh.
type prEntry struct {
	Found     bool      `json:"found"`
	PR        ghutil.PR `json:"pr"`
	FetchedAt int64     `json:"fetched_at"`
}

// prCache maps a worktree path to its cached PR lookup.
type prCache map[string]prEntry

// prCachePath sits next to the state file, like statusfile.Dir, so a
// MOTREE_STATE_FILE override moves it too.
func prCachePath() string {
	return state.StateFilePath() + "-prs.json"
}

// loadPRCache reads the cache, returning an empty one if it's missing or
// unreadable: PR status is decoration, never worth failing a picker over.
func loadPRCache() prCache {
	c := prCache{}
	data, err := os.ReadFile(prCachePath())
	if err != nil {
		return c
	}
	_ = json.Unmarshal(data, &c)
	return c
}

// save writes the cache via temp file + rename, so a concurrent
// `mt __mt_rows` never reads a half-written file.
func (c prCache) save() error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	path := prCachePath()
	tmp := fmt.Sprintf("%s.tmp.%d", path, time.Now().UnixNano())
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// RefreshPRs asks f for the PR of every tracked worktree whose cached
// lookup is older than maxAge, in parallel, then saves the cache. Entries
// for worktrees no longer tracked are dropped. A failed lookup keeps the
// previous entry (if any) rather than erasing it.
func RefreshPRs(f PRFetcher, sessions []state.Session, maxAge time.Duration, now time.Time) error {
	old := loadPRCache()
	next := prCache{}
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, sess := range sessions {
		for _, repo := range sess.Repos {
			if e, ok := old[repo.WorktreePath]; ok {
				next[repo.WorktreePath] = e
				if now.Sub(time.Unix(e.FetchedAt, 0)) < maxAge {
					continue
				}
			}
			if _, err := os.Stat(repo.WorktreePath); err != nil {
				continue
			}
			wg.Add(1)
			go func(repo state.Repo) {
				defer wg.Done()
				pr, found, err := f.PRView(repo.WorktreePath, repo.PRNumber)
				if err != nil {
					return
				}
				mu.Lock()
				next[repo.WorktreePath] = prEntry{Found: found, PR: pr, FetchedAt: now.Unix()}
				mu.Unlock()
			}(repo)
		}
	}
	wg.Wait()

	return next.save()
}

// startPRRefresher refreshes the PR cache right away and then every
// prCacheMaxAge until ctx is cancelled, so the 1s row reloads pick up
// fresh PR status without each one calling gh. The returned wait blocks
// until the goroutine exits. A nil f (gh not installed) does nothing.
func startPRRefresher(ctx context.Context, f PRFetcher, sessions []state.Session) (wait func()) {
	done := make(chan struct{})
	if f == nil {
		close(done)
		return func() { <-done }
	}
	go func() {
		defer close(done)
		ticker := time.NewTicker(prCacheMaxAge)
		defer ticker.Stop()
		for {
			_ = RefreshPRs(f, sessions, prCacheMaxAge, time.Now())
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { <-done }
}

// ANSI colors for each PR state, roughly matching GitHub's own.
const (
	ansiReset   = "\x1b[0m"
	ansiGreen   = "\x1b[32m"
	ansiRed     = "\x1b[31m"
	ansiMagenta = "\x1b[35m"
	ansiGray    = "\x1b[90m"
	ansiYellow  = "\x1b[33m"
)

// prStateLabel returns the display word and color for pr.
func prStateLabel(pr ghutil.PR) (word, color string) {
	switch {
	case pr.State == "MERGED":
		return "merged", ansiMagenta
	case pr.State == "CLOSED":
		return "closed", ansiRed
	case pr.IsDraft:
		return "draft", ansiGray
	case pr.State == "OPEN":
		return "open", ansiGreen
	default:
		return strings.ToLower(pr.State), ""
	}
}

// PRSegment renders the colored "[#12 open]" tags for every repo in repos
// that has a cached PR, joined by spaces. found is false when none do.
//
// When the tagged PRs span more than one repo, each tag also names its repo
// by short name (see repoShortNames): "[#12 closed RA] [#200 open DS]".
func PRSegment(repos []state.Repo, cache prCache) (segment string, found bool) {
	var tagged []state.Repo
	repoSet := map[string]bool{}
	for _, repo := range repos {
		if e, ok := cache[repo.WorktreePath]; ok && e.Found {
			tagged = append(tagged, repo)
			repoSet[repo.RepoPath] = true
		}
	}

	var short map[string]string
	if len(repoSet) > 1 {
		paths := make([]string, 0, len(repoSet))
		for p := range repoSet {
			paths = append(paths, p)
		}
		short = repoShortNames(paths)
	}

	var tags []string
	for _, repo := range tagged {
		e := cache[repo.WorktreePath]
		word, color := prStateLabel(e.PR)
		tag := fmt.Sprintf("[#%d %s]", e.PR.Number, word)
		if short != nil {
			tag = fmt.Sprintf("[#%d %s %s]", e.PR.Number, word, short[repo.RepoPath])
		}
		if color != "" {
			tag = color + tag + ansiReset
		}
		tags = append(tags, tag)
	}
	if len(tags) == 0 {
		return "", false
	}
	return strings.Join(tags, " "), true
}
