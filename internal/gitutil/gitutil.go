// Package gitutil wraps the git subprocess calls needed for worktree and
// branch management (see docs/superpowers/specs/2026-11-14-motree-go-design.md).
package gitutil

import (
	"fmt"
	"strings"

	"github.com/mauricebutts/motree/internal/executil"
)

// Git wraps the git subprocess calls used for worktree/branch management.
type Git struct {
	Runner executil.Runner
}

// RepoRoot resolves the top-level directory of the git repo containing cwd.
// Returns "" (no error) if cwd is not inside a git repo.
func (g Git) RepoRoot(cwd string) (string, error) {
	stdout, _, err := g.Runner.Run("git", "-C", cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", nil
	}
	return strings.TrimSpace(stdout), nil
}

// DefaultBranch returns the repo's origin/HEAD branch name. If origin/HEAD
// can't be resolved (e.g. the repo has no origin remote), it falls back to
// a local "main" branch, then a local "master" branch, then "main".
func (g Git) DefaultBranch(repoRoot string) string {
	stdout, _, err := g.Runner.Run("git", "-C", repoRoot, "symbolic-ref", "refs/remotes/origin/HEAD")
	if err == nil {
		ref := strings.TrimSpace(stdout)
		if branch := strings.TrimPrefix(ref, "refs/remotes/origin/"); branch != "" {
			return branch
		}
	}
	if !g.BranchExists(repoRoot, "main") && g.BranchExists(repoRoot, "master") {
		return "master"
	}
	return "main"
}

// RemoteBranchExists reports whether origin/<branch> exists as a
// remote-tracking ref in repoRoot (from an earlier fetch).
func (g Git) RemoteBranchExists(repoRoot, branch string) bool {
	_, _, err := g.Runner.Run("git", "-C", repoRoot, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+branch)
	return err == nil
}

// BranchExists reports whether branch exists as a local branch in repoRoot.
func (g Git) BranchExists(repoRoot, branch string) bool {
	_, _, err := g.Runner.Run("git", "-C", repoRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

// FetchOrigin fetches the given branch from origin.
func (g Git) FetchOrigin(repoRoot, branch string) error {
	_, _, err := g.Runner.Run("git", "-C", repoRoot, "fetch", "origin", branch)
	return err
}

// WorktreeAdd creates a worktree at worktreePath checked out to an existing
// branch.
func (g Git) WorktreeAdd(repoRoot, worktreePath, branch string) error {
	_, _, err := g.Runner.Run("git", "-C", repoRoot, "worktree", "add", worktreePath, branch)
	return err
}

// WorktreeAddNewBranch creates a new branch off baseRef in a new worktree at
// worktreePath, then unsets the new branch's upstream tracking (so a stray
// push can't go straight to the base ref). The unset-upstream step is
// best-effort.
func (g Git) WorktreeAddNewBranch(repoRoot, worktreePath, branch, baseRef string) error {
	_, _, err := g.Runner.Run("git", "-C", repoRoot, "worktree", "add", "-b", branch, worktreePath, baseRef)
	if err != nil {
		return err
	}
	g.Runner.Run("git", "-C", worktreePath, "branch", "--unset-upstream")
	return nil
}

// HasCommits reports whether repoRoot's HEAD points at a commit. It's false
// for a freshly `git init`ed repo whose branch is still unborn.
func (g Git) HasCommits(repoRoot string) bool {
	_, _, err := g.Runner.Run("git", "-C", repoRoot, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	return err == nil
}

// WorktreeAddOrphan creates a worktree at worktreePath on a new, unborn
// branch with no history. Used for repos with no commits yet, where there's
// no base ref to branch from.
func (g Git) WorktreeAddOrphan(repoRoot, worktreePath, branch string) error {
	_, _, err := g.Runner.Run("git", "-C", repoRoot, "worktree", "add", "--orphan", "-b", branch, worktreePath)
	return err
}

// WorktreeAddDetached creates a detached-HEAD worktree at worktreePath.
func (g Git) WorktreeAddDetached(repoRoot, worktreePath string) error {
	_, _, err := g.Runner.Run("git", "-C", repoRoot, "worktree", "add", "--detach", worktreePath)
	return err
}

// WorktreePrune removes stale worktree administrative data.
func (g Git) WorktreePrune(repoRoot string) error {
	_, _, err := g.Runner.Run("git", "-C", repoRoot, "worktree", "prune")
	return err
}

// WorktreeRemove removes the worktree at worktreePath. On failure, the
// returned error's text contains git's actual stderr output, so callers
// that print the error show git's real failure reason.
func (g Git) WorktreeRemove(repoRoot, worktreePath string) error {
	_, stderr, err := g.Runner.Run("git", "-C", repoRoot, "worktree", "remove", worktreePath)
	if err != nil {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("git worktree remove %s: %s", worktreePath, msg)
	}
	return nil
}

// BranchDelete deletes the given local branch.
func (g Git) BranchDelete(repoRoot, branch string) error {
	_, _, err := g.Runner.Run("git", "-C", repoRoot, "branch", "-d", branch)
	return err
}
