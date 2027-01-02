package runner

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/benmyles/atc/internal/gitstore"
)

func TestInstallerExecutableDependency(t *testing.T) {
	for _, test := range []struct {
		path, link, target string
		reuse              bool
	}{
		{"./setup", "", "", true},
		{"./setup", "setup", "actual/install.sh", false},
		{"./scripts/install.sh", "scripts", "actual", false},
	} {
		t.Run(test.path+test.link, func(t *testing.T) {
			f := newFixture(t, "sha1", fmt.Sprintf(`[prepare.web]
command=[%q]
inputs=["src/main.txt"]
outputs=["deps"]
[checks.all]
command=["cat","deps/version"]
prepare=["web"]
`, test.path))
			actual := "setup"
			if test.link != "" {
				actual = "actual/install.sh"
				must(t, os.Symlink(test.target, filepath.Join(f.root, test.link)))
			}
			script := func(version string) {
				f.write(actual, "#!/bin/sh\nmkdir deps\necho "+version+" >deps/version\n")
				must(t, os.Chmod(filepath.Join(f.root, actual), 0755))
			}
			script("A")
			pin := f.pin()
			if r := f.pass(pin, "all"); len(r.Prepared) != 1 || read(t, r.Log) != "A\n" {
				t.Fatalf("initial installer: %+v", r)
			}
			if r := f.pass(pin, "all"); (len(r.Reused) > 0) != test.reuse {
				t.Fatalf("wrong reuse policy: %+v", r)
			}
			script("B")
			if r := f.pass(f.pin(), "all"); len(r.Prepared) != 1 || read(t, r.Log) != "B\n" {
				t.Fatalf("stale executable: %+v", r)
			}
		})
	}
}

func TestWatchedInputs(t *testing.T) {
	root := t.TempDir()
	files := map[string]gitstore.Entry{"src/p/file": {Mode: "100644"}}
	recipe := Recipe{Inputs: []string{"src"}, Prepare: []Step{{Profile: Profile{Inputs: []string{"optional/absent"}}}}}
	check := func(want bool) {
		t.Helper()
		if err := ValidateWatched(root, files, recipe); (err == nil) != want {
			t.Fatalf("validation wanted %v, got %v", want, err)
		}
	}
	check(false)
	path := filepath.Join(root, "src/p/file")
	write(t, path, "x")
	check(true)
	must(t, os.Chmod(path, 0755))
	check(false)
	must(t, os.Chmod(path, 0644))
	extra := filepath.Join(root, "src/.ignored")
	write(t, extra, "ignored")
	check(false)
	must(t, os.Remove(extra))
	check(true)
	must(t, os.Symlink("src", filepath.Join(root, "optional")))
	check(false)
	must(t, os.Remove(filepath.Join(root, "optional")))
	write(t, filepath.Join(root, "optional/absent"), "unexpected")
	check(false)
}

func TestPrepareOwnsOutputs(t *testing.T) {
	f := newFixture(t, "sha1", `[prepare.web]
command=["sh","-ec","mkdir deps out; touch deps/key out/stray"]
outputs=["deps"]
[checks.all]
command=["echo","not run"]
prepare=["web"]
`)
	if r := f.run(f.pin(), "all"); r.Valid || r.Outcome != "setup" || !strings.Contains(r.Diagnostic, "undeclared preparation output") || strings.Contains(read(t, r.Log), "not run") {
		t.Fatalf("undeclared output admitted: %+v", r)
	}
}

func TestRecheckInstalledLinksAfterCheckout(t *testing.T) {
	f := newFixture(t, "sha1", `[prepare.link]
command=["sh","-ec","mkdir deps; if test -f optional; then ln -s ../optional deps/link; else cp src/main.txt deps/link; fi"]
inputs=["src/main.txt"]
outputs=["deps"]
[prepare.dependent]
command=["sh","-ec","test ! -e cache; cp deps/link installed"]
inputs=["src/main.txt"]
outputs=["installed"]
[checks.all]
command=["sh","-ec","cmp deps/link installed; cat installed; mkdir -p cache"]
prepare=["link","dependent"]
caches=["cache"]
`)
	f.write("optional", "optional\n")
	first := f.pin()
	must(t, os.Remove(filepath.Join(f.root, "optional")))
	second := f.pin()
	if r := f.pass(first, "all"); read(t, r.Log) != "optional\n" {
		t.Fatal("initial link missing")
	}
	if r := f.pass(first, "all"); len(r.Reused) != 2 {
		t.Fatal("did not reuse valid installation")
	}
	// Both keys still match at dequeue. Switching revisions removes
	// a link target, so this installation no longer passes validation.
	if r := f.pass(second, "all"); len(r.Prepared) != 2 || read(t, r.Log) != "original\n" {
		t.Fatalf("ran with a broken workspace link: %+v", r)
	}
	if r := f.pass(second, "all"); len(r.Reused) != 2 {
		t.Fatal("did not reuse repaired installation")
	}
}

