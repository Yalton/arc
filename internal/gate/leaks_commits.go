package gate

import (
	"fmt"
	"regexp"

	"github.com/Yalton/arc/internal/gitx"
)

// leakCommits is the policy for who made the commits a change adds. An
// address in a commit's author or committer field is published with the
// commit and, unlike a line, cannot be taken back without rewriting history.
type leakCommits struct {
	Public  string `yaml:"public"`
	Private string `yaml:"private"`
	// AllowEmails are regular expressions; an address none of them matches
	// is reported.
	AllowEmails []string `yaml:"allow_emails"`
	// Signed reports signed commits too: a signature names its key, and a
	// published key can name an address. Off in leaks.yaml.
	Signed bool `yaml:"signed"`

	allowEmails []*regexp.Regexp
}

func (c *leakCommits) compile() error {
	if err := checkActions("commits", c.Public, c.Private); err != nil {
		return err
	}
	if len(c.AllowEmails) == 0 {
		return fmt.Errorf("commits: allow_emails is empty, so every commit would be reported")
	}
	var err error
	c.allowEmails, err = compileAll("commits.allow_emails", c.AllowEmails)
	return err
}

// commitPeople judges the author and committer address and the signature of
// every commit from the merge base to HEAD. A finding names the commit and
// the field, never the address.
func (s leakScan) commitPeople() ([]Finding, error) {
	p := s.cfg.Commits
	if p == nil {
		return nil, nil
	}
	sev := s.severity(p.Public, p.Private, nil, "")
	if sev == "" {
		return nil, nil
	}
	commits, err := gitx.CommitHeaders(s.ctx.Root, s.ctx.BaseRev)
	if err != nil {
		return nil, fmt.Errorf("leaks: reading commit headers: %w", err)
	}
	var out []Finding
	for i, c := range commits {
		if i == 0 && s.isTrialMerge(c) {
			continue
		}
		short := c.Hash[:min(8, len(c.Hash))]
		report := func(entry, what, fix string) {
			out = append(out, Finding{Severity: sev, Path: "commit " + short, Entry: entry,
				Message: fmt.Sprintf("%s (%s) of commit %s; %s", what, entry, short, fix)})
		}
		const fix = "set user.email to a no-reply address in this clone and make the commit again"
		if !anyMatch(p.allowEmails, c.AuthorEmail) {
			report("leaks:author", "address that is not on the allow list in the author field", fix)
		}
		if !anyMatch(p.allowEmails, c.CommitterEmail) {
			report("leaks:committer", "address that is not on the allow list in the committer field", fix)
		}
		if p.Signed && c.Signed {
			report("leaks:signature", "signature, which names its key, in the header",
				"set commit.gpgsign to false in this clone and make the commit again")
		}
	}
	return out, nil
}

// isTrialMerge tells whether HEAD is the merge a forge makes only to test a
// pull request (GitHub checks out refs/pull/N/merge): the target branch is
// its first parent and the forge's own no-reply address the committer. That
// commit is never pushed to a branch, so its address and signature are not
// published by the change. A merge of the target into the branch has the
// target as its second parent and is judged like any commit.
func (s leakScan) isTrialMerge(head gitx.CommitHeader) bool {
	return len(head.Parents) == 2 && head.Parents[0] == s.ctx.BaseRev &&
		anyMatch(s.cfg.Commits.allowEmails, head.CommitterEmail)
}
