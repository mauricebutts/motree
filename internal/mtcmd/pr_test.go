package mtcmd

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mauricebutts/motree/internal/executil"
	"github.com/mauricebutts/motree/internal/ghutil"
)

// forceGhAvailable overrides ghutil.LookPath so ghutil.Available() returns
// true for the duration of the test, deterministically — independent of
// whether gh actually happens to be installed on whatever machine runs
// `go test`.
func forceGhAvailable(t *testing.T) {
	t.Helper()
	orig := ghutil.LookPath
	ghutil.LookPath = func(file string) (string, error) { return "/usr/bin/" + file, nil }
	t.Cleanup(func() { ghutil.LookPath = orig })
}

// forceGhUnavailable overrides ghutil.LookPath so ghutil.Available()
// returns false for the duration of the test, deterministically.
func forceGhUnavailable(t *testing.T) {
	t.Helper()
	orig := ghutil.LookPath
	ghutil.LookPath = func(file string) (string, error) { return "", errors.New("executable file not found in $PATH") }
	t.Cleanup(func() { ghutil.LookPath = orig })
}

// captureStdout runs fn with os.Stdout redirected, returning whatever it
// wrote.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	defer func() { os.Stdout = orig }()

	fn()

	w.Close()
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	return string(out)
}

func TestPR_NonNumericArg_ReturnsError(t *testing.T) {
	gitRunner := &executil.FakeRunner{}
	tmuxRunner := &executil.FakeRunner{}
	ghRunner := &executil.FakeRunner{}
	d := newDeps(gitRunner, tmuxRunner)
	gh := ghutil.GH{Runner: ghRunner}

	err := PR(d, gh, "12abc", "", "/tmp/whatever", false, 1)
	if err == nil {
		t.Fatalf("PR returned nil error, want an error — PR number must be numeric only")
	}

	if len(gitRunner.Calls) != 0 || len(tmuxRunner.Calls) != 0 || len(ghRunner.Calls) != 0 {
		t.Errorf("Calls: git=%+v tmux=%+v gh=%+v, want none", gitRunner.Calls, tmuxRunner.Calls, ghRunner.Calls)
	}
}

func TestPR_GhNotAvailable_ReturnsError(t *testing.T) {
	forceGhUnavailable(t)

	gitRunner := &executil.FakeRunner{}
	tmuxRunner := &executil.FakeRunner{}
	ghRunner := &executil.FakeRunner{}
	d := newDeps(gitRunner, tmuxRunner)
	gh := ghutil.GH{Runner: ghRunner}

	err := PR(d, gh, "42", "", "/tmp/whatever", false, 1)
	if err == nil {
		t.Fatalf("PR returned nil error, want an error — gh is not on PATH")
	}

	if len(gitRunner.Calls) != 0 || len(tmuxRunner.Calls) != 0 || len(ghRunner.Calls) != 0 {
		t.Errorf("Calls: git=%+v tmux=%+v gh=%+v, want none", gitRunner.Calls, tmuxRunner.Calls, ghRunner.Calls)
	}
}

func TestPR_NotInsideGitRepo_ReturnsExactErrorText(t *testing.T) {
	forceGhAvailable(t)
	gitRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Err: errors.New("not a git repo")},
		},
	}
	tmuxRunner := &executil.FakeRunner{}
	ghRunner := &executil.FakeRunner{}
	d := newDeps(gitRunner, tmuxRunner)
	gh := ghutil.GH{Runner: ghRunner}

	err := PR(d, gh, "42", "", "/tmp/not-a-repo", false, 1)
	if err == nil {
		t.Fatalf("PR returned nil error, want %q", "motree: not inside a git repo")
	}
	if err.Error() != "motree: not inside a git repo" {
		t.Errorf("PR error = %q, want %q", err.Error(), "motree: not inside a git repo")
	}

	if len(ghRunner.Calls) != 0 {
		t.Errorf("gh Calls = %+v, want none", ghRunner.Calls)
	}
	if len(d.State.Sessions) != 0 {
		t.Errorf("State.Sessions = %+v, want none", d.State.Sessions)
	}
}

