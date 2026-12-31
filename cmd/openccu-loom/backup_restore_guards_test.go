// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/datalock"
	"github.com/SukramJ/openccu-loom/internal/secret"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

func restoreInto(dataDir, archive string, flags ...string) (string, error) {
	var stderr bytes.Buffer
	args := append([]string{"restore", "--data-dir", dataDir}, flags...)
	err := runBackup(append(args, archive), io.Discard, &stderr)
	return stderr.String(), err
}

// TestBackupRestoreAsksBeforeAnUnencryptedArchive pins that an installation
// with a master key, whose own backups are encrypted, takes an unencrypted
// archive only when the operator says so.
func TestBackupRestoreAsksBeforeAnUnencryptedArchive(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "plain.tar.gz")
	buildPlaintextBackup(t, archive, []backupFile{{name: "state/openccu-loom.db", data: seededDBBytes(t)}}, 0)

	dir := t.TempDir()
	key, err := secret.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := secret.WriteKeyFile(filepath.Join(dir, secret.KeyFileName), key); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreInto(dir, archive); err == nil || !strings.Contains(err.Error(), "--allow-unencrypted") {
		t.Fatalf("restore = %v, want a refusal that names --allow-unencrypted", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "openccu-loom.db")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the refused restore left a database behind (%v)", err)
	}
	if _, err := restoreInto(dir, archive, "--allow-unencrypted"); err != nil {
		t.Errorf("restore with the flag: %v", err)
	}

	// A malformed key is a key the operator meant to use.
	t.Setenv(secret.EnvKeyVar, "not a key")
	if _, err := restoreInto(t.TempDir(), archive); err == nil {
		t.Error("restored without a question although the configured key is malformed")
	}
}

// TestBackupRestoreRefusesKeyFiles pins that no archive replaces the master
// key, whatever the flags.
func TestBackupRestoreRefusesKeyFiles(t *testing.T) {
	for _, name := range []string{"secret.key", "secret.key.next", "secret.key.tmp", "Secret.Key", "sub/secret.key"} {
		archive := filepath.Join(t.TempDir(), "key.tar.gz")
		buildPlaintextBackup(t, archive, []backupFile{{name: "state/" + name, data: []byte("theirs")}}, 0)
		dir := t.TempDir()
		keyFile := filepath.Join(dir, secret.KeyFileName)
		if err := os.WriteFile(keyFile, []byte("ours"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := restoreInto(dir, archive, "--force", "--allow-unencrypted"); err == nil || !strings.Contains(err.Error(), "master key file") {
			t.Errorf("%s: restore = %v, want a refusal", name, err)
		}
		if got, _ := os.ReadFile(keyFile); string(got) != "ours" { //nolint:gosec // test path
			t.Errorf("%s: the key file now reads %q", name, got)
		}
	}
}

// TestBackupRestoreNeedsTheDataDirectory pins that a restore does not run
// beside the daemon, and that an archive that carries the lock file or a
// write-ahead log, as earlier versions wrote the former, leaves both alone.
func TestBackupRestoreNeedsTheDataDirectory(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "b.tar.gz")
	buildPlaintextBackup(t, archive, []backupFile{
		{name: "state/" + datalock.FileName, data: []byte("lock of the archive")},
		{name: "state/openccu-loom.db", data: seededDBBytes(t)},
		{name: "state/openccu-loom.db-wal", data: []byte("log of the archive")},
	}, 0)
	dir := t.TempDir()
	lock, err := datalock.Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restoreInto(dir, archive); !errors.Is(err, datalock.ErrHeld) {
		t.Fatalf("restore under a running daemon = %v, want ErrHeld", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreInto(dir, archive); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, datalock.FileName)); strings.Contains(string(raw), "archive") { //nolint:gosec // test path
		t.Error("the restore replaced the lock file")
	}
	if _, err := os.Stat(filepath.Join(dir, "openccu-loom.db-wal")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the restore placed a write-ahead log (%v)", err)
	}
}

// TestBackupRestoreRefusesTwoEntriesForOneFile pins that the original survives
// an archive that names a file twice and fails later.
func TestBackupRestoreRefusesTwoEntriesForOneFile(t *testing.T) {
	for _, second := range []string{"state/openccu-loom.db", "state/./openccu-loom.db", "state/OpenCCU-loom.db"} {
		dir := t.TempDir()
		live := filepath.Join(dir, "openccu-loom.db")
		if err := os.WriteFile(live, []byte("ORIGINAL"), 0o600); err != nil {
			t.Fatal(err)
		}
		archive := filepath.Join(t.TempDir(), "twice.tar.gz")
		db := seededDBBytes(t)
		buildPlaintextBackup(t, archive, []backupFile{{name: "state/openccu-loom.db", data: db}, {name: second, data: db}}, 0)
		if _, err := restoreInto(dir, archive, "--force"); err == nil || !strings.Contains(err.Error(), "same file") {
			t.Errorf("%s: restore = %v, want a refusal", second, err)
		}
		if got, _ := os.ReadFile(live); string(got) != "ORIGINAL" { //nolint:gosec // test path
			t.Errorf("%s: the original database is gone", second)
		}
	}
	if dest, err := safeDataDirJoin("/data", "x/.."); err == nil {
		t.Errorf("safeDataDirJoin accepts the data directory itself: %s", dest)
	}
}

// TestCommitRestoreRollsBackInReverse pins the order of the rollback with a
// target that was moved away twice.
func TestCommitRestoreRollsBackInReverse(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("commit-failure induction relies on Unix rename semantics")
	}
	dir := t.TempDir()
	live := filepath.Join(dir, "a")
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("a", "ORIGINAL")
	err := commitRestore([]stagedRestoreFile{
		{live: live, tempPath: write("t1", "first")},
		{live: live, tempPath: write("t2", "second")},
		{live: filepath.Join(dir, "b"), tempPath: filepath.Join(dir, "missing")},
	})
	if err == nil {
		t.Fatal("the commit succeeded although a staged file is missing")
	}
	if got, _ := os.ReadFile(live); string(got) != "ORIGINAL" { //nolint:gosec // test path
		t.Errorf("after the rollback the file reads %q", got)
	}
}

