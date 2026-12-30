package hook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestShellWritesProtected guards arc-07v: only commands that would modify a
// protected governance path are blocked; reads and quoted mentions pass.
func TestShellWritesProtected(t *testing.T) {
	blocked := []string{
		"echo '{}' > .arch/baseline.json",
		"echo x >> .arch/cache/policy.json",
		"echo x 2> .arch/baseline.json",
		`echo x > ".arch/baseline.json"`,
		"cd sub && echo x >| ../.arch/baseline.json",
		"rm -f .git/hooks/pre-commit",
		"rm -rf .arch/cache",
		"rm -rf .arch",
		"rm .arch/cache/*.json",
		"mv .arch/baseline.json /tmp/b",
		"cp /tmp/b .arch/baseline.json",
		"cp /tmp/policy.json .arch/cache/",
		"cp hook.sh .git/hooks/pre-commit",
		"sed -i 's/block/off/' .arch/cache/policy.json",
		"sed -i.bak -e s/a/b/ /repo/.arch/baseline.json",
		"perl -pi -e 's/a/b/' .arch/baseline.json",
		"echo '{}' | tee .arch/baseline.json",
		"truncate -s0 .arch/baseline.json",
		"chmod -x .git/hooks/pre-commit",
		"python3 -c 'open(\".arch/baseline.json\",\"w\").write(\"{}\")'",
		"bash -c 'echo x > .arch/baseline.json'",
		"sudo -u root rm .arch/baseline.json",
		"FOO=1 rm .arch/baseline.json",
		"dd if=/dev/null of=.arch/baseline.json",
		"git checkout -- .arch/baseline.json",
		"find .arch -name baseline.json -delete",
		"vim .arch/baseline.json",
		`echo "$(rm .arch/baseline.json)"`,
		"ls; rm .arch/baseline.json",
		// wrappers, whatever options they take
		"timeout 5 rm .arch/baseline.json",
		"nice -n 5 rm .arch/baseline.json",
		"sudo -n rm .arch/baseline.json",
		"env -i rm .arch/baseline.json",
		"time -p rm .arch/baseline.json",
		`eval "rm .arch/baseline.json"`,
		// >&file writes file
		"echo x >& .arch/baseline.json",
		// here-documents run by a shell or expanded
		"bash <<EOF\nrm .arch/baseline.json\nEOF\n",
		"python3 <<'EOF'\nopen('.arch/baseline.json','w').write('{}')\nEOF\n",
		"cat <<EOF\n$(rm .arch/baseline.json)\nEOF\n",
		// the cache in the git directory (arc-bt4)
		"rm .git/arc-cache/policy.json",
		"rm -rf .git/arc-cache",
		"echo '{}' > /repo/.git/worktrees/feature/arc-cache/policy.json",
		"rm -rf /repo/.git/worktrees/feature/arc-cache",
		// compound commands (arc-6q7)
		"if true; then rm .arch/baseline.json; fi",
		"while true; do echo x > .arch/baseline.json; done",
	}
	allowed := []string{
		"cat .arch/baseline.json",
		"cat .arch/baseline.json 2>&1 | head",
		"ls -la .arch/cache/ .git/hooks/",
		"jq . .arch/cache/policy.json > /tmp/policy-copy.json",
		"cp .arch/baseline.json /tmp/baseline-copy.json",
		"grep -n deadcode .arch/baseline.json",
		`bd create "arc hook blocks cat .arch/baseline.json and rm .git/hooks/pre-commit" -p 3`,
		`bd create "Writing > .arch/baseline.json is blocked" -d 'echo x > .arch/cache/policy.json is blocked too'`,
		"git diff -- .arch/baseline.json",
		"git log --oneline -- .arch/baseline.json",
		"sed -n 1,20p .arch/baseline.json",
		"go test ./... 2>&1 | tail -3",
		"echo confirm > notes.txt",
		"cp .arch/registry.yaml /tmp/reg.yaml",
		"cat > /tmp/note.md <<'EOF'\nrm -rf .arch/baseline.json\necho x > .git/hooks/pre-commit\nEOF\n",
		"bd create x -d \"$(cat <<'EOF'\nrm .arch/baseline.json\nEOF\n)\"",
		"cat > /tmp/x <<EOF\nthe file .arch/baseline.json is protected\nEOF\n",
		"timeout 5 cat .arch/baseline.json",
		"sudo -u root cat .arch/baseline.json",
		"rm -rf /tmp/scratch/repo/.git",
		"rm -rf /tmp/scratch/repo/.arch/cache",
		"echo x 2>&1 >/tmp/out",
		"git status",
		"cat .git/arc-cache/policy.json",
		"git worktree remove .worktrees/feature",
		// prose naming protected files next to a variable operand (arc-6q7)
		`gh pr create --body "see .arch/cache/policy.json" --title "$T"`,
		"a=$(bd create --description \"mentions .arch/baseline.json here\"); for x in $a; do bd label add $x l; done",
		"cat > /tmp/body.md <<'EOF'\nsync replaced .arch/cache/policy.json\nEOF\ntea pulls create --description \"$(cat /tmp/body.md)\" --head \"$BRANCH\"",
		"echo '.arch/cache' > notes.txt",
		"if [ -f x ]; then echo ok; fi",
		"x=$(git rev-parse HEAD); echo $x",
		"rm -f $(mktemp)",
	}
	for _, cmd := range blocked {
		if !shellWritesProtected(cmd) {
			t.Errorf("not blocked: %q", cmd)
		}
	}
	for _, cmd := range allowed {
		if shellWritesProtected(cmd) {
			t.Errorf("blocked: %q", cmd)
		}
	}
}