// assertPRLookupOnly checks that PR stopped right after the gh lookup:
// nothing printed to stdout, no worktree prune/add, no gh checkout, no
// tmux, no state row, and no directory left on disk.
func assertPRLookupOnly(t *testing.T, out string, d *Deps, gitRunner, tmuxRunner, ghRunner *executil.FakeRunner, repoRoot, prNumber string) {
	t.Helper()

	if out != "" {
		t.Errorf("stdout = %q, want nothing — the failure belongs on stderr via main's \"mt: %%v\"", out)
	}
	if len(ghRunner.Calls) != 1 {
		t.Errorf("gh Calls = %+v, want exactly 1 (the PRHeadRef lookup)", ghRunner.Calls)
	}
	wantGitCalls := []executil.Call{
		{Name: "git", Args: []string{"-C", repoRoot, "rev-parse", "--show-toplevel"}},
	}
	if !reflect.DeepEqual(gitRunner.Calls, wantGitCalls) {
		t.Errorf("git Calls = %+v, want %+v (no worktree prune/add)", gitRunner.Calls, wantGitCalls)
	}
	if len(tmuxRunner.Calls) != 0 {
		t.Errorf("tmux Calls = %+v, want none", tmuxRunner.Calls)
	}
	if len(d.State.Sessions) != 0 {
		t.Errorf("State.Sessions = %+v, want none", d.State.Sessions)
	}
	worktreePath := filepath.Join(repoRoot, ".claude", "worktrees", "pr-"+prNumber)
	if _, statErr := os.Stat(worktreePath); !os.IsNotExist(statErr) {
		t.Errorf("worktreePath %q unexpectedly exists", worktreePath)
	}
}

// A failing gh lookup must reach the user verbatim. gh reports a missing
// PR and a repo it can't see (wrong account, un-authorized SSO) with the
// same exit code and only different stderr, so mt printing its own
// blanket "no pr found" actively misdiagnosed the second case.
func TestPR_GhLookupFails_SurfacesGhStderrAndCreatesNothing(t *testing.T) {
	forceGhAvailable(t)
	repoRoot := t.TempDir()
	prNumber := "420"

	gitRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Stdout: repoRoot + "\n"}, // rev-parse --show-toplevel
		},
	}
	tmuxRunner := &executil.FakeRunner{}
	ghRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{
				Stderr: "GraphQL: Could not resolve to a Repository with the name 'acme/widgets'. (repository)\n",
				Err:    errors.New("exit status 1"),
			},
		},
	}
	d := newDeps(gitRunner, tmuxRunner)
	gh := ghutil.GH{Runner: ghRunner}

	var err error
	out := captureStdout(t, func() {
		err = PR(d, gh, prNumber, "", repoRoot, false, 1)
	})

	want := "gh pr view 420 failed: GraphQL: Could not resolve to a Repository with the name 'acme/widgets'. (repository)"
	if err == nil || err.Error() != want {
		t.Fatalf("PR error = %v, want %q", err, want)
	}
	assertPRLookupOnly(t, out, d, gitRunner, tmuxRunner, ghRunner, repoRoot, prNumber)
}

// gh exiting 0 but printing nothing leaves us with no branch to check
// out, so PR must still refuse rather than build a worktree around an
// empty head ref.
func TestPR_EmptyHeadRef_ReturnsErrorAndCreatesNothing(t *testing.T) {
	forceGhAvailable(t)
	repoRoot := t.TempDir()
	prNumber := "42"

	gitRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Stdout: repoRoot + "\n"}, // rev-parse --show-toplevel
		},
	}
	tmuxRunner := &executil.FakeRunner{}
	ghRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Stdout: ""}, // gh pr view ... --jq .headRefName -> empty, exit 0
		},
	}
	d := newDeps(gitRunner, tmuxRunner)
	gh := ghutil.GH{Runner: ghRunner}

	var err error
	out := captureStdout(t, func() {
		err = PR(d, gh, prNumber, "", repoRoot, false, 1)
	})

	want := "gh reported no head branch for PR 42"
	if err == nil || err.Error() != want {
		t.Fatalf("PR error = %v, want %q", err, want)
	}
	assertPRLookupOnly(t, out, d, gitRunner, tmuxRunner, ghRunner, repoRoot, prNumber)
}

