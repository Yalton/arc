package gate

import (
	"regexp"
	"strings"
	"testing"
)

const noreply = "1+dev@users.noreply." + "github.com"

// commitRepo is a repository whose main has one commit; commits made later
// are judged against it.
func commitRepo(t *testing.T, public bool) *testRepo {
	t.Helper()
	t.Setenv("NO_LEAKS_NAMES", "")
	t.Setenv(LeaksConfigEnv, "")
	reg := baseRegistry
	if public {
		reg += "leaks:\n  visibility: public\n"
	}
	r := newRepo(t, reg)
	r.write("main.go", "package main\n")
	r.render()
	r.commitAs(fakeEmail, fakeEmail, "first") // old commits are never judged
	r.git("branch", "target")
	return r
}

func (r *testRepo) commitAs(author, committer, msg string) {
	r.git("add", "-A")
	r.git("-c", "user.email="+committer, "commit", "-q", "--allow-empty", "--author=dev <"+author+">", "-m", msg)
}

// sign rewrites HEAD with a signature header, as a signed commit carries it.
func (r *testRepo) sign() {
	raw := r.git("cat-file", "commit", "HEAD")
	head, body, _ := strings.Cut(raw, "\n\n")
	r.write(".git/signed", head+"\ngpgsig -----BEGIN SSH SIGNATURE-----\n AAAA\n -----END SSH SIGNATURE-----\n\n"+body)
	sha := strings.TrimSpace(r.git("hash-object", "-t", "commit", "-w", r.root+"/.git/signed"))
	r.git("update-ref", "HEAD", sha)
}

// refuseSigned judges the repository with the default settings and signed
// commits refused, which is off by default.
func (r *testRepo) refuseSigned() {
	r.t.Helper()
	const off, on = "  signed: false\n", "  signed: true\n"
	if strings.Count(string(defaultLeaksConfig), off) != 1 {
		r.t.Fatal("leaks.yaml must let signed commits pass by default")
	}
	r.write(".git/leaks.yaml", strings.Replace(string(defaultLeaksConfig), off, on, 1))
	r.t.Setenv(LeaksConfigEnv, r.root+"/.git/leaks.yaml")
}

func TestLeaksCommits_People(t *testing.T) {
	forge := "bot@noreply.git." + "example.com"
	for _, c := range []struct {
		name string
		make func(r *testRepo)
		want string // rules reported, space separated
	}{
		{"no-reply addresses", func(r *testRepo) { r.commitAs(noreply, forge, "a") }, ""},
		{"private author", func(r *testRepo) { r.commitAs(fakeEmail, noreply, "a") }, "leaks:author"},
		{"private committer", func(r *testRepo) { r.commitAs(noreply, fakeEmail, "a") }, "leaks:committer"},
		{"both, below a clean commit", func(r *testRepo) {
			r.commitAs(fakeEmail, fakeEmail, "a")
			r.commitAs(noreply, noreply, "b")
		}, "leaks:author leaks:committer"},
		{"address that only contains the word", func(r *testRepo) { r.commitAs("noreply.dev@"+"company.com", noreply, "a") }, "leaks:author"},
		{"signed, by default", func(r *testRepo) { r.commitAs(noreply, noreply, "a"); r.sign() }, ""},
		{"signed, where refused", func(r *testRepo) { r.refuseSigned(); r.commitAs(noreply, noreply, "a"); r.sign() }, "leaks:signature"},
		{"the word gpgsig in the message", func(r *testRepo) { r.refuseSigned(); r.commitAs(noreply, noreply, "a\n\ngpgsig x") }, ""},
		// The forge's merge of another pull request, made with a person's
		// address, is on the target branch and not part of this change.
		{"target with a forge merge, merged in", func(r *testRepo) {
			r.commitAs(noreply, noreply, "a")
			r.git("checkout", "-q", "-b", "other", "target")
			r.commitAs(noreply, noreply, "b")
			r.git("checkout", "-q", "target")
			r.git("-c", "user.email="+fakeEmail, "merge", "-q", "--no-ff", "-m", "merge b", "other")
			r.git("checkout", "-q", "main")
			r.git("-c", "user.email="+noreply, "merge", "-q", "-m", "update", "target")
		}, ""},
		{"target merged in with a private address", func(r *testRepo) {
			r.commitAs(noreply, noreply, "a")
			r.git("checkout", "-q", "target")
			r.commitAs(noreply, noreply, "b")
			r.git("checkout", "-q", "main")
			r.git("-c", "user.email="+fakeEmail, "merge", "-q", "-m", "update", "target")
		}, "leaks:author leaks:committer"},
		// GitHub checks out a signed trial merge that is never pushed.
		{"forge's trial merge", func(r *testRepo) {
			r.refuseSigned()
			r.commitAs(noreply, noreply, "a")
			r.git("checkout", "-q", "--detach", "target")
			r.git("merge", "-q", "--no-ff", "--no-commit", "main")
			r.commitAs(fakeEmail, "noreply@"+"github.com", "Merge a into target")
			r.sign()
		}, ""},
		{"private commit below the trial merge", func(r *testRepo) {
			r.commitAs(fakeEmail, noreply, "a")
			r.git("checkout", "-q", "--detach", "target")
			r.git("merge", "-q", "--no-ff", "--no-commit", "main")
			r.commitAs(noreply, "noreply@"+"github.com", "Merge a into target")
		}, "leaks:author"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := commitRepo(t, true)
			c.make(r)
			got := entries(r.gate("target", "leaks"))
			rules := strings.Join(regexp.MustCompile(`leaks:\w+`).FindAllString(got, -1), " ")
			if rules != c.want {
				t.Errorf("want %q, got:\n%s", c.want, got)
			}
			if c.want != "" && !regexp.MustCompile(`error commit [0-9a-f]{8}`).MatchString(got) {
				t.Errorf("a finding must name the commit, got:\n%s", got)
			}
			for _, f := range r.gate("target", "leaks").Findings {
				if strings.Contains(f.Message+f.Path, fakeEmail) {
					t.Errorf("a finding carries the address: %s", f.Message)
				}
			}
		})
	}
}

func TestLeaksCommits_OnlyPublicWithBase(t *testing.T) {
	r := commitRepo(t, false)
	r.commitAs(fakeEmail, fakeEmail, "a")
	if got := entries(r.gate("target", "leaks")); got != "" {
		t.Errorf("private repository: want nothing, got:\n%s", got)
	}
	r = commitRepo(t, true)
	r.commitAs(fakeEmail, fakeEmail, "a")
	if got := entries(r.gate("all", "leaks")); got != "" {
		t.Errorf("--all: want nothing, got:\n%s", got)
	}
}

func TestLeaksCommits_Config(t *testing.T) {
	if _, err := parseLeaksConfig([]byte("commits: {public: block, private: allow}\n")); err == nil {
		t.Error("an empty allow_emails must be an error")
	}
	if _, err := parseLeaksConfig([]byte("commits: {public: block, private: allow, allow_emails: ['(']}\n")); err == nil {
		t.Error("a broken expression must be an error")
	}
}
