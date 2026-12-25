package shermecore

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRotateSingBoxLogLargeLogShiftsToArchive(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "singbox.log")
	big := make([]byte, singBoxLogMaxBytes+1024)
	if err := os.WriteFile(logPath, big, 0600); err != nil {
		t.Fatalf("write log: %v", err)
	}
	if err := os.WriteFile(logPath+".1", []byte("old archive"), 0600); err != nil {
		t.Fatalf("write old archive: %v", err)
	}

	rotateSingBoxLog(logPath)

	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Errorf("live log still exists, want rotated away")
	}
	arch, err := os.ReadFile(logPath + ".1")
	if err != nil {
		t.Fatalf("archive missing: %v", err)
	}
	if len(arch) != len(big) {
		t.Errorf("archive size = %d, want %d (shifted log, old archive dropped)", len(arch), len(big))
	}
}

func TestRotateSingBoxLogSmallLogRemoved(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "singbox.log")
	if err := os.WriteFile(logPath, []byte("small log"), 0600); err != nil {
		t.Fatalf("write log: %v", err)
	}

	rotateSingBoxLog(logPath)

	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Errorf("small log still exists, want removed")
	}
	if _, err := os.Stat(logPath + ".1"); !os.IsNotExist(err) {
		t.Errorf("unexpected archive created for small log")
	}
}

func TestRotateSingBoxLogMissingFileNoop(t *testing.T) {
	dir := t.TempDir()
	// Не должно паниковать и ничего не создать.
	rotateSingBoxLog(filepath.Join(dir, "absent.log"))
}

func TestArchiveSingBoxLogBoundsLiveFile(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "singbox.log")
	content := "line-1\nline-2\nline-3\n"
	if err := os.WriteFile(logPath, []byte(content), 0600); err != nil {
		t.Fatalf("write log: %v", err)
	}

	archiveSingBoxLog(logPath)

	// Живой файл обрезан.
	live, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read live log: %v", err)
	}
	if len(live) != 0 {
		t.Errorf("live log size = %d, want 0", len(live))
	}
	// Архив содержит прежнее содержимое.
	arch, err := os.ReadFile(logPath + ".1")
	if err != nil {
		t.Fatalf("read archive: %v", err)
	}
	if string(arch) != content {
		t.Errorf("archive = %q, want %q", arch, content)
	}
	// Временный файл ротации не остался.
	if _, err := os.Stat(logPath + ".rot.tmp"); !os.IsNotExist(err) {
		t.Errorf("leftover rotation tmp file")
	}
}