func TestPR_HappyPath_DetachedWorktreeThenGhCheckout(t *testing.T) {
	forceGhAvailable(t)
	setClaudeHome(t)
	repoRoot := t.TempDir()
	prNumber := "42"
	name := "pr-" + prNumber
	worktreePath := filepath.Join(repoRoot, ".claude", "worktrees", name)
	repoName := filepath.Base(repoRoot)

	gitRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Stdout: repoRoot + "\n"}, // rev-parse --show-toplevel
			{},                        // worktree prune
			{},                        // worktree add --detach
		},
	}
	tmuxRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Err: errors.New("no server running")}, // list-sessions -> FindSessionID = ""
			{Stdout: "$1\n"},                       // new-session -> sessionID
			{},                                     // split-window -h
			{},                                     // split-window -v
			{},                                     // send-keys nvim
			{},                                     // send-keys claude
			{},                                     // attach-session
		},
	}
	ghRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Stdout: "feature-branch\n"}, // gh pr view ... -> head ref
			{},                           // gh pr checkout
		},
	}
	d := newDeps(gitRunner, tmuxRunner)
	gh := ghutil.GH{Runner: ghRunner}

	if err := PR(d, gh, prNumber, "", repoRoot, false, 7); err != nil {
		t.Fatalf("PR returned error: %v", err)
	}

	wantGitCalls := []executil.Call{
		{Name: "git", Args: []string{"-C", repoRoot, "rev-parse", "--show-toplevel"}},
		{Name: "git", Args: []string{"-C", repoRoot, "worktree", "prune"}},
		{Name: "git", Args: []string{"-C", repoRoot, "worktree", "add", "--detach", worktreePath}},
	}
	if !reflect.DeepEqual(gitRunner.Calls, wantGitCalls) {
		t.Errorf("git Calls = %+v, want %+v (no fetch-origin call — pr has no base branch to fetch)", gitRunner.Calls, wantGitCalls)
	}

	wantGhCalls := []executil.Call{
		{Name: "sh", Args: []string{"-c", "cd " + "'" + repoRoot + "'" + " && 'gh' 'pr' 'view' '" + prNumber + "' '--json' 'headRefName' '--jq' '.headRefName'"}},
		{Name: "sh", Args: []string{"-c", "cd " + "'" + worktreePath + "'" + " && 'gh' 'pr' 'checkout' '" + prNumber + "'"}},
	}
	if !reflect.DeepEqual(ghRunner.Calls, wantGhCalls) {
		t.Errorf("gh Calls = %+v, want %+v (PRHeadRef lookup, then Checkout, in that order)", ghRunner.Calls, wantGhCalls)
	}

	windowTarget := "$1:" + repoName
	wantTmuxCalls := []executil.Call{
		{Name: "tmux", Args: []string{"list-sessions", "-F", "#{session_id}:#{session_name}"}},
		{Name: "tmux", Args: []string{"new-session", "-d", "-s", name, "-n", repoName, "-c", worktreePath, "-P", "-F", "#{session_id}"}},
		{Name: "tmux", Args: []string{"split-window", "-h", "-p", "25", "-t", windowTarget, "-c", worktreePath}},
		{Name: "tmux", Args: []string{"split-window", "-v", "-t", windowTarget + ".1", "-c", worktreePath}},
		{Name: "tmux", Args: []string{"send-keys", "-t", windowTarget + ".0", "nvim .", "C-m"}},
		{Name: "tmux", Args: []string{"send-keys", "-t", windowTarget + ".2", "claude 'Please give a high level explanation of this PR and it'\\''s business purpose'", "C-m"}},
		{Name: "tmux", Args: []string{"attach-session", "-t", "$1"}, Interactive: true},
	}
	if !reflect.DeepEqual(tmuxRunner.Calls, wantTmuxCalls) {
		t.Errorf("tmux Calls = %+v, want %+v", tmuxRunner.Calls, wantTmuxCalls)
	}

	if len(d.State.Sessions) != 1 {
		t.Fatalf("State.Sessions = %+v, want exactly 1", d.State.Sessions)
	}
	sess := d.State.Sessions[0]
	if sess.Name != name {
		t.Errorf("Sessions[0].Name = %q, want %q", sess.Name, name)
	}
	if sess.Description != "PR #"+prNumber {
		t.Errorf("Sessions[0].Description = %q, want %q", sess.Description, "PR #"+prNumber)
	}
}

