package mtcmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mauricebutts/motree/internal/ghutil"
	"github.com/mauricebutts/motree/internal/state"
)

type fakePRs struct {
	mu    sync.Mutex
	calls []string
	resp  map[string]ghutil.PR // by worktree path; missing = no PR
	err   error
}

func (f *fakePRs) PRView(dir, prNumber string) (ghutil.PR, bool, error) {
	f.mu.Lock()
	f.calls = append(f.calls, dir+"|"+prNumber)
	f.mu.Unlock()
	if f.err != nil {
		return ghutil.PR{}, false, f.err
	}
	pr, ok := f.resp[dir]
	return pr, ok, nil
}

// prTestSessions makes two real worktree dirs (RefreshPRs skips missing
// ones) in one session.
func prTestSessions(t *testing.T) (sessions []state.Session, wtA, wtB string) {
	t.Helper()
	t.Setenv("MOTREE_STATE_FILE", filepath.Join(t.TempDir(), ".motree"))
	dir := t.TempDir()
	wtA, wtB = filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, p := range []string{wtA, wtB} {
		if err := os.Mkdir(p, 0755); err != nil {
			t.Fatal(err)
		}
	}
	sessions = []state.Session{{Name: "s", Repos: []state.Repo{
		{RepoPath: "/r/a", WorktreePath: wtA},
		{RepoPath: "/r/b", WorktreePath: wtB, PRNumber: "9"},
	}}}
	return sessions, wtA, wtB
}

func TestRefreshPRs_CachesResultsAndPassesPRNumber(t *testing.T) {
	sessions, wtA, wtB := prTestSessions(t)
	f := &fakePRs{resp: map[string]ghutil.PR{wtB: {Number: 9, State: "MERGED"}}}

	if err := RefreshPRs(f, sessions, time.Minute, time.Now()); err != nil {
		t.Fatal(err)
	}

	c := loadPRCache()
	if e := c[wtA]; e.Found {
		t.Errorf("wtA entry = %+v, want cached not-found", e)
	}
	if e := c[wtB]; !e.Found || e.PR.Number != 9 {
		t.Errorf("wtB entry = %+v, want PR #9", e)
	}
	joined := strings.Join(f.calls, ",")
	if !strings.Contains(joined, wtB+"|9") || !strings.Contains(joined, wtA+"|") {
		t.Errorf("calls = %v", f.calls)
	}
}

func TestRefreshPRs_FreshEntriesSkipGh(t *testing.T) {
	sessions, _, _ := prTestSessions(t)
	now := time.Now()
	f := &fakePRs{}
	_ = RefreshPRs(f, sessions, time.Minute, now)
	f.calls = nil

	_ = RefreshPRs(f, sessions, time.Minute, now.Add(30*time.Second))
	if len(f.calls) != 0 {
		t.Errorf("calls = %v, want none while fresh", f.calls)
	}
	_ = RefreshPRs(f, sessions, time.Minute, now.Add(2*time.Minute))
	if len(f.calls) != 2 {
		t.Errorf("calls = %v, want 2 once stale", f.calls)
	}
}

func TestRefreshPRs_FailureKeepsPreviousEntry(t *testing.T) {
	sessions, _, wtB := prTestSessions(t)
	now := time.Now()
	_ = RefreshPRs(&fakePRs{resp: map[string]ghutil.PR{wtB: {Number: 9, State: "OPEN"}}}, sessions, time.Minute, now)

	_ = RefreshPRs(&fakePRs{err: errors.New("offline")}, sessions, time.Minute, now.Add(2*time.Minute))
	if e := loadPRCache()[wtB]; !e.Found || e.PR.Number != 9 {
		t.Errorf("wtB entry = %+v, want previous PR kept", e)
	}
}

func TestPRSegment_ColorsEachState(t *testing.T) {
	repos := []state.Repo{{WorktreePath: "/1"}, {WorktreePath: "/2"}, {WorktreePath: "/3"}, {WorktreePath: "/4"}, {WorktreePath: "/5"}}
	c := prCache{
		"/1": {Found: true, PR: ghutil.PR{Number: 1, State: "OPEN"}},
		"/2": {Found: true, PR: ghutil.PR{Number: 2, State: "OPEN", IsDraft: true}},
		"/3": {Found: true, PR: ghutil.PR{Number: 3, State: "MERGED"}},
		"/4": {Found: true, PR: ghutil.PR{Number: 4, State: "CLOSED"}},
		"/5": {Found: false},
	}
	got, found := PRSegment(repos, c)
	want := ansiGreen + "[#1 open]" + ansiReset + " " +
		ansiGray + "[#2 draft]" + ansiReset + " " +
		ansiMagenta + "[#3 merged]" + ansiReset + " " +
		ansiRed + "[#4 closed]" + ansiReset
	if !found || got != want {
		t.Errorf("PRSegment = %q, want %q", got, want)
	}
}

func TestPRSegment_NoPRs_NotFound(t *testing.T) {
	if seg, found := PRSegment([]state.Repo{{WorktreePath: "/x"}}, prCache{}); found || seg != "" {
		t.Errorf("PRSegment = %q, %v", seg, found)
	}
}

func TestPRSegment_MultiRepo_AddsShortNames(t *testing.T) {
	repos := []state.Repo{
		{RepoPath: "/w/referral_assistant", WorktreePath: "/1"},
		{RepoPath: "/w/devops-systems", WorktreePath: "/2"},
	}
	c := prCache{
		"/1": {Found: true, PR: ghutil.PR{Number: 12, State: "CLOSED"}},
		"/2": {Found: true, PR: ghutil.PR{Number: 200, State: "OPEN"}},
	}
	got, _ := PRSegment(repos, c)
	want := ansiRed + "[#12 closed RA]" + ansiReset + " " + ansiGreen + "[#200 open DS]" + ansiReset
	if got != want {
		t.Errorf("PRSegment = %q, want %q", got, want)
	}
}

func TestPRSegment_OnlyOneRepoHasPR_StaysPlain(t *testing.T) {
	repos := []state.Repo{
		{RepoPath: "/w/referral_assistant", WorktreePath: "/1"},
		{RepoPath: "/w/devops-systems", WorktreePath: "/2"},
	}
	c := prCache{"/1": {Found: true, PR: ghutil.PR{Number: 12, State: "CLOSED"}}, "/2": {Found: false}}
	got, _ := PRSegment(repos, c)
	if want := ansiRed + "[#12 closed]" + ansiReset; got != want {
		t.Errorf("PRSegment = %q, want %q", got, want)
	}
}

func TestRenderRows_IncludesCachedPRSegment(t *testing.T) {
	sessions, _, wtB := prTestSessions(t)
	_ = RefreshPRs(&fakePRs{resp: map[string]ghutil.PR{wtB: {Number: 9, State: "MERGED"}}}, sessions, time.Minute, time.Now())

	rows := RenderRows(&state.State{Sessions: sessions})
	if !strings.Contains(rows[0], "(a,b) "+ansiMagenta+"[#9 merged]"+ansiReset+"\t") {
		t.Errorf("row = %q, want PR tag right after the repos (no description segment, since the session has none)", rows[0])
	}
}
