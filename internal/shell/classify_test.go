// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package shell

import (
	"strings"
	"testing"
)

// Every command is one kind, from its program and arguments; what is not
// known is taken as writing, and a shell as anything.
func TestEachCommandIsAKind(t *testing.T) {
	for _, c := range []struct {
		cmd  string
		want string
	}{
		{"ls -la", "reads"},
		{"cat go.mod", "reads"},
		{"grep -rn TODO .", "reads"},
		{"git status", "reads"},
		{"git -C sub log --oneline", "reads"},
		{"git diff HEAD~1", "reads"},
		{"git branch", "reads"},
		{"git branch -a", "reads"},
		{"git branch new-thing", "writes"},
		{"git branch -D old", "destroys"},
		{"git add .", "writes"},
		{"git commit -m tidy", "writes"},
		{"git commit --amend -m tidy", "destroys"},
		{"git reset --hard HEAD~1", "destroys"},
		{"git reset HEAD~1", "destroys"},
		{"git clean -fd", "destroys"},
		{"git clean -n", "reads"},
		{"git checkout -- file.go", "destroys"},
		{"git checkout main", "writes"},
		{"git restore file.go", "destroys"},
		{"git rebase main", "destroys"},
		{"git stash", "writes"},
		{"git stash drop", "destroys"},
		{"git fetch origin", "writes, reaches the network"},
		{"git pull", "writes, reaches the network"},
		{"git push origin main", "writes, reaches the network"},
		{"git push --force origin main", "destroys, reaches the network"},
		{"git push origin +main", "destroys, reaches the network"},
		{"git ls-remote origin", "reaches the network"},
		{"git -c alias.x=!sh x", "destroys, reaches the network"},
		{"git config user.name", "writes"},
		{"git config --get user.name", "reads"},
		{"go vet ./...", "reads"},
		{"go test ./...", "writes"},
		{"go build ./cmd/x", "writes"},
		{"go mod download", "writes, reaches the network"},
		{"go install ./cmd/x", "writes"},
		{"go install example.com/x@latest", "writes, reaches the network"},
		{"go env", "reads"},
		{"go env -w GOPRIVATE=x", "writes"},
		{"gofmt -l .", "reads"},
		{"gofmt -w .", "writes"},
		{"npm install", "writes, reaches the network"},
		{"npm test", "writes"},
		{"npm ls", "reads"},
		{"pip install requests", "writes, reaches the network"},
		{"pip list", "reads"},
		{"sed s/a/b/ f", "reads"},
		{"sed -i s/a/b/ f", "writes"},
		{"sed -i.bak s/a/b/ f", "writes"},
		{"sort -o out in", "writes"},
		{"find . -name *.go", "reads"},
		{"find . -name *.tmp -delete", "destroys"},
		{"find . -exec rm {} ;", "destroys, reaches the network"},
		{"rm notes.txt", "destroys"},
		{"rm -rf build", "destroys"},
		{"curl https://example.com", "writes, reaches the network"},
		{"curl -o page https://example.com", "writes, reaches the network"},
		{"wget https://example.com", "writes, reaches the network"},
		{"sh -c ls", "destroys, reaches the network"},
		{"bash script.sh", "destroys, reaches the network"},
		{"env FOO=1 ls", "destroys, reaches the network"},
		{"xargs rm", "destroys, reaches the network"},
		{"python3 script.py", "writes"},
		{"make", "writes"},
		{"somethingunknown --flag", "writes"},
		// What the reviews found getting past the kinds.
		{"git branch --del x", "destroys"},
		{"git commit --amen -m x", "destroys"},
		{"git push --del origin x", "destroys, reaches the network"},
		{"git push --force-with-lease=main origin main", "destroys, reaches the network"},
		{"git push --mirr origin", "destroys, reaches the network"},
		{"git ls-remote --upload-pack=evil origin", "destroys, reaches the network"},
		{"git clone -u evil url", "destroys, reaches the network"},
		{"git switch -f main", "destroys"},
		{"git switch --discard-changes main", "destroys"},
		{"git checkout -B main", "destroys"},
		{"git worktree remove wt", "destroys"},
		{"git update-ref -d refs/heads/x", "destroys"},
		{"git diff --output=victim", "writes"},
		{"git log -1 --out=f", "writes"},
		{"git grep -Ocmd x", "destroys, reaches the network"},
		{"git grep --open-files-in-pager=cmd x", "destroys, reaches the network"},
		{"git --attr-source x status", "reads"},
		{"git --no-pager log", "reads"},
		{"git --unknown-option status", "destroys, reaches the network"},
		{"git fetch --prune", "destroys, reaches the network"},
		{"rsync -a --delete empty/ ./", "destroys, reaches the network"},
		{"rsync -e ssh a b", "destroys, reaches the network"},
		{"find -- . -delete", "destroys"},
		{"find . -name x -fprint out", "writes"},
		{"tree -o victim .", "writes"},
		{"sort --outp=victim f", "writes"},
		{"sort -S 64K --compress-program=./x big", "destroys, reaches the network"},
		{"sed --in-pl s/a/b/ f", "writes"},
		{"gofmt --w x.go", "writes"},
		{"go env --w GOFLAGS=x", "writes"},
		{"go vet -vettool=./x ./...", "destroys, reaches the network"},
		{"go build -toolexec=./x ./...", "destroys, reaches the network"},
		{"rg --pre rm x .", "destroys, reaches the network"},
		{"xxd -r -p in out", "writes"},
		{"stdbuf -o0 rm -rf .", "destroys, reaches the network"},
		{"python3 -c import_shutil", "destroys, reaches the network"},
		{"python3 script.py", "writes"},
		{"node -e x", "destroys, reaches the network"},
		{"awk {print} f", "destroys, reaches the network"},
		{"less f", "destroys, reaches the network"},
	} {
		f := strings.Fields(c.cmd)
		if got := Classify(f[0], f[1:]).String(); got != c.want {
			t.Errorf("%s: %s, want %s", c.cmd, got, c.want)
		}
	}
}

// Whatever a command is, it is a kind, and one that is not known to only
// read is never taken to.
func FuzzClassify(f *testing.F) {
	for _, s := range []string{"git -C sub log --oneline", "find . -- -exec rm {} ;", "go test ./...", "rsync -e sh a b", "npm run x",
		"pip install -r x", "tar -xf a", "GIT push -f", "git", "uv", "deno eval 1", "rm"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, line string) {
		words := strings.Split(line, " ")
		k := Classify(words[0], words[1:])
		if removers[strings.ToLower(words[0])] && k.Reads() || shells[strings.ToLower(words[0])] && k.Reads() {
			t.Errorf("%q only reads: %+v", line, k)
		}
		_ = k.String()
	})
}