func TestPR_LaunchesFixedPromptAndAlwaysAttaches(t *testing.T) {
	forceGhAvailable(t)
	setClaudeHome(t)
	repoRoot := t.TempDir()
	prNumber := "7"
	worktreePath := filepath.Join(repoRoot, ".claude", "worktrees", "pr-"+prNumber)

	gitRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Stdout: repoRoot + "\n"},
			{},
			{},
		},
	}
	tmuxRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Err: errors.New("no server running")},
			{Stdout: "$9\n"},
			{}, {}, {}, {},
			{}, // switch-client (insideTmux = true)
		},
	}
	ghRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Stdout: "some-branch\n"},
			{},
		},
	}
	d := newDeps(gitRunner, tmuxRunner)
	gh := ghutil.GH{Runner: ghRunner}

	if err := PR(d, gh, prNumber, "", repoRoot, true, 1); err != nil {
		t.Fatalf("PR returned error: %v", err)
	}

	lastCall := tmuxRunner.Calls[len(tmuxRunner.Calls)-1]
	wantLastCall := executil.Call{Name: "tmux", Args: []string{"switch-client", "-t", "$9"}}
	if !reflect.DeepEqual(lastCall, wantLastCall) {
		t.Errorf("last tmux Call = %+v, want %+v (PR must always attach/switch, using switch-client when insideTmux)", lastCall, wantLastCall)
	}

	repoName := filepath.Base(repoRoot)
	windowTarget := "$9:" + repoName
	wantPromptCall := executil.Call{
		Name: "tmux",
		Args: []string{"send-keys", "-t", windowTarget + ".2", "claude 'Please give a high level explanation of this PR and it'\\''s business purpose'", "C-m"},
	}
	found := false
	for _, call := range tmuxRunner.Calls {
		if reflect.DeepEqual(call, wantPromptCall) {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("tmux Calls = %+v, want to include the fixed-prompt send-keys call %+v (not claudecmd.ResumeCommand)", tmuxRunner.Calls, wantPromptCall)
	}
	_ = worktreePath
}

func TestPR_NewWorktree_PrunesBeforeAddingDetached(t *testing.T) {
	forceGhAvailable(t)
	setClaudeHome(t)
	repoRoot := t.TempDir()
	prNumber := "99"
	worktreePath := filepath.Join(repoRoot, ".claude", "worktrees", "pr-"+prNumber)

	gitRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Stdout: repoRoot + "\n"},
			{}, // worktree prune
			{}, // worktree add --detach
		},
	}
	tmuxRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Err: errors.New("no server running")},
			{Stdout: "$5\n"},
			{}, {}, {}, {},
			{},
		},
	}
	ghRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Stdout: "fix-123\n"},
			{},
		},
	}
	d := newDeps(gitRunner, tmuxRunner)
	gh := ghutil.GH{Runner: ghRunner}

	if err := PR(d, gh, prNumber, "", repoRoot, false, 1); err != nil {
		t.Fatalf("PR returned error: %v", err)
	}

	wantGitCalls := []executil.Call{
		{Name: "git", Args: []string{"-C", repoRoot, "rev-parse", "--show-toplevel"}},
		{Name: "git", Args: []string{"-C", repoRoot, "worktree", "prune"}},
		{Name: "git", Args: []string{"-C", repoRoot, "worktree", "add", "--detach", worktreePath}},
	}
	if !reflect.DeepEqual(gitRunner.Calls, wantGitCalls) {
		t.Errorf("git Calls = %+v, want %+v (prune must happen before worktree add --detach, with no fetch-origin call)", gitRunner.Calls, wantGitCalls)
	}
}

