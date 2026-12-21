# Repo initials on multi-repo PR tags — design

## Intent

A piece of work (one `mt` session) often spans several repos, each with its
own PR. `mt ls`, `mt cmd` and `mt rm` already show one tag per repo, like
`[#12 closed] [#200 open]`, but nothing says which repo each PR is in. When a
session's PRs span more than one repo, each tag should carry a short repo
name:

```
[#12 closed RA] [#200 open DS]     # referral_assistant, devops-systems
```

## Goals

- Every PR shown for a session is still one tag per repo worktree (as today).
- If the session's PR tags all come from one repo, they stay exactly as they
  are now: `[#12 closed]`.
- If they come from two or more repos, each tag gets that repo's short name
  after the state word: `[#12 closed RA]`.

## Non-goals

- More than one PR per repo per session. A session has one worktree per repo
  and its PR comes from that worktree's checked-out branch; that stays.
  (Assumed: the user approved the playback without answering this question.)
- Grouping PRs across sessions, or showing PRs opened outside `mt`.
- Links, reviewers, CI status.

## Short name rules

The short name comes from the base name of the repo's `RepoPath`.

1. Split into words on any character that isn't a letter or digit (`-`, `_`,
   space, `.`), and at camelCase boundaries (`myRepo` → `my`, `Repo`).
2. Two or more words: the uppercase first letter of each word
   (`referral_assistant` → `RA`, `devops-systems` → `DS`).
3. One word: the full base name, unchanged (`motree` → `motree`), because a
   single letter is hard to recognize. *(my call)*
4. If two repos in the same tag line end up with the same short name
   (`referral_assistant` and `rate_adjuster` → `RA`), those repos show their
   full base names instead. *(my call)*

"Multi-repo" is counted over the repos that actually have a PR tag, not every
repo in the session, so a session with two repos where only one has a PR
keeps the plain tag. *(my call)*

## Approaches

- **Change `PRSegment` only (chosen).** It already renders every tag for a
  session from `sess.Repos` and the PR cache, and all three pickers call it.
  Add a pure `repoShortName`/collision helper next to it. No state or cache
  changes.
- **Store a short name per repo in `~/.motree`.** Rejected: it would need a
  state migration and go stale if a repo is renamed, for no gain over
  computing it at render time.
- **Let the user configure abbreviations.** Rejected for now: no stated need,
  and the automatic rule covers the example.

## Left to the builder

- Exact camelCase splitting details (e.g. runs of capitals like `HTTPServer`).
- Unit tests in `internal/mtcmd/prstatus_test.go` for single repo,
  multi-repo, one-word names, collisions, and repos without a PR.
