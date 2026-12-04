package hook

import "testing"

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
		// writes through variables
		`f=.arch/baseline.json; rm "$f"`,
		`f=.arch/baseline.json; echo x > "$f"`,
		`f=.arch/cache/policy.json; cp /tmp/x "$f"`,
		// >&file writes file
		"echo x >& .arch/baseline.json",
		// here-documents run by a shell or expanded
		"bash <<EOF\nrm .arch/baseline.json\nEOF\n",
		"python3 <<'EOF'\nopen('.arch/baseline.json','w').write('{}')\nEOF\n",
		"cat <<EOF\n$(rm .arch/baseline.json)\nEOF\n",
		// fail closed: unknown commands given a protected path
		"awk -i inplace '{print}' .arch/baseline.json",
		"python3 rewrite.py .arch/baseline.json",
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
