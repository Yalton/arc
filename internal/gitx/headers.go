package gitx

import (
	"fmt"
	"strings"
)

// CommitHeader is what one commit object says about who made it: the raw
// header, before git applies a mailmap.
type CommitHeader struct {
	Hash           string
	Parents        []string
	AuthorEmail    string
	CommitterEmail string
	// Signed tells whether the object carries a signature (gpgsig). It is
	// read from the header, so no gpg and no key is needed.
	Signed bool
}

// CommitHeaders returns the header of every commit in base..HEAD, merge
// commits included, newest first.
func CommitHeaders(root, base string) ([]CommitHeader, error) {
	if !HasHead(root) {
		return nil, nil
	}
	out, err := run(root, nil, "rev-list", "--header", base+"..HEAD")
	if err != nil {
		return nil, err
	}
	var commits []CommitHeader
	for _, rec := range splitZ(out) {
		// The hash, the header lines, an empty line, the indented message.
		head, _, _ := strings.Cut(rec, "\n\n")
		lines := strings.Split(strings.TrimPrefix(head, "\n"), "\n")
		c := CommitHeader{Hash: lines[0]}
		for _, l := range lines[1:] {
			key, value, _ := strings.Cut(l, " ")
			switch key {
			case "parent":
				c.Parents = append(c.Parents, value)
			case "author":
				c.AuthorEmail = identEmail(value)
			case "committer":
				c.CommitterEmail = identEmail(value)
			case "gpgsig", "gpgsig-sha256":
				c.Signed = true
			}
		}
		if c.Hash == "" || len(lines) < 4 {
			return nil, fmt.Errorf("git rev-list: malformed commit header for %q", c.Hash)
		}
		commits = append(commits, c)
	}
	return commits, nil
}

// identEmail reads the address from "Name <address> time zone".
func identEmail(ident string) string {
	_, rest, _ := strings.Cut(ident, "<")
	email, _, _ := strings.Cut(rest, ">")
	return email
}
