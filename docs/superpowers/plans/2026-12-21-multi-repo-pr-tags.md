# Repo initials on multi-repo PR tags Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** When a session's PR tags span more than one repo, append each repo's short name to its tag (`[#12 closed RA] [#200 open DS]`).

**Architecture:** A pure helper computes short names for a set of repo paths (initials, one-word fallback, collision fallback). `PRSegment` collects the tagged repos first, and only when they span 2+ distinct `RepoPath`s does it add the short name inside each tag. No state or cache changes.

**Tech Stack:** Go, standard library only (`path/filepath`, `unicode`, `strings`).

**Spec:** `docs/superpowers/specs/2026-12-21-multi-repo-pr-tags-design.md`

## Global Constraints

- The short name comes from `filepath.Base(repo.RepoPath)`.
- Word separators: any rune that isn't a letter or digit, plus camelCase boundaries.
- 2+ words → uppercase first letter of each word. 1 word → full base name, unchanged.
- Same short name for two different repos in one line → those repos use their full base names.
- "Multi-repo" counts only repos that have a found PR tag, by distinct `RepoPath`.
- Single-repo output must stay byte-identical to today's (`[#12 closed]`).

## Review Focus

- Two repos with the same base name in different directories (`~/a/api`, `~/b/api`): full names still collide; expect both to show `api`, no crash or empty name.
- Runs of capitals (`HTTPServer`): expect `HTTP`, `Server` → `HS`, not `HTTPS`.
- Leading, trailing or doubled separators (`_my--repo_`): expect empty words ignored → `MR`.
- A session with two repos but only one PR: expect the plain tag, no short name.
- An empty `RepoPath` (older state rows, existing tests): expect it treated as one repo, plain tags when it's the only one.

---

### Task 1: Short name helper

**Files:**
- Create: `internal/mtcmd/reponame.go`
- Test: `internal/mtcmd/reponame_test.go`

**Interfaces:**
- Produces: `func repoShortName(base string) string` (one name, no collision handling) and `func repoShortNames(repoPaths []string) map[string]string` (keyed by the full repo path; applies the collision fallback across the given paths).

- [ ] **Step 1: Write the failing tests**

```go
func TestRepoShortName(t *testing.T) {
	cases := map[string]string{
		"referral_assistant": "RA",
		"devops-systems":     "DS",
		"my repo.v2":         "MRV",
		"myRepo":             "MR",
		"HTTPServer":         "HS",
		"_my--repo_":         "MR",
		"motree":             "motree",
		"repo2":              "repo2",
	}
	for in, want := range cases {
		if got := repoShortName(in); got != want {
			t.Errorf("repoShortName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRepoShortNames_CollisionFallsBackToBaseName(t *testing.T) {
	got := repoShortNames([]string{"/w/referral_assistant", "/w/rate_adjuster", "/w/devops-systems"})
	want := map[string]string{
		"/w/referral_assistant": "referral_assistant",
		"/w/rate_adjuster":      "rate_adjuster",
		"/w/devops-systems":     "DS",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("repoShortNames = %v, want %v", got, want)
	}
}

func TestRepoShortNames_SameBaseNameDifferentDirs(t *testing.T) {
	got := repoShortNames([]string{"/a/api", "/b/api"})
	if got["/a/api"] != "api" || got["/b/api"] != "api" {
		t.Errorf("repoShortNames = %v, want both \"api\"", got)
	}
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/mtcmd -run 'TestRepoShortName' -v`
Expected: FAIL, `undefined: repoShortName`

- [ ] **Step 3: Implement both functions in `internal/mtcmd/reponame.go`**

Split words by walking runes: a non letter/digit ends the current word; a new word also starts at an upper rune that follows a lower rune or digit, or at an upper rune followed by a lower rune when the previous rune was upper (this handles `HTTPServer`). Drop empty words. `repoShortNames` computes `repoShortName(filepath.Base(p))` for each path, counts how many distinct paths share each short name, and replaces any shared one with `filepath.Base(p)`.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/mtcmd -run 'TestRepoShortName' -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/mtcmd/reponame.go internal/mtcmd/reponame_test.go
git commit -m "feat: derive short repo names for PR tags"
```

### Task 2: Show short names in `PRSegment` for multi-repo sessions

**Files:**
- Modify: `internal/mtcmd/prstatus.go:166-190` (`PRSegment` and its doc comment)
- Test: `internal/mtcmd/prstatus_test.go`

**Interfaces:**
- Consumes: `repoShortNames(repoPaths []string) map[string]string` from Task 1.
- Produces: unchanged signature `PRSegment(repos []state.Repo, cache prCache) (segment string, found bool)`.

- [ ] **Step 1: Write the failing tests**

```go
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
```

The existing `TestPRSegment_ColorsEachState` (all `RepoPath` empty, so one repo) must keep passing unchanged.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/mtcmd -run 'TestPRSegment' -v`
Expected: `TestPRSegment_MultiRepo_AddsShortNames` FAILS (no `RA`/`DS`); the others pass.

- [ ] **Step 3: Update `PRSegment`**

First collect the repos with a found cache entry. If they have 2+ distinct `RepoPath`s, call `repoShortNames` on those paths and render each tag as `[#%d %s %s]` (number, state word, short name); otherwise keep `[#%d %s]`. Update the doc comment to describe the short name rule.

- [ ] **Step 4: Run the whole suite**

Run: `go test ./...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/mtcmd/prstatus.go internal/mtcmd/prstatus_test.go
git commit -m "feat: show repo short names on PR tags when a session spans repos"
```