func TestLogProtectionAcrossCommands(t *testing.T) {
	f := newFixture(t, "sha1", `[prepare.first]
command=["sh","-ec",'printf %s "$SERVICE_TOKEN" >installed; printf fixture-']
env=["SERVICE_TOKEN"]
outputs=["installed"]
[checks.all]
command=["sh","-ec",'test -z "$SERVICE_TOKEN"; printf "value "; cat installed']
prepare=["first"]
`)
	t.Setenv("SERVICE_TOKEN", "fixture-value")
	if r := f.pass(f.pin(), "all"); !r.Redacted || read(t, r.Log) != "[redacted] [redacted]" {
		t.Fatal("a later command logged an installer-only setting")
	}
}

func TestWarmInstallerRequiresWorkingDirectory(t *testing.T) {
	f := newFixture(t, "sha1", `[prepare.web]
cwd="web"
command=["cp","../src/main.txt","installed"]
inputs=["src/main.txt"]
outputs=["web/installed"]
[checks.all]
command=["cat","web/installed"]
prepare=["web"]
`)
	f.write("web/index", "site")
	first := f.pin()
	must(t, os.Remove(filepath.Join(f.root, "web/index")))
	second := f.pin()
	f.pass(first, "all")
	if r := f.pass(first, "all"); len(r.Reused) != 1 {
		t.Fatal("lost valid reuse with cwd")
	}
	if r := f.run(second, "all"); r.Valid || r.Outcome != "setup" || !strings.Contains(r.Diagnostic, "web") || read(t, r.Log) != "" {
		t.Fatalf("warm run ignored missing installer cwd: %+v", r)
	}
	f.pass(first, "all")
}

func TestSensitiveSettings(t *testing.T) {
	dir := t.TempDir()
	secret := "fixture-placeholder"
	longer := secret + "-suffix"
	settings := map[string]string{"DB_PASSWORD": secret, "APP_TOKEN": longer}
	input := "out " + secret + " and " + longer + " ends"
	for i := 0; i < len(input); i++ {
		file, err := os.CreateTemp(dir, "log-")
		must(t, err)
		l := &commandLog{file: file, left: 1024}
		out := protected(l, settings)
		_, err = out.Write([]byte(input[:i]))
		must(t, err)
		_, err = out.Write([]byte(input[i:]))
		must(t, err)
		out.flush()
		must(t, l.close())
		if got := read(t, file.Name()); got != "out [redacted] and [redacted] ends" || !l.redacted {
			t.Fatalf("split %d: %q", i, got)
		}
	}
	f := newFixture(t, "sha1", `[checks.all]
command=["sh","-ec",'echo "$APP_TOKEN"']
env=["APP_TOKEN"]
`)
	t.Setenv("APP_TOKEN", longer)
	r := f.pass(f.pin(), "all")
	if !r.Redacted || read(t, r.Log) != "[redacted]\n" {
		t.Fatalf("explicitly forwarded secret reached log %+v", r)
	}
}

func TestRefuseOutsideEnvironmentAndUnknownState(t *testing.T) {
	f := newFixture(t, "sha1", `[checks.all]
command=["true"]
env=["CACHE_PATH"]
`)
	pin := f.pin()
	link := filepath.Join(t.TempDir(), "alias")
	must(t, os.Symlink(f.root, link))
	t.Setenv("CACHE_PATH", filepath.Join(link, "new"))
	cfg, err := Load(f.root)
	must(t, err)
	if _, err := cfg.Recipe("all"); err == nil {
		t.Fatal("cache aliased live checkout")
	}
	t.Setenv("CACHE_PATH", "isolated")
	q := f.request(pin, "all")
	foreign := f.slot(1, "foreign")
	write(t, foreign, "unrelated")
	if r := Run(context.Background(), q); r.Valid || r.Outcome != "setup" || !strings.Contains(r.Diagnostic, "ownership") {
		t.Fatalf("unowned scratch adopted: %+v", r)
	}
	if err := Cleanup(f.state); err == nil || read(t, foreign) != "unrelated" {
		t.Fatal("removed unowned state")
	}
}

