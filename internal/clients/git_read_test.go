package clients

import "testing"

func TestLFSInspection(t *testing.T) {
	for _, shell := range []bool{false, true} {
		for _, bin := range []string{"git lfs", "git-lfs"} {
			for _, args := range []string{"ls-files --long", "status", "pointer --check --file=asset", "logs", "logs last", "help track", "track --help", "track -h", "logs -h", "logs --help"} {
				if _, blocked, _, err := inspectShell(bin+" "+args, shell); err != nil || blocked {
					t.Errorf("blocked %s %s (PowerShell=%t)", bin, args, shell)
				}
			}
			for _, args := range []string{"track", "track --dry-run asset", "track --help=false", "track asset", "logs clear", "logs boomtown", "pull", "install"} {
				if _, blocked, _, err := inspectShell(bin+" "+args, shell); err != nil || !blocked {
					t.Errorf("allowed %s %s (PowerShell=%t)", bin, args, shell)
				}
			}
		}
	}
}

func TestGitWritesInInspectionCommands(t *testing.T) {
	for _, command := range []string{
		"git fsck --l", "git fsck-objects --lost", "git fsck --full --lost-f",
		`git diff --output="patch file"`, `git log "--output=$patch"`, `git show --output="$patch"`,
		`git hash-object -'w' sample`, "git hash-object --path -- -w sample",
		"env -u GIT_DIR git add .", "env -C repo git lfs track", `env GIT_DIR="$repo" git add .`,
		`git --attr-source=$commit status`, `git --git-dir="$root"/$suffix status`,
		`git --work-tree="$root" "$verb"`, `git --attr-source="$(git add .)" status`,
	} {
		if _, blocked, _, err := inspectShell(command, false); err != nil || !blocked {
			t.Errorf("allowed %q", command)
		}
	}
	for _, command := range []string{
		"git fsck --full", "git fsck --no-lost-found", "git hash-object -- -w",
		`git diff -- --output="patch file"`, `git log --format="%h %s"`, `git diff -- "$file"`,
		"env -u GIT_DIR git status", "env -C repo git lfs ls-files", `env GIT_DIR="$repo" git status`,
	} {
		if _, blocked, _, err := inspectShell(command, false); err != nil || blocked {
			t.Errorf("blocked %q", command)
		}
	}
}

func TestPowerShellQuotedGit(t *testing.T) {
	for command, want := range map[string]string{
		`& 'C:\Program Files\Git\cmd\git.exe' lfs track`:               "direct-git",
		`& "C:\Program Files\Git\cmd\git-lfs.exe" pull`:                "direct-git",
		`git.exe diff "--output=$file"`:                                "direct-git",
		`git fsck '--lost'`:                                            "direct-git",
		`git reflog "delete" "HEAD@{0}"`:                               "direct-git",
		`git reflog "$operation" "HEAD@{0}"`:                           "direct-git",
		`git status; & 'C:\Program Files\Git\cmd\git.exe' add .`:       "direct-git",
		`git hash-object '-w' sample`:                                  "direct-git",
		`git.exe -C 'source tree' lfs ls-files`:                        "other",
		`& 'C:\Program Files\Git\cmd\git.exe' -C 'source tree' status`: "other",
		`Write-Output 'git lfs track'`:                                 "other",
		`Write-Output 'example; git add .'`:                            "other",
		`git -C "$tree" diff -- "x&y"`:                                 "other",
		`git diff -- '--output=name'`:                                  "other",
	} {
		ev := decode(t, "claude", message("claude", "PreToolUse", "PowerShell", fields{"command": command}))
		if ev.Kind != want {
			t.Errorf("%q got %s, want %s", command, ev.Kind, want)
		}
	}
}

func TestGitInspectionAndHelpOnly(t *testing.T) {
	reads := []string{
		"git sparse-checkout list", "git bundle list-heads ../history.bundle",
		"git bundle verify ../history.bundle", "git tag -n", "git tag -n9 --list v1",
		"git submodule --quiet status", "git submodule -q status --recursive",
		"git branch --help", "git commit -h", "git -C repo checkout --help",
		"git hook -h", "git hook --help",
		"git lfs -h", "git-lfs -h", "git show-index", "git stripspace --strip-comments",
		"git archive -l", "git archive --list", "git --list-cmds=main",
		"git tag --verify v1", "git tag -v v1 v2", "git tag -v -- v1",
		"git archive -h", "git maintenance --help", "git pack-refs -h",
		"git merge-file -h", "git update-ref --help", "git format-patch -h", "git request-pull --help",
		"git --attr-source HEAD check-attr filter -- data.bin",
		`git --attr-source="$commit" check-attr filter -- data.bin`,
		`git --git-dir="$root/.git" --work-tree="$root" status`,
		"git branch -il 'M*'", "git branch -ql", "git tag -ln1", "git tag -lin2 'V*'",
		"git symbolic-ref -q --short -- HEAD",
		"git config -f.git/config --list", "git config -lz", "git config -zl",
		"git config --show-names --list", "git lfs -v", "git-lfs -v",
	}
	writes := []string{
		"git sparse-checkout set src", "git bundle create history.bundle --all",
		"git bundle unbundle history.bundle", "git tag -nlatest", "git tag -n9 -d v1",
		"git tag -n9 new-tag", "git branch -n", "git submodule --quiet update",
		"git submodule -q init", "git alias --help", "git commit --help=false",
		"git checkout -- --help", "git commit -h && git add .",
		"git hook run pre-push", "git hook --help=false", "git hook -h && git hook run pre-push",
		"git archive --list -o out", "git archive --output=out HEAD", "git archive -l HEAD",
		"git --list-cmds=main add .", "git lfs -h pull", "git-lfs -h install",
		"git branch -v new", "git tag -v -d v1", "git tag --verify -f v1", "git branch --verify new",
		"git maintenance run", "git pack-refs --all", "git merge-file a b c",
		"git update-ref refs/heads/other HEAD", "git format-patch HEAD^", "git request-pull -h extra",
		"git --attr-source HEAD add data.bin", `git --attr-source="$commit" lfs track`,
		`git --git-dir="$root/.git" --work-tree="$root" checkout main`,
		"git branch -i new", "git branch -q new", "git branch -ild main",
		"git tag -i new", "git tag -ln1 -d v1", "git tag -lna v1",
		"git symbolic-ref -- HEAD refs/heads/new",
		"git config -f.git/config user.name value", "git config -fz user.name value",
		"git config --show-names --unset user.name", "git lfs -v install", "git-lfs -v track",
	}
	for _, bin := range []string{"git lfs ", "git-lfs "} {
		for _, verb := range []string{"fetch", "install", "pull", "checkout", "push", "migrate", "untrack", "lock", "fsck",
			"clean", "smudge", "filter-process", "standalone-file", "dedup", "ext",
			"post-checkout", "post-commit", "post-merge", "pre-push"} {
			reads = append(reads, bin+verb+" --help", bin+verb+" -h")
			writes = append(writes, bin+verb, bin+verb+" --help=false", bin+verb+" -- --help")
		}
		writes = append(writes, bin+"custom --help", bin+"pull --help && git add .")
	}
	for _, powershell := range []bool{false, true} {
		for _, tc := range []struct {
			commands []string
			block    bool
		}{{reads, false}, {writes, true}} {
			for _, command := range tc.commands {
				if _, blocked, _, err := inspectShell(command, powershell); err != nil || blocked != tc.block {
					t.Errorf("%q (PowerShell=%t): blocked %t, want %t, error %v", command, powershell, blocked, tc.block, err)
				}
			}
		}
	}
}
