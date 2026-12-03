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