// TestStageEntryCountsWhatItWrites pins the total limit for entries whose
// content is not read from the archive, such as the holes of a sparse one.
func TestStageEntryCountsWhatItWrites(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if _, err := stageEntry(strings.NewReader("12345"), "x", filepath.Join(dir, "x"), 4); !errors.Is(err, errBackupTooLarge) {
		t.Errorf("five bytes with four left = %v, want errBackupTooLarge", err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".restore-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	sf, err := stageEntry(strings.NewReader("12345"), "x", filepath.Join(dir, "x"), 5)
	if err != nil || sf.size != 5 {
		t.Errorf("five bytes with five left = %d, %v", sf.size, err)
	}
}

// TestBackupRestoreLimitsTheTotalOfSparseEntries runs that limit through a
// restore: an archive whose sparse entries unpack to more than the total.
func TestBackupRestoreLimitsTheTotalOfSparseEntries(t *testing.T) {
	orig := maxBackupDecompressed
	maxBackupDecompressed = 64 << 10
	defer func() { maxBackupDecompressed = orig }()

	archive := filepath.Join(t.TempDir(), "sparse.tar.gz")
	f, err := os.Create(archive) //nolint:gosec // test path
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	for _, name := range []string{"state/a", "state/b"} {
		// One hole of 48 KiB and no data: a PAX 0.1 sparse entry. The tar
		// writer refuses these records, so the two headers are put together
		// from what it does write.
		var pax strings.Builder
		for _, kv := range [][2]string{{"GNU.sparse.major", "0"}, {"GNU.sparse.minor", "1"}, {"GNU.sparse.name", name}, {"GNU.sparse.size", "49152"}, {"GNU.sparse.numblocks", "1"}, {"GNU.sparse.map", "49152,0"}} {
			pax.WriteString(paxRecord(kv[0], kv[1]))
		}
		records := pax.String()
		var block bytes.Buffer
		tw := tar.NewWriter(&block)
		if err := tw.WriteHeader(&tar.Header{Name: "pax", Mode: 0o600, Size: int64(len(records)), Format: tar.FormatUSTAR}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(records)); err != nil {
			t.Fatal(err)
		}
		if err := tw.Flush(); err != nil {
			t.Fatal(err)
		}
		raw := block.Bytes()
		raw[156] = tar.TypeXHeader
		copy(raw[148:156], "        ")
		sum := 0
		for _, b := range raw[:512] {
			sum += int(b)
		}
		copy(raw[148:156], []byte{
			'0' + byte(sum>>15&7), '0' + byte(sum>>12&7), '0' + byte(sum>>9&7),
			'0' + byte(sum>>6&7), '0' + byte(sum>>3&7), '0' + byte(sum&7), 0, ' ',
		})
		if err := tw.WriteHeader(&tar.Header{Name: "file", Mode: 0o600, Format: tar.FormatUSTAR}); err != nil {
			t.Fatal(err)
		}
		if _, err := gz.Write(block.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := gz.Write(make([]byte, 1024)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreInto(t.TempDir(), archive); !errors.Is(err, errBackupTooLarge) {
		t.Errorf("restore of 96 KiB of holes with a limit of 64 KiB = %v, want errBackupTooLarge", err)
	}
}

func paxRecord(k, v string) string {
	body := " " + k + "=" + v + "\n"
	for n := len(body); ; {
		s := strconv.Itoa(n) + body
		if len(s) == n {
			return s
		}
		n = len(s)
	}
}

// TestBackupRestoreEndsSessions pins that nobody is signed in after a restore
// and that the command says whose accounts are valid now.
func TestBackupRestoreEndsSessions(t *testing.T) {
	src := filepath.Join(t.TempDir(), "openccu-loom.db")
	seedDB(t, src)
	db, err := sqlite.Open(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `INSERT INTO auth_sessions (id, subject, scheme, role, created_unix, expires_unix)
		VALUES ('s', 'alice', 'password', 'admin', 1, 9999999999)`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	archive := filepath.Join(t.TempDir(), "s.tar.gz")
	buildPlaintextBackup(t, archive, []backupFile{{name: "state/openccu-loom.db", data: cleanDBBytes(t, src)}}, 0)

	dir := t.TempDir()
	said, err := restoreInto(dir, archive)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(said, "API tokens are those of the backup") {
		t.Errorf("the restore does not name the restored accounts: %q", said)
	}
	db, err = sqlite.Open(t.Context(), filepath.Join(dir, "openccu-loom.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM auth_sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d session(s) survived the restore", n)
	}
}

// TestBackupCreateLeavesOutKeysAndLock pins what a backup never carries.
func TestBackupCreateLeavesOutKeysAndLock(t *testing.T) {
	useBackupTestKey(t)
	dir := t.TempDir()
	seedDB(t, filepath.Join(dir, "openccu-loom.db"))
	for _, name := range []string{"secret.key", "secret.key.next", "secret.key.tmp", datalock.FileName, "openccu-loom.db" + sqlite.MigrationLockSuffix, "kept.json"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(t.TempDir(), "b.tar.gz")
	// An existing file with a wider mode must not pass that mode on.
	if err := os.WriteFile(out, nil, 0o644); err != nil { //nolint:gosec // the point of the test
		t.Fatal(err)
	}
	if err := runBackup([]string{"create", "--config", writeDataDirConfig(t, dir), "--out", out}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	names := strings.Join(archiveEntryNames(t, out), " ")
	if strings.Contains(names, "secret.key") || strings.Contains(names, ".lock") || !strings.Contains(names, "state/kept.json") {
		t.Errorf("archive entries: %s", names)
	}
	assertPrivate(t, out)
}

func assertPrivate(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("%s has mode %o, want 600", filepath.Base(path), info.Mode().Perm())
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".*.tmp-*")); len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

// TestPrivateFileKeepsTheOldOneUntilItIsComplete pins the replacement: an
// aborted write changes nothing, a link is followed, a device is written to.
func TestPrivateFileKeepsTheOldOneUntilItIsComplete(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil { //nolint:gosec // the point of the test
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symbolic links here")
	}
	for _, commit := range []bool{false, true} {
		f, err := createPrivateFile(link)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString("new"); err != nil {
			t.Fatal(err)
		}
		want := "old"
		if commit {
			want = "new"
			if err := f.Commit(); err != nil {
				t.Fatal(err)
			}
		}
		f.Abort()
		if got, _ := os.ReadFile(target); string(got) != want { //nolint:gosec // test path
			t.Errorf("commit %t: the target reads %q, want %q", commit, got, want)
		}
	}
	assertPrivate(t, target)
	f, err := createPrivateFile(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Commit(); err != nil {
		t.Errorf("write to %s: %v", os.DevNull, err)
	}
}

// TestBackupWithTheConfigInTheDataDirectory pins that a backup whose config.yaml
// lies in the data directory brings the file back, with --config and with
// --data-dir alone, and that two different files for one place are refused.
func TestBackupWithTheConfigInTheDataDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "openccu-loom.db"), seededDBBytes(t), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.yaml")
	content := []byte("data_dir: " + strconv.Quote(dir) + "\n")
	if err := os.WriteFile(cfg, content, 0o600); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	own := filepath.Join(out, "own.tar.gz")
	if err := runBackup([]string{"create", "--config", cfg, "--out", own}, io.Discard, io.Discard); err != nil {
		t.Fatalf("create: %v", err)
	}
	forged := filepath.Join(out, "forged.tar.gz")
	db := backupFile{name: "state/openccu-loom.db", data: seededDBBytes(t)}
	buildPlaintextBackup(t, forged, []backupFile{{name: "state/config.yaml", data: content}, db, {name: "config.yaml", data: []byte("x: 1\n")}}, 0)
	restore := func(archive string) error {
		return runBackup([]string{"restore", "--force", "--config", cfg, archive}, io.Discard, io.Discard)
	}
	byDataDir := func(archive string) error {
		_, err := restoreInto(dir, archive, "--force")
		return err
	}
	for name, restore := range map[string]func(string) error{"--config": restore, "--data-dir": byDataDir} {
		if err := os.WriteFile(cfg, append(bytes.Clone(content), "# changed\n"...), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := restore(own); err != nil {
			t.Errorf("restore with %s: %v", name, err)
		}
		if got, _ := os.ReadFile(cfg); !bytes.Equal(got, content) { //nolint:gosec // test path
			t.Errorf("%s: config.yaml reads %q", name, got)
		}
	}
	if err := restore(forged); err == nil || !strings.Contains(err.Error(), "name the same file") {
		t.Errorf("restore of two different files for one place = %v, want a refusal", err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".restore-*")); len(left) > 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}
