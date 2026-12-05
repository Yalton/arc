package gitx

import "strings"

// renameOrigins maps the new path of each renamed file to its old path in
// the diff described by revs. The main change set diffs with --no-renames
// (a rename is a deletion plus an addition), so this second pass only adds
// the old path to the added half; arc-50s.
func renameOrigins(root string, revs ...string) (map[string]string, error) {
	args := []string{"diff", "-M", "--no-color", "--no-ext-diff", "--no-textconv",
		"--ignore-submodules=none", "--diff-filter=R", "--name-status", "-z"}
	out, err := run(root, nil, append(append(args, revs...), "--")...)
	if err != nil {
		return nil, err
	}
	return parseRenames(out), nil
}

// parseRenames parses `git diff --name-status -z --diff-filter=R` output:
// records of status, old path, new path.
func parseRenames(b []byte) map[string]string {
	fields := splitZ(b)
	out := map[string]string{}
	for i := 0; i+2 < len(fields); i += 3 {
		if strings.HasPrefix(fields[i], "R") {
			out[fields[i+2]] = fields[i+1]
		}
	}
	return out
}