// prHappyRunners returns runner queues for one full PR creation path —
// the same sequence TestPR_HappyPath_DetachedWorktreeThenGhCheckout uses.
func prHappyRunners(repoRoot string) (git, tmuxR, gh *executil.FakeRunner) {
	git = &executil.FakeRunner{
		Queue: []executil.Response{
			{Stdout: repoRoot + "\n"}, // rev-parse --show-toplevel
			{},                        // worktree prune
			{},                        // worktree add --detach
		},
	}
	tmuxR = &executil.FakeRunner{
		Queue: []executil.Response{
			{Err: errors.New("no server running")}, // list-sessions
			{Stdout: "$1\n"},                       // new-session
			{}, {}, {}, {}, {},                     // splits, send-keys, attach
		},
	}
	gh = &executil.FakeRunner{
		Queue: []executil.Response{
			{Stdout: "feature-branch\n"}, // gh pr view
			{},                           // gh pr checkout
		},
	}
	return git, tmuxR, gh
}

// hasCall reports whether runner recorded a call whose args contain want
// as a contiguous run.
func hasCall(runner *executil.FakeRunner, want ...string) bool {
	for _, call := range runner.Calls {
		for i := 0; i+len(want) <= len(call.Args); i++ {
			if reflect.DeepEqual(call.Args[i:i+len(want)], want) {
				return true
			}
		}
	}
	return false
}

func TestPR_TitleNamesSessionWorktreeAndState(t *testing.T) {
	forceGhAvailable(t)
	setClaudeHome(t)
	repoRoot := t.TempDir()
	title := "review-care-spike"
	worktreePath := filepath.Join(repoRoot, ".claude", "worktrees", title)

	gitRunner, tmuxRunner, ghRunner := prHappyRunners(repoRoot)
	d := newDeps(gitRunner, tmuxRunner)

	if err := PR(d, ghutil.GH{Runner: ghRunner}, "420", title, repoRoot, false, 1); err != nil {
		t.Fatalf("PR returned error: %v", err)
	}

	if !hasCall(gitRunner, "worktree", "add", "--detach", worktreePath) {
		t.Errorf("git Calls = %+v, want a worktree add --detach at %q", gitRunner.Calls, worktreePath)
	}
	if !hasCall(tmuxRunner, "new-session", "-d", "-s", title) {
		t.Errorf("tmux Calls = %+v, want new-session named %q", tmuxRunner.Calls, title)
	}
	if len(d.State.Sessions) != 1 {
		t.Fatalf("State.Sessions = %+v, want exactly 1", d.State.Sessions)
	}
	if got := d.State.Sessions[0].Name; got != title {
		t.Errorf("Sessions[0].Name = %q, want %q", got, title)
	}
	// The title replaces the name, not the description — mt ls must still
	// show which PR this session is for.
	if got := d.State.Sessions[0].Description; got != "PR #420" {
		t.Errorf("Sessions[0].Description = %q, want %q", got, "PR #420")
	}
}

