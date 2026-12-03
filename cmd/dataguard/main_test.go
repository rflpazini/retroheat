package main

import (
	"archive/tar"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsZeroSHA(t *testing.T) {
	t.Parallel()
	if !isZeroSHA("0000000000000000000000000000000000000000") {
		t.Error("the 40-zero placeholder was not recognised")
	}
	for _, s := range []string{"", "0", "e5b5523", "00e5b55230000"} {
		if isZeroSHA(s) {
			t.Errorf("isZeroSHA(%q) = true, want false", s)
		}
	}
}

func TestUntarRefusesToEscapeTheDestination(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	body := []byte("{}")
	if err := tw.WriteHeader(&tar.Header{Name: "../escape.json", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	dest := t.TempDir()
	if err := untar(&buf, dest); err == nil {
		t.Fatal("untar accepted an entry that escapes the destination")
	}
	if _, err := os.Stat(filepath.Join(dest, "..", "escape.json")); err == nil {
		t.Error("the escaping file was written")
	}
}

func TestUntarWritesRegularFilesUnderTheDestination(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	body := []byte(`{"id":"x"}`)
	if err := tw.WriteHeader(&tar.Header{Name: "data/history/", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	if err := tw.WriteHeader(&tar.Header{Name: "data/history/x-ps2.json", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	dest := t.TempDir()
	if err := untar(&buf, dest); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "data", "history", "x-ps2.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(body) {
		t.Errorf("file body = %q, want %q", got, body)
	}
}

// writeData writes data/<name> files under a new directory, the repository.
func writeData(t *testing.T, files map[string]string) (repo, data string) {
	t.Helper()
	repo = t.TempDir()
	data = filepath.Join(repo, "data")
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(data, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return repo, data
}

const listsACode = `{"as_of":"2026-12-03","codes":{"0000002001005":{"id":"a-ps2"}}}`

// Barcodes live only in the database: data that lists one is refused before
// any comparison, even on a branch's first push, where nothing else is
// checked.
func TestRunRefusesDataThatListsACode(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{"barcodes.json": listsACode, "scanned.json": `{"schema":1,"games":[],"codes":{"0000002001005":{"status":"matched"}}}`} {
		_, data := writeData(t, map[string]string{name: body})
		var stdout, stderr bytes.Buffer
		if code := run([]string{"-before", "0000000000000000000000000000000000000000", "-after-dir", data}, &stdout, &stderr); code != 1 {
			t.Errorf("%s with a code: exit %d, want 1\n%s%s", name, code, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String(), name+": lists 1 codes") || strings.Contains(stdout.String()+stderr.String(), "0000002001005") {
			t.Errorf("%s: output should count the codes, never name one:\n%s%s", name, stdout.String(), stderr.String())
		}
	}
	_, data := writeData(t, map[string]string{"barcodes.json": `{"as_of":"2026-12-03","codes":{}}`})
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-before", "0000000000000000000000000000000000000000", "-after-dir", data}, &stdout, &stderr); code != 0 {
		t.Errorf("an empty index: exit %d: %s", code, stderr.String())
	}
}

// git runs git in repo, failing the test when it fails.
func git(t *testing.T, repo string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Between two revisions, the newer one may list no code either, even when
// the data did not change between them, and no Data-Reset trailer lets one
// through.
func TestRunRefusesARevisionWhoseDataListsACode(t *testing.T) {
	t.Parallel()
	repo, _ := writeData(t, map[string]string{"barcodes.json": listsACode})
	git(t, repo, "init", "-q")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "data")
	before := git(t, repo, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(repo, "README"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "docs\n\nData-Reset: testing")
	after := git(t, repo, "rev-parse", "HEAD")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-repo", repo, "-before", before, "-after", after}, &stdout, &stderr); code != 1 {
		t.Errorf("exit %d, want 1\n%s%s", code, stdout.String(), stderr.String())
	}
}

func TestRunRefusesAnUnclearRequest(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		nil,
		{"-before", "HEAD"},
		{"-before", "HEAD", "-after", "HEAD", "-after-dir", "data"},
		{"-no-such-flag"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 2 {
			t.Errorf("run(%q) = %d, want 2", args, code)
		}
	}
}

// history writes one tracked game's history with the given daily points.
func history(t *testing.T, repo string, dates ...string) {
	t.Helper()
	dir := filepath.Join(repo, "data", "history")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	points := make([]string, len(dates))
	for i, d := range dates {
		points[i] = `{"d":"` + d + `","r":"d","loose":1000,"cib":null,"new":null,"nl":1,"nc":0,"nn":0}`
	}
	body := `{"id":"a-ps2","points":[` + strings.Join(points, ",") + `]}`
	if err := os.WriteFile(filepath.Join(dir, "a-ps2.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// commit commits everything in repo and returns the new revision.
func commit(t *testing.T, repo, message string) string {
	t.Helper()
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", message)
	return git(t, repo, "rev-parse", "HEAD")
}

// The comparison itself: a revision with no data has nothing to lose, data
// that did not change is not read, a deleted history file is refused unless a
// Data-Reset trailer in the range allows it, and a directory that keeps every
// point and adds one passes.
func TestRunComparesTheDataOfTwoRevisions(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	if err := os.WriteFile(filepath.Join(repo, "README"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty := commit(t, repo, "no data yet")
	history(t, repo, "2026-12-01")
	collected := commit(t, repo, "first collection")
	if err := os.WriteFile(filepath.Join(repo, "README"), []byte("b"), 0o600); err != nil {
		t.Fatal(err)
	}
	docs := commit(t, repo, "docs")
	if err := os.RemoveAll(filepath.Join(repo, "data")); err != nil {
		t.Fatal(err)
	}
	lost := commit(t, repo, "lose the data")
	reset := commit(t, repo, "start over\n\nData-Reset: testing")

	more := t.TempDir()
	history(t, more, "2026-12-01", "2026-12-02")

	for _, c := range []struct {
		name string
		args []string
		code int
		out  string
	}{
		{"no data before", []string{"-before", empty, "-after", collected}, 0, "nothing to compare"},
		{"data unchanged", []string{"-before", collected, "-after", docs}, 0, "unchanged between"},
		{"data lost", []string{"-before", collected, "-after", lost}, 1, "history/a-ps2.json"},
		{"loss allowed", []string{"-before", collected, "-after", reset}, 0, "allowed by a Data-Reset trailer"},
		{"a point added", []string{"-before", collected, "-after-dir", filepath.Join(more, "data")}, 0, "1 added, 0 violations"},
		{"unknown revision", []string{"-before", "no-such-rev", "-after", collected}, 2, ""},
		{"unknown newer revision", []string{"-before", collected, "-after", "no-such-rev"}, 2, ""},
		{"unknown revision against a directory", []string{"-before", "no-such-rev", "-after-dir", filepath.Join(more, "data")}, 2, ""},
	} {
		var stdout, stderr bytes.Buffer
		code := run(append([]string{"-repo", repo}, c.args...), &stdout, &stderr)
		if code != c.code || !strings.Contains(stdout.String(), c.out) {
			t.Errorf("%s: exit %d, want %d with %q in\n%s%s", c.name, code, c.code, c.out, stdout.String(), stderr.String())
		}
	}
}

// In a pull request the question is whether merging it would put a code in
// data/: -codes-at names the merge result, while the loss check still
// compares the base with the branch. A branch cut while data/ still listed
// codes passes when it never touched data/, and fails when it adds one.
func TestRunJudgesCodesAtTheMergeResult(t *testing.T) {
	t.Parallel()
	repo, data := writeData(t, map[string]string{"barcodes.json": listsACode})
	git(t, repo, "init", "-q", "-b", "main")
	old := commit(t, repo, "data that still lists codes")
	if err := os.WriteFile(filepath.Join(data, "barcodes.json"), []byte(`{"as_of":"2026-12-03","codes":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	base := commit(t, repo, "barcodes live only in the database")

	git(t, repo, "switch", "-q", "-c", "docs", old)
	if err := os.WriteFile(filepath.Join(repo, "README"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	docs := commit(t, repo, "docs")
	git(t, repo, "switch", "-q", "--detach", base)
	git(t, repo, "merge", "-q", "--no-ff", "--no-edit", docs)
	docsMerged := git(t, repo, "rev-parse", "HEAD")

	git(t, repo, "switch", "-q", "-c", "codes", base)
	if err := os.WriteFile(filepath.Join(data, "barcodes.json"), []byte(listsACode), 0o600); err != nil {
		t.Fatal(err)
	}
	codes := commit(t, repo, "put a code back")
	git(t, repo, "switch", "-q", "--detach", base)
	git(t, repo, "merge", "-q", "--no-ff", "--no-edit", codes)
	codesMerged := git(t, repo, "rev-parse", "HEAD")

	for _, c := range []struct {
		name string
		args []string
		code int
	}{
		{"an old branch that never touched data/", []string{"-before", base, "-after", docs, "-codes-at", docsMerged}, 0},
		{"the same branch judged at its own head", []string{"-before", base, "-after", docs}, 1},
		{"a branch that adds a code", []string{"-before", base, "-after", codes, "-codes-at", codesMerged}, 1},
		{"an unknown merge result", []string{"-before", base, "-after", docs, "-codes-at", "no-such-rev"}, 2},
	} {
		var stdout, stderr bytes.Buffer
		if got := run(append([]string{"-repo", repo}, c.args...), &stdout, &stderr); got != c.code {
			t.Errorf("%s: exit %d, want %d\n%s%s", c.name, got, c.code, stdout.String(), stderr.String())
		}
	}
}
