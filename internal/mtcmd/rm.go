package mtcmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mauricebutts/motree/internal/fzfutil"
	"github.com/mauricebutts/motree/internal/state"
)

// rmFzfArgs builds `mt rm`'s fzf argv:
//
//	fzf --delimiter='\t' --with-nth=2 --height=~40% --reverse --read0 --print0 --ansi --prompt='remove> ' --preview='echo {3}' --preview-window=down,3,wrap
//
// Unlike mt ls's picker (fzfutil.BuildArgs), this never reloads and its
// preview is just the raw description field (column 3), not a __mt_preview
// subprocess call — so it's built here directly rather than through
// BuildArgs. --read0/--print0 are still required, though: fzfutil.Run
// always feeds rows NUL- rather than newline-joined (see its doc comment),
// so without them fzf falls back to splitting on "\n" and, since rm's rows
// (see renderRows' includeSubagents=false) contain none, the whole
// NUL-joined blob reads as a single candidate instead of one per session.
func rmFzfArgs() []string {
	return []string{
		`--delimiter=\t`,
		"--with-nth=2",
		"--height=~40%",
		"--reverse",
		"--read0",
		"--print0",
		"--ansi",
		"--prompt=remove> ",
		"--preview=echo {3}",
		"--preview-window=down,3,wrap",
	}
}

// Rm is the full `mt rm` entrypoint: an fzf picker over tracked sessions
// that, on selection, removes that session entirely (worktrees, branches,
// tmux session, and state).
//
// cwd is accepted for interface symmetry with Create/PR/Spawn/Ls's
// entrypoints; Rm's own behavior never depends on the invoking directory,
// so it isn't used here.
func Rm(d *Deps, cwd string) error {
	if len(d.State.SortedSessions()) == 0 {
		fmt.Fprintln(os.Stderr, "mt: no sessions tracked yet")
		return nil
	}

	if _, err := fzfLookPath("fzf"); err != nil {
		// Unlike the "no sessions tracked yet" branch above (which prints
		// directly and returns nil, since mt ls's equivalent case has no
		// error to report), this path must surface a non-nil error so the
		// caller exits non-zero. main.go's dispatch prints every returned
		// error via "mt: %v", so the message is returned, not also printed
		// here directly: printing it both ways would put the same line on
		// stderr twice.
		return errors.New("mt rm needs fzf installed to pick a session.")
	}

	// Rm's picker never reloads, so PR status is refreshed up front: it's
	// the main thing telling you whether a session is safe to remove.
	if d.PRs != nil {
		_ = RefreshPRs(d.PRs, d.State.Sessions, prCacheMaxAge, time.Now())
	}
	rows := renderRows(d.State, false)

	selectedName, runErr := fzfutil.Run(d.Tmux.Runner, rows, rmFzfArgs())
	if runErr != nil {
		return runErr
	}
	if selectedName == "" {
		return nil
	}

	return RemoveSession(d, selectedName)
}

// RemoveSession removes session name entirely: every repo's worktree, then
// (best-effort) its branch, then its state row (persisted immediately),
// and only then its tmux session if one is running.
//
// Worktree removal runs as a first pass over every repo before anything
// else is touched: if ANY repo's worktree fails to remove, the real git
// error text for each failure is printed and RemoveSession aborts, leaving
// state, tmux, and branches untouched — no partial removal. A repo whose
// worktree directory is already gone (removed by hand, or by an earlier
// partial failure) is skipped rather than handed to `git worktree remove`,
// which would only fail with "is not a working tree" and wedge the whole
// removal.
func RemoveSession(d *Deps, name string) error {
	repos := d.State.ReposFor(name)
	if len(repos) == 0 {
		return fmt.Errorf("mt: nothing recorded for session '%s'", name)
	}

	failed := false
	for _, repo := range repos {
		if _, statErr := os.Stat(repo.WorktreePath); statErr != nil {
			continue
		}
		if err := d.Git.WorktreeRemove(repo.RepoPath, repo.WorktreePath); err != nil {
			fmt.Fprintln(os.Stderr, err)
			failed = true
		}
	}
	if failed {
		return fmt.Errorf("mt: failed to remove worktree(s) for session '%s'", name)
	}

	for _, repo := range repos {
		_ = d.Git.BranchDelete(repo.RepoPath, name) // best-effort
	}

	// State is dropped AND flushed to disk here, before the kill-session
	// below — not left to cmd/mt/main.go's trailing Save, which would be
	// too late. Killing the tmux session that contains the pane running
	// this very `mt rm` (picking your own session out of the picker) tears
	// that pane down and can SIGHUP us mid-execution; anything not already
	// on disk at that point is lost, which would leave the worktree and
	// branch deleted but the state row alive forever — and, with the
	// worktree directory now missing, unremovable on a retry.
	d.State.RemoveSession(name)
	if err := d.State.Save(state.StateFilePath()); err != nil {
		return err
	}
	fmt.Printf("mt: removed session '%s'\n", name)

	sessionID, err := d.Tmux.FindSessionID(name)
	if err != nil {
		return err
	}
	if sessionID != "" {
		if err := d.Tmux.KillSession(sessionID); err != nil {
			return err
		}
	}

	return nil
}

// RmSelf implements `mt rm --self`: removes the session the caller is
// currently attached to, after a y/N confirmation read from stdin.
//
// stdin/stdout are parameters (not os.Stdin/os.Stdout directly) so tests
// can feed/capture them.
func RmSelf(d *Deps, stdin io.Reader, stdout io.Writer) error {
	if os.Getenv("TMUX") == "" {
		return errors.New("rm --self must be run from inside a tmux session")
	}

	name, err := d.Tmux.DisplayMessageCurrent("#S")
	if err != nil {
		return err
	}

	if !d.State.IsTracked(name) {
		return fmt.Errorf("current session '%s' isn't tracked by mt", name)
	}

	fmt.Fprintf(stdout, "Remove session '%s' and its worktree(s)? [y/N] ", name)
	answer, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && err != io.EOF {
		return err
	}
	answer = strings.TrimSpace(answer)

	if len(answer) > 0 && (answer[0] == 'y' || answer[0] == 'Y') {
		return RemoveSession(d, name)
	}

	fmt.Fprintln(stdout, "mt: cancelled")
	return nil
}