func TestPR_RecordsPRNumberAgainstTheRepo(t *testing.T) {
	forceGhAvailable(t)
	setClaudeHome(t)
	repoRoot := t.TempDir()

	gitRunner, tmuxRunner, ghRunner := prHappyRunners(repoRoot)
	d := newDeps(gitRunner, tmuxRunner)

	if err := PR(d, ghutil.GH{Runner: ghRunner}, "420", "review-care-spike", repoRoot, false, 1); err != nil {
		t.Fatalf("PR returned error: %v", err)
	}

	if got := d.State.SessionForPR(repoRoot, "420"); got != "review-care-spike" {
		t.Errorf("SessionForPR = %q, want %q", got, "review-care-spike")
	}
}

// seedPRSession records the tie that the duplicate guard reads, without
// creating any worktree on disk.
func seedPRSession(d *Deps, name, repoRoot, prNumber string) {
	d.State.UpsertSession(name, "PR #"+prNumber, 1)
	d.State.EnsureRepoPR(name, repoRoot, filepath.Join(repoRoot, ".claude", "worktrees", name), prNumber)
}

func TestPR_BarePRNumberWhenAlreadyTitled_ReturnsErrorAndCreatesNothing(t *testing.T) {
	forceGhAvailable(t)
	repoRoot := t.TempDir()

	gitRunner := &executil.FakeRunner{
		Queue: []executil.Response{{Stdout: repoRoot + "\n"}}, // rev-parse only
	}
	tmuxRunner := &executil.FakeRunner{}
	ghRunner := &executil.FakeRunner{}
	d := newDeps(gitRunner, tmuxRunner)
	seedPRSession(d, "review-care-spike", repoRoot, "420")

	var err error
	out := captureStdout(t, func() {
		err = PR(d, ghutil.GH{Runner: ghRunner}, "420", "", repoRoot, false, 1)
	})

	want := "PR 420 is already checked out as session 'review-care-spike'"
	if err == nil || err.Error() != want {
		t.Fatalf("PR error = %v, want %q", err, want)
	}
	assertNothingCreated(t, out, d, gitRunner, tmuxRunner, ghRunner, repoRoot)
}

func TestPR_DifferentTitleForSamePR_ReturnsErrorAndCreatesNothing(t *testing.T) {
	forceGhAvailable(t)
	repoRoot := t.TempDir()

	gitRunner := &executil.FakeRunner{
		Queue: []executil.Response{{Stdout: repoRoot + "\n"}},
	}
	tmuxRunner := &executil.FakeRunner{}
	ghRunner := &executil.FakeRunner{}
	d := newDeps(gitRunner, tmuxRunner)
	seedPRSession(d, "review-care-spike", repoRoot, "420")

	var err error
	out := captureStdout(t, func() {
		err = PR(d, ghutil.GH{Runner: ghRunner}, "420", "other-name", repoRoot, false, 1)
	})

	want := "PR 420 is already checked out as session 'review-care-spike'"
	if err == nil || err.Error() != want {
		t.Fatalf("PR error = %v, want %q", err, want)
	}
	assertNothingCreated(t, out, d, gitRunner, tmuxRunner, ghRunner, repoRoot)
}

// assertNothingCreated is assertPRLookupOnly's stricter sibling: the
// duplicate guard returns before gh is consulted at all, so zero gh calls
// — not one — is the evidence that it fired early.
func assertNothingCreated(t *testing.T, out string, d *Deps, gitRunner, tmuxRunner, ghRunner *executil.FakeRunner, repoRoot string) {
	t.Helper()

	if out != "" {
		t.Errorf("stdout = %q, want nothing", out)
	}
	if len(ghRunner.Calls) != 0 {
		t.Errorf("gh Calls = %+v, want none — the guard must return before the gh lookup", ghRunner.Calls)
	}
	wantGitCalls := []executil.Call{
		{Name: "git", Args: []string{"-C", repoRoot, "rev-parse", "--show-toplevel"}},
	}
	if !reflect.DeepEqual(gitRunner.Calls, wantGitCalls) {
		t.Errorf("git Calls = %+v, want %+v (no worktree prune/add)", gitRunner.Calls, wantGitCalls)
	}
	if len(tmuxRunner.Calls) != 0 {
		t.Errorf("tmux Calls = %+v, want none", tmuxRunner.Calls)
	}
	if len(d.State.Sessions) != 1 {
		t.Errorf("State.Sessions = %+v, want the seeded session untouched", d.State.Sessions)
	}
}

