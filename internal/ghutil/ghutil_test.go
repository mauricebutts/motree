package ghutil

import (
	"errors"
	"reflect"
	"testing"

	"github.com/mauricebutts/motree/internal/executil"
)

func TestPRHeadRef_ParsesJQOutput(t *testing.T) {
	runner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Stdout: "feature-branch\n"},
		},
	}
	g := GH{Runner: runner}

	ref, err := g.PRHeadRef("/repo/root", "42")
	if err != nil {
		t.Fatalf("PRHeadRef returned error: %v, want nil", err)
	}
	if ref != "feature-branch" {
		t.Errorf("PRHeadRef = %q, want %q", ref, "feature-branch")
	}

	wantCalls := []executil.Call{
		{Name: "sh", Args: []string{"-c", "cd '/repo/root' && 'gh' 'pr' 'view' '42' '--json' 'headRefName' '--jq' '.headRefName'"}},
	}
	if !reflect.DeepEqual(runner.Calls, wantCalls) {
		t.Errorf("Calls = %+v, want %+v", runner.Calls, wantCalls)
	}
}

func TestPRHeadRef_FailureReturnsErrorCarryingGhStderr(t *testing.T) {
	runner := &executil.FakeRunner{
		Queue: []executil.Response{
			{
				Stderr: "GraphQL: Could not resolve to a Repository with the name 'acme/widgets'. (repository)\n",
				Err:    errors.New("exit status 1"),
			},
		},
	}
	g := GH{Runner: runner}

	ref, err := g.PRHeadRef("/repo/root", "999")
	if err == nil {
		t.Fatalf("PRHeadRef returned nil error, want gh's failure surfaced")
	}
	if ref != "" {
		t.Errorf("PRHeadRef = %q, want empty string alongside the error", ref)
	}
	want := "gh pr view 999 failed: GraphQL: Could not resolve to a Repository with the name 'acme/widgets'. (repository)"
	if err.Error() != want {
		t.Errorf("PRHeadRef error = %q, want %q", err.Error(), want)
	}
}

func TestPRHeadRef_FailureWithoutStderrFallsBackToUnderlyingError(t *testing.T) {
	runner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Err: errors.New("exec: \"gh\": executable file not found in $PATH")},
		},
	}
	g := GH{Runner: runner}

	_, err := g.PRHeadRef("/repo/root", "7")
	if err == nil {
		t.Fatalf("PRHeadRef returned nil error, want the underlying failure surfaced")
	}
	want := `gh pr view 7 failed: exec: "gh": executable file not found in $PATH`
	if err.Error() != want {
		t.Errorf("PRHeadRef error = %q, want %q", err.Error(), want)
	}
}

func TestPRHeadRef_EmptyOnEmptyOutput(t *testing.T) {
	runner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Stdout: ""},
		},
	}
	g := GH{Runner: runner}

	ref, err := g.PRHeadRef("/repo/root", "7")
	if err != nil {
		t.Fatalf("PRHeadRef returned error: %v, want nil", err)
	}
	if ref != "" {
		t.Errorf("PRHeadRef = %q, want empty string", ref)
	}
}

func TestCheckout_RunsGhPrCheckoutInWorktreeDir(t *testing.T) {
	runner := &executil.FakeRunner{
		Queue: []executil.Response{
			{},
		},
	}
	g := GH{Runner: runner}

	if err := g.Checkout("/repo/.claude/worktrees/pr-42", "42"); err != nil {
		t.Fatalf("Checkout returned error: %v, want nil", err)
	}

	wantCalls := []executil.Call{
		{Name: "sh", Args: []string{"-c", "cd '/repo/.claude/worktrees/pr-42' && 'gh' 'pr' 'checkout' '42'"}},
	}
	if !reflect.DeepEqual(runner.Calls, wantCalls) {
		t.Errorf("Calls = %+v, want %+v", runner.Calls, wantCalls)
	}
}

func TestCheckout_PropagatesError(t *testing.T) {
	wantErr := errors.New("gh: checkout failed")
	runner := &executil.FakeRunner{
		Queue: []executil.Response{
			{Err: wantErr},
		},
	}
	g := GH{Runner: runner}

	err := g.Checkout("/repo/.claude/worktrees/pr-42", "42")
	if err == nil {
		t.Fatalf("Checkout returned nil error, want the underlying gh error")
	}
}

// withLookPath overrides the package-level LookPath var for the duration
// of the test, restoring it afterward, so Available()'s result doesn't
// depend on whether gh actually happens to be installed on the machine
// running `go test`.
func withLookPath(t *testing.T, fn func(file string) (string, error)) {
	t.Helper()
	orig := LookPath
	LookPath = fn
	t.Cleanup(func() { LookPath = orig })
}

func TestAvailable_TrueWhenLookPathSucceeds(t *testing.T) {
	withLookPath(t, func(file string) (string, error) { return "/usr/bin/" + file, nil })

	if !Available() {
		t.Errorf("Available() = false, want true")
	}
}

func TestAvailable_FalseWhenLookPathFails(t *testing.T) {
	withLookPath(t, func(file string) (string, error) { return "", errors.New("not found") })

	if Available() {
		t.Errorf("Available() = true, want false")
	}
}

func TestPRView_ByBranch_ParsesJSON(t *testing.T) {
	runner := &executil.FakeRunner{Queue: []executil.Response{
		{Stdout: `{"number":12,"state":"OPEN","isDraft":true}`},
	}}
	pr, found, err := GH{Runner: runner}.PRView("/wt", "")
	if err != nil || !found {
		t.Fatalf("PRView = found %v, err %v; want found, nil", found, err)
	}
	if pr != (PR{Number: 12, State: "OPEN", IsDraft: true}) {
		t.Errorf("PRView = %+v", pr)
	}
	want := "cd '/wt' && 'gh' 'pr' 'view' '--json' 'number,state,isDraft'"
	if got := runner.Calls[0].Args[1]; got != want {
		t.Errorf("script = %q, want %q", got, want)
	}
}

func TestPRView_ByNumber_PassesNumber(t *testing.T) {
	runner := &executil.FakeRunner{Queue: []executil.Response{
		{Stdout: `{"number":7,"state":"MERGED","isDraft":false}`},
	}}
	if _, _, err := (GH{Runner: runner}).PRView("/wt", "7"); err != nil {
		t.Fatal(err)
	}
	want := "cd '/wt' && 'gh' 'pr' 'view' '7' '--json' 'number,state,isDraft'"
	if got := runner.Calls[0].Args[1]; got != want {
		t.Errorf("script = %q, want %q", got, want)
	}
}

func TestPRView_NoPR_NotFoundNoError(t *testing.T) {
	runner := &executil.FakeRunner{Queue: []executil.Response{
		{Stderr: `No pull requests found for branch "x"` + "\n", Err: errors.New("exit status 1")},
	}}
	_, found, err := GH{Runner: runner}.PRView("/wt", "")
	if found || err != nil {
		t.Errorf("PRView = found %v, err %v; want not found, nil", found, err)
	}
}

func TestPRView_OtherFailure_ReturnsError(t *testing.T) {
	runner := &executil.FakeRunner{Queue: []executil.Response{
		{Stderr: "HTTP 401: Bad credentials\n", Err: errors.New("exit status 1")},
	}}
	if _, _, err := (GH{Runner: runner}).PRView("/wt", ""); err == nil {
		t.Error("PRView err = nil, want error")
	}
}
