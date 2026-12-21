package mtcmd

import (
	"reflect"
	"testing"
)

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