func TestPR_SameTitleWithMissingWorktree_RebuildsRatherThanErroring(t *testing.T) {
	forceGhAvailable(t)
	setClaudeHome(t)
	repoRoot := t.TempDir()
	title := "review-care-spike"

	gitRunner, tmuxRunner, ghRunner := prHappyRunners(repoRoot)
	d := newDeps(gitRunner, tmuxRunner)
	seedPRSession(d, title, repoRoot, "420") // state holds the tie, nothing on disk

	if err := PR(d, ghutil.GH{Runner: ghRunner}, "420", title, repoRoot, false, 1); err != nil {
		t.Fatalf("PR returned error: %v, want nil — the same session may rebuild its own worktree", err)
	}

	worktreePath := filepath.Join(repoRoot, ".claude", "worktrees", title)
	if !hasCall(gitRunner, "worktree", "add", "--detach", worktreePath) {
		t.Errorf("git Calls = %+v, want the worktree to be rebuilt at %q", gitRunner.Calls, worktreePath)
	}
	if len(ghRunner.Calls) == 0 {
		t.Errorf("gh Calls = none, want the PRHeadRef lookup to have run")
	}
}

// mkWorktree creates the worktree directory for name, so PR's os.Stat
// finds it and takes the "already exists, just re-attach" path.
func mkWorktree(t *testing.T, repoRoot, name string) string {
	t.Helper()
	path := filepath.Join(repoRoot, ".claude", "worktrees", name)
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("creating worktree dir: %v", err)
	}
	return path
}

// A title is free text, so it can name a session the user created with
// `mt <name>`. Without a check, PR skips its whole creation block (that
// worktree exists), overwrites the session's description with "PR #420",
// records no PR tie, and attaches — leaving a session on the wrong branch
// that mt ls and the claude pane both call a PR review.
func TestPR_TitleCollidingWithAnUnrelatedSession_ReturnsErrorAndChangesNothing(t *testing.T) {
	forceGhAvailable(t)
	repoRoot := t.TempDir()
	worktreePath := mkWorktree(t, repoRoot, "my-feature")

	gitRunner := &executil.FakeRunner{
		Queue: []executil.Response{{Stdout: repoRoot + "\n"}},
	}
	tmuxRunner := &executil.FakeRunner{}
	ghRunner := &executil.FakeRunner{}
	d := newDeps(gitRunner, tmuxRunner)
	d.State.UpsertSession("my-feature", "my own work", 1)
	d.State.EnsureRepo("my-feature", repoRoot, worktreePath)

	err := PR(d, ghutil.GH{Runner: ghRunner}, "420", "my-feature", repoRoot, false, 2)

	want := "session 'my-feature' already exists and isn't PR 420"
	if err == nil || err.Error() != want {
		t.Fatalf("PR error = %v, want %q", err, want)
	}
	if got := d.State.Sessions[0].Description; got != "my own work" {
		t.Errorf("Description = %q, want %q — an unrelated session must not be relabelled", got, "my own work")
	}
	if len(tmuxRunner.Calls) != 0 {
		t.Errorf("tmux Calls = %+v, want none", tmuxRunner.Calls)
	}
	if len(ghRunner.Calls) != 0 {
		t.Errorf("gh Calls = %+v, want none", ghRunner.Calls)
	}
}