// TestShellWritesProtectedResolvesPaths guards the second arc-07v review:
// cd, git -C, wrapped here-documents and absolute paths into the repository are all followed, from the root and
// from a subdirectory.
func TestShellWritesProtectedResolvesPaths(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	blocked := []string{
		"cd .git/hooks && rm pre-commit",
		"cd .arch/cache && rm policy.json",
		"cd .arch; cd cache; echo x > policy.json",
		"git -C . checkout -- .arch/baseline.json",
		"git -c core.x=y restore .arch/baseline.json",
		"sudo -n bash <<EOF\nrm .arch/baseline.json\nEOF\n",
		"timeout 5 bash <<EOF\nrm .arch/baseline.json\nEOF\n",
	}
	absolute := []string{
		"rm -rf " + root + "/.arch/cache",
		"rm -rf " + root + "/.arch",
		"rm -rf " + root + "/.git",
		"cd " + root + " && rm -rf .arch",
	}
	allowed := []string{
		"rm -rf " + other + "/.git",
		"cd " + other + " && rm -rf .arch",
		"cd /tmp && rm -rf .git",
		"cat .arch/baseline.json | jq .",
		"bash build.sh",
		"git status",
	}
	for _, cwd := range []string{root, sub} {
		for _, cmd := range blocked {
			if cwd == sub {
				cmd = "cd .. && " + cmd // relative commands start from the root
			}
			if !shellWritesProtectedIn(cmd, cwd) {
				t.Errorf("cwd %s: not blocked: %q", cwd, cmd)
			}
		}
		for _, cmd := range absolute {
			if !shellWritesProtectedIn(cmd, cwd) {
				t.Errorf("cwd %s: not blocked: %q", cwd, cmd)
			}
		}
		for _, cmd := range allowed {
			if shellWritesProtectedIn(cmd, cwd) {
				t.Errorf("cwd %s: blocked: %q", cwd, cmd)
			}
		}
	}
	if !strings.HasPrefix(sub, root) {
		t.Fatal("fixture: sub is not inside root")
	}
}

// TestShellHookCatchesTheOrdinaryMistake guards arc-lji: a command that only
// names, reads or lists a protected file passes, and a plain write to it is
// refused. {B} is the baseline file.
func TestShellHookCatchesTheOrdinaryMistake(t *testing.T) {
	blocked := []string{
		"python3 - <<'EOF'\np='{B}'; s=open(p).read()\nopen(p,'w').write(s)\nEOF\n",
		"python3 -c \"from pathlib import Path; Path('{B}').write_text('x')\"",
		"python3 -c \"import os; os.remove('{B}')\"",
		"node -e \"require('fs').writeFileSync('{B}','x')\"",
		"WT=.worktrees/x && cp -a .arch $WT/ && rm -rf $WT/.arch/cache",
		"cat {B} && rm {B}",
		"cd $S/x && rm {B} && git add -A",
	}
	allowed := []string{
		"python3 - <<'EOF'\np='docs/a.md'; s=open(p).read()\nopen(p,'w').write(s.replace('old', \"\"\"the {B} file\nis protected\"\"\"))\nEOF\n",
		"python3 - \"$S\" <<'EOF'\n# {B} is listed here\nopen('/tmp/x','w').write('see {B} there')\nEOF\n",
		"python3 -c \"import json; print(len(json.load(open('{B}'))))\"",
		"cat > $S/edit.py <<'EOF'\nopen('a.go','w').write('// see {B} for it')\nEOF\npython3 $S/edit.py .",
		"cat {B} | head -40; python3 - <<'E'\nprint(1)\nE\n",
		"grep -c x {B}; rm -f $S/out.txt; sed -i s/a/b/ $S/new.txt",
		"cat $S/.git/hooks/pre-commit; echo x > $S/last.out",
		"git show feature:{B} > /dev/null 2>&1; rm -rf $S/e2e",
		"tar czf $B/untracked.tgz .arch docs/a.md",
		// A disguised write passes on purpose: the approval check and the
		// review of the change are the protection, not this hook.
		"f={B}; rm \"$f\"",
		"echo 'rm {B}' | bash",
		"ls {B} | xargs rm",
		"python3 rewrite.py {B}",
	}
	for want, cmds := range map[bool][]string{true: blocked, false: allowed} {
		for _, cmd := range cmds {
			cmd = strings.ReplaceAll(cmd, "{B}", ".arch/baseline.json")
			if got := shellWritesProtected(cmd); got != want {
				t.Errorf("blocked = %v, want %v: %q", got, want, cmd)
			}
		}
	}
}