func TestEnvironmentAcceptsSiblingCache(t *testing.T) {
	f := newFixture(t, "sha1", `[checks.all]
command=["sh","-ec",'mkdir -p "$CACHE_PATH"; echo ok > "$CACHE_PATH/result"']
env=["CACHE_PATH"]
`)
	for _, value := range []string{f.root + "-cache", f.root + ".tools/cache", f.root + "-cache:" + f.root + "-more"} {
		if refersToLive(value, f.root) {
			t.Errorf("sibling path mistaken for live tree: %q", value)
		}
	}
	for _, value := range []string{f.root, filepath.Join(f.root, "cache"), "-I" + f.root + "/src", f.root + "-cache:" + f.root + "/inside"} {
		if !refersToLive(value, f.root) {
			t.Errorf("lost reference to live tree: %q", value)
		}
	}
	path := f.root + "-cache"
	t.Setenv("CACHE_PATH", path)
	f.pass(f.pin(), "all")
	if read(t, filepath.Join(path, "result")) != "ok\n" {
		t.Fatal("wrong cache directory")
	}
}

func TestCommandEnvironmentPreservesExactBytes(t *testing.T) {
	f := newFixture(t, "sha1", `[quick]
command=["sh","-ec",'printf %s "$FORMAT_OPTION"']
[checks.all]
command=["sh","-ec",'printf %s "$FORMAT_OPTION"']
env=["FORMAT_OPTION"]
`)
	pin := f.pin()
	const want = "value-\xfe"
	t.Setenv("FORMAT_OPTION", want)
	q := f.request(pin, "all")
	got := Run(context.Background(), q)
	if !got.Valid || read(t, got.Log) != want {
		t.Error("forwarded setting changed in the verification command")
	}
	cfg, err := Load(f.root)
	must(t, err)
	var out bytes.Buffer
	must(t, Quick(context.Background(), f.root, cfg, &out, io.Discard))
	if out.String() != want {
		t.Error("inherited setting changed in the quick command")
	}
	t.Setenv("FORMAT_OPTION", "value-\xff")
	if err := q.Recipe.Validate(); err == nil {
		t.Fatal("different forwarded settings shared a receipt identity")
	}
}

func TestInstallerAndCheckPinEffectiveToolchainSettings(t *testing.T) {
	f := newFixture(t, "sha1", `[prepare.tool]
command=["sh","-ec",'test -n "$RUSTUP_HOME"; touch installed']
inputs=["src/main.txt"]
outputs=["installed"]
[checks.all]
env=["RUSTUP_HOME"]
command=["sh","-ec",'test -z "$RUSTUP_HOME"']
prepare=["tool"]
`)
	home := t.TempDir()
	settings := filepath.Join(home, ".rustup", "settings.toml")
	write(t, settings, "default_toolchain = 'A'\n")
	t.Setenv("HOME", home)
	t.Setenv("RUSTUP_HOME", "")
	must(t, os.Unsetenv("RUSTUP_HOME"))
	pin := f.pin()
	q := f.request(pin, "all")
	f.pass(pin, "all")
	write(t, settings, "default_toolchain = 'updated'\n")
	if err := q.Recipe.Validate(); err == nil {
		t.Error("check-only override hid installer toolchain change")
	}
	if r := Run(context.Background(), q); r.Valid || r.Outcome != "setup" {
		t.Errorf("ran a recipe with a different installer toolchain: %+v", r)
	}
	f.pass(pin, "all")
}

func TestResolvedPATHDoesNotCreateExtraEntries(t *testing.T) {
	f := newFixture(t, "sha1", `[checks.all]
command=["sh","-ec","test -z \"$(command -v fixture-only)\""]
`)
	pin := f.pin()
	f.write("fixture-only", "#!/bin/sh\nexit 1\n")
	must(t, os.Chmod(filepath.Join(f.root, "fixture-only"), 0755))
	dir := t.TempDir()
	target := filepath.Join(dir, "bin:") + f.root
	must(t, os.MkdirAll(target, 0700))
	alias := filepath.Join(dir, "alias")
	must(t, os.Symlink(target, alias))
	t.Setenv("PATH", alias+":"+os.Getenv("PATH"))
	f.pass(pin, "all")
}

func TestGitOutputBound(t *testing.T) {
	// io.Copy must not see an unbounded promoted ReaderFrom.
	out := &gitOutput{overflow: true}
	n, err := io.Copy(out, io.LimitReader(bytes.NewBufferString("data"), 4))
	if err != nil || n != 4 || out.buf.Len() != 0 {
		t.Fatal("git response cap bypassed")
	}
}

func FuzzRelativePaths(f *testing.F) {
	for _, s := range []string{"../outside", "/tmp", "a/.git/config", "safe/new file", "a\nb", "a/b/../c", ".", "git~1/x", "\xff"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !localPath(s) {
			return
		}
		if !utf8.ValidString(s) || !filepath.IsLocal(s) || filepath.Clean(s) != s || s == "." || strings.ContainsRune(s, 0) {
			t.Fatalf("invalid path accepted: %q", s)
		}
		for _, part := range strings.Split(s, "/") {
			if strings.EqualFold(strings.TrimRight(part, " ."), ".git") || part == ".." {
				t.Fatalf("ambiguous path: %q", s)
			}
		}
	})
}