func TestPR_SameTitleRerunStillAttaches(t *testing.T) {
	forceGhAvailable(t)
	setClaudeHome(t)
	repoRoot := t.TempDir()
	worktreePath := mkWorktree(t, repoRoot, "review-care-spike")

	gitRunner := &executil.FakeRunner{
		Queue: []executil.Response{{Stdout: repoRoot + "\n"}},
	}
	tmuxRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Err: errors.New("no server running")}, {Stdout: "$1\n"},
			{}, {}, {}, {}, {},
		},
	}
	ghRunner := &executil.FakeRunner{}
	d := newDeps(gitRunner, tmuxRunner)
	d.State.UpsertSession("review-care-spike", "PR #420", 1)
	d.State.EnsureRepoPR("review-care-spike", repoRoot, worktreePath, "420")

	if err := PR(d, ghutil.GH{Runner: ghRunner}, "420", "review-care-spike", repoRoot, false, 2); err != nil {
		t.Fatalf("PR returned error: %v, want nil — re-running the same command re-attaches", err)
	}
}

// A session created by an older mt pr has no pr_number on its repo row, so
// SessionForPR can't see it. mt generated that "pr-<n>" name itself, so it
// still counts as holding the PR — otherwise the guard protects nobody who
// upgrades.
func TestPR_LegacyPRSessionWithoutPRNumber_StillBlocksANewTitle(t *testing.T) {
	forceGhAvailable(t)
	repoRoot := t.TempDir()
	worktreePath := mkWorktree(t, repoRoot, "pr-420")

	gitRunner := &executil.FakeRunner{
		Queue: []executil.Response{{Stdout: repoRoot + "\n"}},
	}
	tmuxRunner := &executil.FakeRunner{}
	ghRunner := &executil.FakeRunner{}
	d := newDeps(gitRunner, tmuxRunner)
	d.State.UpsertSession("pr-420", "PR #420", 1)
	d.State.EnsureRepo("pr-420", repoRoot, worktreePath) // no PR number

	err := PR(d, ghutil.GH{Runner: ghRunner}, "420", "review-spike", repoRoot, false, 2)

	want := "PR 420 is already checked out as session 'pr-420'"
	if err == nil || err.Error() != want {
		t.Fatalf("PR error = %v, want %q", err, want)
	}
	if len(ghRunner.Calls) != 0 {
		t.Errorf("gh Calls = %+v, want none", ghRunner.Calls)
	}
}

func TestPR_LegacyPRSessionBareRerun_HealsTheMissingPRNumber(t *testing.T) {
	forceGhAvailable(t)
	setClaudeHome(t)
	repoRoot := t.TempDir()
	worktreePath := mkWorktree(t, repoRoot, "pr-420")

	gitRunner := &executil.FakeRunner{
		Queue: []executil.Response{{Stdout: repoRoot + "\n"}},
	}
	tmuxRunner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Err: errors.New("no server running")}, {Stdout: "$1\n"},
			{}, {}, {}, {}, {},
		},
	}
	ghRunner := &executil.FakeRunner{}
	d := newDeps(gitRunner, tmuxRunner)
	d.State.UpsertSession("pr-420", "PR #420", 1)
	d.State.EnsureRepo("pr-420", repoRoot, worktreePath)

	if err := PR(d, ghutil.GH{Runner: ghRunner}, "420", "", repoRoot, false, 2); err != nil {
		t.Fatalf("PR returned error: %v, want nil — a bare re-run must keep working", err)
	}
	if got := d.State.SessionForPR(repoRoot, "420"); got != "pr-420" {
		t.Errorf("SessionForPR = %q, want %q — the re-run should record the tie", got, "pr-420")
	}
}

func TestPRPrompt_DefaultsToFixedPrompt(t *testing.T) {
	t.Setenv("MOTREE_PR_PROMPT", "")
	if got := prPrompt(); got != prExplainPrompt {
		t.Errorf("prPrompt() = %q, want %q", got, prExplainPrompt)
	}
}

func TestPRPrompt_UsesEnvOverride(t *testing.T) {
	t.Setenv("MOTREE_PR_PROMPT", "Review this PR for bugs")
	if got := prPrompt(); got != "Review this PR for bugs" {
		t.Errorf("prPrompt() = %q, want %q", got, "Review this PR for bugs")
	}
}
