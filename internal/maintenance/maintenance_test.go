package maintenance

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dgarciacampelo/tagoio-handler/internal/bucket"
	"github.com/dgarciacampelo/tagoio-handler/internal/devices"
	"github.com/dgarciacampelo/tagoio-handler/internal/store"
	"github.com/dgarciacampelo/tagoio-handler/internal/tagoio"
	"github.com/dgarciacampelo/tagoio-handler/internal/testutil"
)

// newTestService creates the service over an empty database in a folder of its own, with a fake TagoIO account and
// without the pauses between calls. The log goes to the returned buffer.
func newTestService(t *testing.T, backupsToKeep int) (*Service, *store.Store, *testutil.FakeTagoIO, *bytes.Buffer) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "database.sqlite3")
	db, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	output := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(output, nil))
	fake := testutil.NewFakeTagoIO(t)
	registry := devices.NewRegistry(db, fake.Client(), "MASTER-", log)
	s := New(db, fake.Client(), registry, bucket.New(fake.Client(), registry, nil, log), log, time.UTC, path, backupsToKeep)
	s.pause = func(ctx context.Context, _ time.Duration) bool { return ctx.Err() == nil }
	return s, db, fake, output
}

// backupFiles returns the names in the backup folder that aren't the live database.
func backupFiles(t *testing.T, s *Service) []string {
	t.Helper()
	entries, err := os.ReadDir(s.backupDir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "database.sqlite3") {
			names = append(names, entry.Name())
		}
	}
	return names
}

// restore extracts the database of a backup archive, as the README says, and opens it.
func restore(t *testing.T, archive string) *store.Store {
	t.Helper()
	reader, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatalf("opening the archive: %v", err)
	}
	defer reader.Close()
	if len(reader.File) != 1 || reader.File[0].Name != strings.TrimSuffix(filepath.Base(archive), ".zip")+".sqlite3" {
		t.Fatalf("archive entries = %+v; want only the database, named like the archive", reader.File)
	}
	entry, err := reader.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer entry.Close()
	path := filepath.Join(t.TempDir(), "database.sqlite3")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, entry); err != nil {
		t.Fatalf("extracting: %v", err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatalf("opening the restored database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestBackupWritesAnArchiveThatRestores(t *testing.T) {
	ctx := context.Background()
	s, db, _, _ := newTestService(t, 30)
	if err := db.UpsertDevice(ctx, store.Device{PoolCode: 100001, DeviceID: "dev-a", Token: "tok-a"}); err != nil {
		t.Fatal(err)
	}

	s.Backup(ctx, false)

	files := backupFiles(t, s)
	if len(files) != 1 || !strings.HasPrefix(files[0], backupPrefix) || !strings.HasSuffix(files[0], ".zip") {
		t.Fatalf("backup folder = %v; want one archive and no leftovers", files)
	}
	registered, err := restore(t, filepath.Join(s.backupDir, files[0])).Devices(ctx)
	if err != nil || len(registered) != 1 || registered[0].Token != "tok-a" {
		t.Fatalf("restored devices = %+v, %v; want the one stored, with its token", registered, err)
	}
	if n, _ := db.PendingBackupRows(ctx); n != 0 {
		t.Fatalf("pending rows = %d; want 0 after the backup", n)
	}
}

func TestBackupIsSkippedWhenNothingChanged(t *testing.T) {
	ctx := context.Background()
	s, _, _, _ := newTestService(t, 30)

	s.Backup(ctx, false)
	if files := backupFiles(t, s); len(files) != 0 {
		t.Fatalf("backup folder = %v; want no archive when nothing changed", files)
	}
	s.Backup(ctx, true)
	if files := backupFiles(t, s); len(files) != 1 {
		t.Fatalf("backup folder = %v; want an archive when forced", files)
	}
}

func TestAFailedBackupStaysPending(t *testing.T) {
	ctx := context.Background()
	s, db, _, output := newTestService(t, 30)
	if err := db.UpsertDevice(ctx, store.Device{PoolCode: 100001, DeviceID: "dev-a", Token: "tok-a"}); err != nil {
		t.Fatal(err)
	}
	s.backupDir = filepath.Join(s.backupDir, "missing")

	s.Backup(ctx, false)

	if n, _ := db.PendingBackupRows(ctx); n != 1 {
		t.Fatalf("pending rows = %d; want 1, so the next backup includes the change", n)
	}
	if !strings.Contains(output.String(), "level=ERROR") {
		t.Fatalf("log = %q; want an error", output)
	}
}

func TestZipFileLeavesNothingBehindWhenItFails(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "backup.zip")
	if err := os.Mkdir(dest, 0o700); err != nil { // The final rename can't replace a folder
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(src, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := zipFile(src, dest, "source"); err == nil {
		t.Fatal("zipFile succeeded over a folder")
	}
	if _, err := os.Stat(dest + partialSuffix); !os.IsNotExist(err) {
		t.Fatalf("the partial archive is still there (%v)", err)
	}
}

func TestOldBackupsArePruned(t *testing.T) {
	s, _, _, _ := newTestService(t, 2)
	for day := 1; day <= 3; day++ {
		name := fmt.Sprintf("%s2026-01-%02d_21.15.00.zip", backupPrefix, day)
		if err := os.WriteFile(filepath.Join(s.backupDir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	s.Backup(context.Background(), true)

	files := backupFiles(t, s)
	if len(files) != 2 || files[0] != backupPrefix+"2026-01-03_21.15.00.zip" {
		t.Fatalf("backup folder = %v; want the newest old archive and the new one", files)
	}
}

func TestABucketCloseToTheLimitIsLoggedAsAnError(t *testing.T) {
	ctx := context.Background()
	s, db, fake, output := newTestService(t, 30)
	for code, records := range map[int]int{100001: warningThreshold + 1, 100002: 10} {
		id, token := fmt.Sprintf("dev-%d", code), fmt.Sprintf("tok-%d", code)
		fake.AddDevice(id, fmt.Sprintf("MASTER-BUSINESS-%d", code), token)
		if err := db.UpsertDevice(ctx, store.Device{PoolCode: code, DeviceID: id, Token: token}); err != nil {
			t.Fatal(err)
		}
		for range records {
			fake.AddRecord(token, tagoio.DataRecord{Variable: "operator_info"}) // Not a routine variable: never trimmed
		}
	}
	if err := s.devices.Load(ctx); err != nil {
		t.Fatal(err)
	}

	s.CheckDataAmount(ctx)

	var errors []string
	for line := range strings.Lines(output.String()) {
		if strings.Contains(line, "level=ERROR") {
			errors = append(errors, line)
		}
	}
	if len(errors) != 1 || !strings.Contains(errors[0], "pool_code=100001") {
		t.Fatalf("errors = %q; want one, for the pool above the threshold", errors)
	}
}
